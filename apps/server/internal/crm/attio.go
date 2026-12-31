package crm

// Attio: people and companies, with an access token (an API key from Workspace settings ->
// Developers, Bearer auth), through REST API v2 (https://api.attio.com/v2). A push writes one
// record per request with Attio's own upsert, matched on email addresses (people) or domains
// (companies), adding to those lists rather than replacing them. A record pushed before is updated
// by its id. 429s and 5xxs are waited out.

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// AttioURL is Attio's API; a Context's BaseURL replaces it (tests, the e2e stand-in).
const AttioURL = "https://api.attio.com"

// AttioObjects are the Attio objects a push or import works on.
var AttioObjects = []string{"people", "companies"}

// attioKey is the attribute a push matches records on, by object, and the word for it.
var attioKey = map[string][2]string{"people": {"email_addresses", "email"}, "companies": {"domains", "domain"}}

// Attribute types a push writes from text. Selects, statuses, locations, currencies and links to
// other records need Attio's own options or shapes, so they are left out.
var attioWritable = map[string]bool{"text": true, "number": true, "checkbox": true, "date": true, "email-address": true, "phone-number": true, "domain": true, "personal-name": true}

func attioMessage(b *core.JNode, fallback string) string {
	if m := str(b.Get("message")); m != "" {
		return m
	}
	return fallback
}

func attioCall(ctx context.Context, c *Context, method, path string, payload any) (core.JSONResponse, error) {
	base := c.BaseURL
	if base == "" {
		base = AttioURL
	}
	req := core.Request{Method: method, URL: base + path, Header: map[string]string{"Authorization": "Bearer " + c.Token}, Body: payload}
	for attempt := 0; ; attempt++ {
		res, err := core.GetJSON(ctx, &c.ProviderContext, req, 400, 401, 403, 404, 409)
		if err != nil {
			// 429, 5xx and timeouts: wait (as told, or 1 s, 2 s, 4 s) and try again. A write is
			// retried only after a 429, which Attio says it never processed.
			var pe *core.ProviderError
			if errors.As(err, &pe) && pe.Retryable && attempt < 3 && ctx.Err() == nil && (method == "GET" || pe.Status == 429) {
				wait := pe.RetryAfter
				if wait == 0 {
					wait = time.Duration(math.Pow(2, float64(attempt))) * time.Second
				}
				core.Pause(ctx, &c.ProviderContext, wait)
				continue
			}
			return res, &Error{Message: "Attio: " + err.Error()}
		}
		switch res.Status {
		case 401:
			return res, &Error{Message: "Attio didn't accept the access token. Check the Attio token in Settings (Attio -> Workspace settings -> Developers).", Fatal: true}
		case 403:
			// Reading attributes or records needs the token's scopes: without them nothing works. A
			// write can also be refused for one record the token may not edit; that row fails alone.
			if method == "GET" || strings.HasSuffix(path, "/records/query") {
				return res, &Error{Message: "Attio: the access token can't do this. Give it the record_permission:read-write and object_configuration:read scopes (" + attioMessage(res.Body, "forbidden") + ").", Fatal: true}
			}
		}
		return res, nil
	}
}

func attioObject(object string) error {
	if attioKey[object][0] == "" {
		return &Error{Message: "Attio objects are people and companies"}
	}
	return nil
}

// AttioFields lists the attributes a push can write, in Attio's order. A person's name is
// written whole, so its first and last name are offered on their own too.
func AttioFields(ctx context.Context, c *Context, object string) ([]Property, error) {
	if err := attioObject(object); err != nil {
		return nil, err
	}
	res, err := attioCall(ctx, c, "GET", "/v2/objects/"+object+"/attributes?limit=1000", nil)
	if err != nil {
		return nil, err
	}
	if res.Status >= 400 {
		return nil, &Error{Message: "Attio: " + attioMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
	}
	var out []Property
	if l := res.Body.Get("data"); l != nil && l.Kind == 'a' {
		for _, a := range l.Vals {
			slug, typ := str(a.Get("api_slug")), str(a.Get("type"))
			if slug == "" || !isTrue(a.Get("is_writable")) || isTrue(a.Get("is_archived")) || !attioWritable[typ] {
				continue
			}
			label := str(a.Get("title"))
			if label == "" {
				label = slug
			}
			p := Property{Name: slug, Label: label, Type: typ}
			if isTrue(a.Get("is_multiselect")) {
				t := true
				p.Multiselect = &t
			}
			out = append(out, p)
			if typ == "personal-name" {
				out = append(out, Property{Name: "first_name", Label: "First name", Type: "first-name"}, Property{Name: "last_name", Label: "Last name", Type: "last-name"})
			}
		}
	}
	return out, nil
}

var (
	attioPhoneChars = regexp.MustCompile(`[\s().\-]`)
	attioPhone      = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)
	attioDomain     = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)
)

// ToAttioValue cleans a cell value for an attribute type; ok is false to leave it out.
func ToAttioValue(typ, raw string) (any, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return nil, false
	}
	switch typ {
	case "number":
		n, err := strconv.ParseFloat(moneyChars.ReplaceAllString(v, ""), 64)
		if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, false
		}
		return n, true
	case "checkbox":
		switch strings.ToLower(v) {
		case "true", "yes", "1", "y":
			return true, true
		case "false", "no", "0", "n":
			return false, true
		}
		return nil, false
	case "date":
		m := datePrefix.FindStringSubmatch(v)
		if m == nil {
			return nil, false
		}
		return m[1], true
	case "email-address":
		if !hsEmail.MatchString(v) {
			return nil, false
		}
		return v, true
	case "phone-number":
		// Attio wants E.164: a + and the country code.
		p := attioPhoneChars.ReplaceAllString(v, "")
		if !attioPhone.MatchString(p) {
			return nil, false
		}
		return p, true
	case "domain":
		// Attio stores domains, not URLs.
		d := strings.ToLower(v)
		if u, err := url.Parse(d); err == nil && u.Host != "" {
			d = u.Host
		} else if i := strings.IndexAny(d, "/?#"); i >= 0 {
			d = d[:i]
		}
		if !attioDomain.MatchString(d) {
			return nil, false
		}
		return d, true
	}
	return v, true
}

// attioValues is a record's values: lists wrapped in arrays, and the name as Attio's
// personal-name, from a whole name or a first and last name.
func attioValues(object string, p Props, multi map[string]bool, skip string) map[string]any {
	values := map[string]any{}
	order := []string{}
	var name, first, last string
	for _, kv := range p {
		switch {
		case kv.Name == skip:
		case object == "people" && kv.Name == "name":
			name = text(kv.Value)
		case object == "people" && kv.Name == "first_name":
			first = text(kv.Value)
		case object == "people" && kv.Name == "last_name":
			last = text(kv.Value)
		default:
			if multi[kv.Name] {
				values[kv.Name] = []any{kv.Value}
			} else {
				values[kv.Name] = kv.Value
			}
			order = append(order, kv.Name)
		}
	}
	if name == "" && first == "" && last == "" {
		return values
	}
	if name != "" && first == "" && last == "" {
		first, last, _ = strings.Cut(name, " ")
	}
	full := name
	if full == "" {
		full = strings.TrimSpace(first + " " + last)
	}
	// Attio takes all three parts together.
	values["name"] = map[string]any{"first_name": first, "last_name": strings.TrimSpace(last), "full_name": full}
	return values
}

// AttioPush writes each record: to the record it was pushed to before, else through Attio's upsert
// on email addresses (people) or domains (companies).
func AttioPush(ctx context.Context, c *Context, object string, records []Record, fields []Property, onProgress func(done int)) ([]Outcome, error) {
	if err := attioObject(object); err != nil {
		return nil, err
	}
	multi := map[string]bool{"email_addresses": true, "domains": true, "phone_numbers": true}
	for _, f := range fields {
		multi[f.Name] = f.Multiselect != nil && *f.Multiselect
	}
	out := make([]Outcome, 0, len(records))
	for i, r := range records {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		o, err := attioWrite(ctx, c, object, r, multi)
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

func attioWrite(ctx context.Context, c *Context, object string, r Record, multi map[string]bool) (Outcome, error) {
	key := attioKey[object]
	if r.RemoteID != "" {
		// The matching list (emails, domains) is left as Attio has it: it's what found the record.
		body := map[string]any{"data": map[string]any{"values": attioValues(object, r.Properties, multi, key[0])}}
		res, err := attioCall(ctx, c, "PATCH", "/v2/objects/"+object+"/records/"+url.PathEscape(r.RemoteID), body)
		if err != nil {
			return Outcome{}, err
		}
		if res.Status < 300 {
			return Outcome{Key: r.Key, Status: "updated", ID: r.RemoteID}, nil
		}
		if res.Status != 404 {
			return Outcome{}, errors.New("Attio: " + attioMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status)))
		}
		// deleted in Attio since: find or make it again
	}
	if text(r.Properties.Get(key[0])) == "" {
		return Outcome{Key: r.Key, Status: "skipped", Error: "no " + key[1]}, nil
	}
	q := url.Values{"matching_attribute": {key[0]}, "multiselect_values": {"add"}}
	body := map[string]any{"data": map[string]any{"values": attioValues(object, r.Properties, multi, "")}}
	res, err := attioCall(ctx, c, "PUT", "/v2/objects/"+object+"/records?"+q.Encode(), body)
	if err != nil {
		return Outcome{}, err
	}
	if res.Status >= 300 {
		return Outcome{}, errors.New("Attio: " + attioMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status)))
	}
	status := "updated"
	if str(res.Body.Get("data").Get("upsert_result")) == "created" {
		status = "created"
	}
	return Outcome{Key: r.Key, Status: status, ID: str(res.Body.Get("data").Get("id").Get("record_id"))}, nil
}

// AttioList reads up to limit records of an object, 500 per request.
func AttioList(ctx context.Context, c *Context, object string, fields []string, limit int) ([]Pulled, error) {
	return attioListPage(ctx, c, object, fields, limit, 500)
}

func attioListPage(ctx context.Context, c *Context, object string, fields []string, limit, page int) ([]Pulled, error) {
	if err := attioObject(object); err != nil {
		return nil, err
	}
	var out []Pulled
	for offset := 0; len(out) < limit; offset += page {
		n := min(page, limit-len(out))
		res, err := attioCall(ctx, c, "POST", "/v2/objects/"+object+"/records/query", map[string]any{"limit": n, "offset": offset})
		if err != nil {
			return nil, err
		}
		if res.Status >= 400 {
			return nil, &Error{Message: "Attio: " + attioMessage(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
		}
		list := res.Body.Get("data")
		if list == nil || list.Kind != 'a' {
			break
		}
		for _, r := range list.Vals {
			p := Pulled{ID: str(r.Get("id").Get("record_id")), Values: map[string]string{}, CreatedAt: str(r.Get("created_at"))}
			vals := r.Get("values")
			for _, f := range fields {
				var v string
				switch f {
				case "first_name", "last_name":
					if object == "people" {
						v = str(attioCurrent(vals.Get("name")).Get(f))
					} else {
						v = attioText(attioCurrent(vals.Get(f)))
					}
				default:
					v = attioText(attioCurrent(vals.Get(f)))
				}
				if v != "" {
					p.Values[f] = v
				}
			}
			out = append(out, p)
		}
		if len(list.Vals) < n {
			break // a short page is the last
		}
	}
	return out[:min(len(out), limit)], nil
}

// attioCurrent is an attribute's current value: the first one still active.
func attioCurrent(l *core.JNode) *core.JNode {
	if l == nil || l.Kind != 'a' {
		return nil
	}
	for _, v := range l.Vals {
		if u := v.Get("active_until"); u == nil || u.Kind == 'z' {
			return v
		}
	}
	return nil
}

// attioText is a value object as text, whatever its type.
func attioText(v *core.JNode) string {
	if v == nil {
		return ""
	}
	for _, k := range []string{"full_name", "email_address", "phone_number", "domain", "value", "target_record_id"} {
		if t := textOf(v.Get(k)); t != "" {
			return t
		}
	}
	for _, k := range []string{"option", "status"} {
		if t := str(v.Get(k).Get("title")); t != "" {
			return t
		}
	}
	return ""
}
