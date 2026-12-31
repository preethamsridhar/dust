package crm

// Pipedrive: people (persons) and organizations, with a personal API token, through API v2
// (https://api.pipedrive.com/api/v2, the x-api-token header). Pipedrive has no batch create, so a push
// writes one record per request: it finds each by the record ID it was pushed to before, then by
// exact email (people) or name (organizations), and creates it when nothing matches. Searches are
// paced to Pipedrive's 10 per 2 seconds; 429s and 5xxs are waited out.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// PipedriveURL is Pipedrive's API; a Context's BaseURL replaces it (tests, the e2e stand-in).
const PipedriveURL = "https://api.pipedrive.com/api/v2"

// PipedriveObjects are the Pipedrive objects a push or import works on.
var PipedriveObjects = []string{"persons", "organizations"}

// pdSearchGap keeps searches under Pipedrive's 10 per 2 seconds.
const pdSearchGap = 200 * time.Millisecond

// Custom field types a push writes from text. Option lists (enum, set), money, links to other
// records and the like need Pipedrive's own ids or shapes, so they are left out.
var pdWritable = map[string]bool{"varchar": true, "varchar_auto": true, "text": true, "phone": true, "double": true, "date": true}

// Standard fields, by object: Dust's name, label and type. Email and phone become Pipedrive's lists.
var pdStandard = map[string][]Property{
	"persons": {{Name: "name", Label: "Name", Type: "varchar"}, {Name: "first_name", Label: "First name", Type: "varchar"},
		{Name: "last_name", Label: "Last name", Type: "varchar"}, {Name: "email", Label: "Email", Type: "email"}, {Name: "phone", Label: "Phone", Type: "phone"}},
	"organizations": {{Name: "name", Label: "Name", Type: "varchar"}, {Name: "website", Label: "Website", Type: "varchar"},
		{Name: "linkedin", Label: "LinkedIn", Type: "varchar"}, {Name: "address", Label: "Address", Type: "varchar"}},
}

func pdMessage(b *core.JNode, fallback string) string {
	msg, info := str(b.Get("error")), str(b.Get("error_info"))
	switch {
	case msg == "":
		return fallback
	case info != "" && info != msg:
		return msg + " (" + info + ")"
	}
	return msg
}

func pdCall(ctx context.Context, c *Context, method, path string, payload any) (core.JSONResponse, error) {
	base := c.BaseURL
	if base == "" {
		base = PipedriveURL
	}
	req := core.Request{Method: method, URL: base + path, Header: map[string]string{"x-api-token": c.Token}, Body: payload}
	for attempt := 0; ; attempt++ {
		res, err := core.GetJSON(ctx, &c.ProviderContext, req, 400, 401, 402, 403, 404, 410, 422)
		if err != nil {
			// 429, 5xx and timeouts: wait (as told, or 1 s, 2 s, 4 s) and try again. A POST is
			// retried only after a 429: after a timeout it may have made the record.
			var pe *core.ProviderError
			if errors.As(err, &pe) && pe.Retryable && attempt < 3 && ctx.Err() == nil && (method == "GET" || pe.Status == 429) {
				wait := pe.RetryAfter
				if wait == 0 {
					wait = time.Duration(math.Pow(2, float64(attempt))) * time.Second
				}
				core.Pause(ctx, &c.ProviderContext, wait)
				continue
			}
			return res, &Error{Message: "Pipedrive: " + err.Error()}
		}
		switch res.Status {
		case 401:
			return res, &Error{Message: "Pipedrive didn't accept the API token. Check the Pipedrive token in Settings (Pipedrive -> Personal preferences -> API).", Fatal: true}
		case 402:
			return res, &Error{Message: "Pipedrive: the company account isn't open (a trial may have ended).", Fatal: true}
		}
		return res, nil
	}
}

// PipedriveFields lists the fields a push can write: the standard ones Dust knows, then custom
// fields of a type that takes text.
func PipedriveFields(ctx context.Context, c *Context, object string) ([]Property, error) {
	path := map[string]string{"persons": "/personFields", "organizations": "/organizationFields"}[object]
	if path == "" {
		return nil, &Error{Message: "Pipedrive objects are persons and organizations"}
	}
	out := append([]Property{}, pdStandard[object]...)
	cursor := ""
	for page := 0; page < 20; page++ {
		q := url.Values{"limit": {"500"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		res, err := pdCall(ctx, c, "GET", path+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		if res.Status >= 400 {
			return nil, &Error{Message: "Pipedrive: " + pdMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
		}
		if l := res.Body.Get("data"); l != nil && l.Kind == 'a' {
			for _, f := range l.Vals {
				code, typ := str(f.Get("field_code")), str(f.Get("field_type"))
				if !isTrue(f.Get("is_custom_field")) || code == "" || !pdWritable[typ] {
					continue
				}
				label := str(f.Get("field_name"))
				if label == "" {
					label = code
				}
				out = append(out, Property{Name: code, Label: label, Type: typ})
			}
		}
		if cursor = str(res.Body.Get("additional_data").Get("next_cursor")); cursor == "" {
			break
		}
	}
	return out, nil
}

// ToPipedriveValue cleans a cell value for a field type; ok is false to leave the field out.
func ToPipedriveValue(typ, raw string) (any, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return nil, false
	}
	switch typ {
	case "double":
		n, err := strconv.ParseFloat(moneyChars.ReplaceAllString(v, ""), 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, false
		}
		return n, true
	case "date":
		m := datePrefix.FindStringSubmatch(v)
		if m == nil {
			return nil, false
		}
		return m[1], true
	case "email":
		if !hsEmail.MatchString(v) {
			return nil, false
		}
		return v, true
	case "text":
		return clip(v, 65_535), true
	}
	return clip(v, 255), true
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// pdBody is a record's request body. Email and phone are set only when the record is made: on an
// update Pipedrive would replace the person's whole list, and the email is what matched them anyway.
func pdBody(object string, p Props, creating bool) map[string]any {
	body := map[string]any{}
	custom := map[string]any{}
	for _, kv := range p {
		switch {
		case kv.Name == "email" || kv.Name == "phone":
			if creating && object == "persons" {
				body[kv.Name+"s"] = []any{map[string]any{"value": kv.Value, "primary": true, "label": "work"}}
			}
		case kv.Name == "address" && object == "organizations":
			body["address"] = map[string]any{"value": kv.Value}
		case len(kv.Name) == 40:
			custom[kv.Name] = kv.Value
		default:
			body[kv.Name] = kv.Value
		}
	}
	if object == "persons" {
		// Pipedrive takes a name, or a first and last name together, never both.
		first, last := text(body["first_name"]), text(body["last_name"])
		switch {
		case body["name"] != nil:
			delete(body, "first_name")
			delete(body, "last_name")
		case (first == "") != (last == ""):
			body["name"] = first + last
			delete(body, "first_name")
			delete(body, "last_name")
		}
	}
	if len(custom) > 0 {
		body["custom_fields"] = custom
	}
	return body
}

// pdFind is the id of the record with exactly this email (people) or name (organizations), or "".
func pdFind(ctx context.Context, c *Context, object, term string) (string, error) {
	field := map[string]string{"persons": "email", "organizations": "name"}[object]
	q := url.Values{"term": {term}, "fields": {field}, "exact_match": {"true"}, "limit": {"1"}}
	res, err := pdCall(ctx, c, "GET", "/"+object+"/search?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	if res.Status >= 400 {
		return "", &Error{Message: "Pipedrive: " + pdMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
	}
	if items := res.Body.Get("data").Get("items"); items != nil && items.Kind == 'a' && len(items.Vals) > 0 {
		return textOf(items.Vals[0].Get("item").Get("id")), nil
	}
	return "", nil
}

// PipedrivePush writes each record: to the record it was pushed to before, else the one with its
// exact email (people) or name (organizations), else a new one.
func PipedrivePush(ctx context.Context, c *Context, object string, records []Record, onProgress func(done int)) ([]Outcome, error) {
	key := map[string]string{"persons": "email", "organizations": "name"}[object]
	if key == "" {
		return nil, &Error{Message: "Pipedrive objects are persons and organizations"}
	}
	out := make([]Outcome, 0, len(records))
	searched := false
	for i, r := range records {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		o, err := pdWrite(ctx, c, object, key, r, &searched)
		if err != nil {
			var e *Error
			if errors.As(err, &e) && e.Fatal || ctx.Err() != nil {
				return out, err
			}
			o = Outcome{Key: r.Key, Status: "failed", Error: err.Error()}
		}
		out = append(out, o)
		if onProgress != nil {
			onProgress(i + 1)
		}
	}
	return out, nil
}

func pdWrite(ctx context.Context, c *Context, object, key string, r Record, searched *bool) (Outcome, error) {
	id := r.RemoteID
	if id != "" {
		res, err := pdCall(ctx, c, "PATCH", "/"+object+"/"+url.PathEscape(id), pdBody(object, r.Properties, false))
		if err != nil {
			return Outcome{}, err
		}
		if res.Status < 300 {
			return Outcome{Key: r.Key, Status: "updated", ID: id}, nil
		}
		if res.Status != 404 && res.Status != 410 {
			return Outcome{}, errors.New("Pipedrive: " + pdMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status)))
		}
		id = "" // deleted in Pipedrive since: find or make it again
	}
	term := text(r.Properties.Get(key))
	if term == "" {
		return Outcome{Key: r.Key, Status: "skipped", Error: "no " + key}, nil
	}
	if *searched {
		core.Pause(ctx, &c.ProviderContext, pdSearchGap)
	}
	*searched = true
	found, err := pdFind(ctx, c, object, term)
	if err != nil {
		return Outcome{}, err
	}
	method, path, status := "POST", "/"+object, "created"
	if found != "" {
		method, path, status = "PATCH", "/"+object+"/"+url.PathEscape(found), "updated"
	}
	body := pdBody(object, r.Properties, found == "")
	if found == "" && object == "persons" && body["name"] == nil && body["first_name"] == nil {
		return Outcome{Key: r.Key, Status: "failed", Error: "Pipedrive needs a name to create a person: map a Name, First name or Last name column"}, nil
	}
	res, err := pdCall(ctx, c, method, path, body)
	if err != nil {
		return Outcome{}, err
	}
	if res.Status >= 300 {
		return Outcome{}, errors.New("Pipedrive: " + pdMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status)))
	}
	if found == "" {
		found = textOf(res.Body.Get("data").Get("id"))
	}
	return Outcome{Key: r.Key, Status: status, ID: found}, nil
}

// PipedriveList reads up to limit records of an object, oldest first, 500 per request. fields are
// Dust's names (email and phone are the primary ones) and custom fields' keys.
func PipedriveList(ctx context.Context, c *Context, object string, fields []string, limit int) ([]Pulled, error) {
	var out []Pulled
	cursor := ""
	for len(out) < limit {
		q := url.Values{"limit": {strconv.Itoa(min(500, limit-len(out)))}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		res, err := pdCall(ctx, c, "GET", "/"+object+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		if res.Status >= 400 {
			return nil, &Error{Message: "Pipedrive: " + pdMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
		}
		list := res.Body.Get("data")
		if list == nil || list.Kind != 'a' {
			break
		}
		for _, r := range list.Vals {
			p := Pulled{ID: textOf(r.Get("id")), Values: map[string]string{}, CreatedAt: str(r.Get("add_time"))}
			for _, f := range fields {
				var v string
				switch {
				case f == "email" || f == "phone":
					v = pdPrimary(r.Get(f + "s"))
				case f == "address":
					v = str(r.Get("address").Get("value"))
				case len(f) == 40:
					cf := r.Get("custom_fields").Get(f)
					if cf != nil && cf.Kind == 'o' {
						cf = cf.Get("value")
					}
					v = textOf(cf)
				default:
					v = textOf(r.Get(f))
				}
				if v != "" {
					p.Values[f] = v
				}
			}
			out = append(out, p)
		}
		if cursor = str(res.Body.Get("additional_data").Get("next_cursor")); cursor == "" || len(list.Vals) == 0 {
			break
		}
	}
	return out[:min(len(out), limit)], nil
}

// pdPrimary is the primary value of an emails or phones list, else the first.
func pdPrimary(l *core.JNode) string {
	if l == nil || l.Kind != 'a' || len(l.Vals) == 0 {
		return ""
	}
	for _, e := range l.Vals {
		if isTrue(e.Get("primary")) {
			return str(e.Get("value"))
		}
	}
	return str(l.Vals[0].Get("value"))
}
