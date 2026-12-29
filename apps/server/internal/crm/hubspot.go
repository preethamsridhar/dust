package crm

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Push table rows to HubSpot as contacts or companies. Contacts are upserted by email, HubSpot's
// identity for a contact. Companies are matched by domain: a company Dust pushed before is updated
// by its record ID; otherwise Dust searches for the domain and updates the match or creates one.

// HubspotBatch is HubSpot's limit for batch endpoints.
const HubspotBatch = 100

const (
	hsVersion = "2026-09"
	maxString = 65_536
)

var hsEmail = regexp.MustCompile(`(?i)^[^@\s]+@[^@\s]+\.[a-z0-9-]{2,}$`)

func messageOf(b *core.JNode, fallback string) string {
	if e := b.Get("errors"); e != nil && e.Kind == 'a' && len(e.Vals) > 0 {
		if m := e.Vals[0].Get("message"); m != nil && m.Kind == 's' && m.Str != "" {
			return m.Str
		}
	}
	if m := b.Get("message"); m != nil && m.Kind == 's' && m.Str != "" {
		return m.Str
	}
	return fallback
}

func hsCall(ctx context.Context, c *Context, method, path string, payload any) (core.JSONResponse, error) {
	base := c.BaseURL
	if base == "" {
		base = "https://api.hubapi.com"
	}
	req := core.Request{Method: method, URL: base + path, Header: map[string]string{"Authorization": "Bearer " + c.Token}, Body: payload}
	for attempt := 0; ; attempt++ {
		res, err := core.GetJSON(ctx, &c.ProviderContext, req, 400, 401, 403, 404, 409, 423)
		if err != nil {
			// 429, 5xx and timeouts: wait (as told, or 1 s, 2 s, 4 s) and try again.
			var pe *core.ProviderError
			if errors.As(err, &pe) && pe.Retryable && attempt < 3 && ctx.Err() == nil {
				wait := pe.RetryAfter
				if wait == 0 {
					wait = time.Duration(math.Pow(2, float64(attempt))) * time.Second
				}
				core.Pause(ctx, &c.ProviderContext, wait)
				continue
			}
			return res, &Error{Message: "HubSpot: " + err.Error()}
		}
		switch {
		case res.Status == 401:
			return res, &Error{Message: "HubSpot rejected the token. Check the HubSpot key in Settings.", Fatal: true}
		case res.Status == 403:
			return res, &Error{Message: "The HubSpot key is missing a scope (" + messageOf(res.Body, "forbidden") + "). It needs crm.objects.contacts.write, " +
				"crm.objects.companies.write and crm.schemas.contacts.read / crm.schemas.companies.read.", Fatal: true}
		case res.Status == 423 && attempt < 3:
			// HubSpot is busy with a large upsert; it asks for at least 2 s.
			core.Pause(ctx, &c.ProviderContext, 2*time.Second)
			continue
		}
		return res, nil
	}
}

// HubspotProperties lists the properties a push can write: not read-only, hidden or calculated.
func HubspotProperties(ctx context.Context, c *Context, object string) ([]Property, error) {
	res, err := hsCall(ctx, c, "GET", "/crm/properties/"+hsVersion+"/"+object, nil)
	if err != nil {
		return nil, err
	}
	if res.Status >= 400 {
		return nil, &Error{Message: "HubSpot: " + messageOf(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
	}
	out := []Property{}
	if l := res.Body.Get("results"); l != nil && l.Kind == 'a' {
		for _, p := range l.Vals {
			name := str(p.Get("name"))
			typ := str(p.Get("type"))
			if name == "" || isTrue(p.Get("hidden")) || isTrue(p.Get("calculated")) || str(p.Get("fieldType")) == "calculation_equation" ||
				isTrue(p.Get("modificationMetadata").Get("readOnlyValue")) || typ == "object_coordinates" || typ == "json" {
				continue
			}
			label := str(p.Get("label"))
			if label == "" {
				label = name
			}
			if typ == "" {
				typ = "string"
			}
			out = append(out, Property{Name: name, Label: label, Type: typ})
		}
	}
	return out, nil
}

func str(n *core.JNode) string {
	if n == nil || n.Kind != 's' {
		return ""
	}
	return n.Str
}

func isTrue(n *core.JNode) bool { return n != nil && n.Kind == 't' }

var (
	moneyChars = regexp.MustCompile(`[$€£¥,\s]`)
	decimal    = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	datePrefix = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})`)
)

// ToHubspotValue cleans a cell value for a property type; ok is false to leave the property out.
func ToHubspotValue(typ, raw string) (string, bool) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", false
	}
	switch typ {
	case "number":
		n := moneyChars.ReplaceAllString(v, "")
		return n, decimal.MatchString(n)
	case "bool":
		switch strings.ToLower(v) {
		case "true", "yes", "y", "1":
			return "true", true
		case "false", "no", "n", "0":
			return "false", true
		}
		return "", false
	case "date", "datetime":
		m := datePrefix.FindStringSubmatch(v)
		if m == nil {
			return "", false
		}
		day, err := time.Parse("2006-01-02", m[1])
		if err != nil {
			return "", false
		}
		if typ == "date" {
			return m[1], true
		}
		at := day
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, v); err == nil {
				at = t
				break
			}
		}
		return at.UTC().Format("2006-01-02T15:04:05.000Z"), true
	}
	r := []rune(v)
	if len(r) > maxString {
		r = r[:maxString]
	}
	return string(r), true
}

// ------------------------------------------------------------------ batches

type batchItem struct {
	index int
	key   string
	// match is what HubSpot echoes back that identifies the record when objectWriteTraceId isn't echoed.
	match string
	input any
}

// sendBatches sends items in batches of 100. Per-record errors (207) land on their rows. When
// HubSpot rejects a whole batch (400), each row is sent alone so only the bad ones fail.
func sendBatches(ctx context.Context, c *Context, path string, items []batchItem, matchOf func(*core.JNode) string,
	statusOf func(*core.JNode) string, out []Outcome, tick func(int)) error {
	var send func(batch []batchItem) error
	send = func(batch []batchItem) error {
		inputs := make([]any, len(batch))
		for i, b := range batch {
			inputs[i] = b.input
		}
		res, err := hsCall(ctx, c, "POST", path, struct {
			Inputs []any `json:"inputs"`
		}{inputs})
		if err != nil {
			var ce *Error
			if errors.As(err, &ce) && ce.Fatal {
				return err
			}
			for _, b := range batch {
				out[b.index] = Outcome{Key: b.key, Status: "failed", Error: err.Error()}
			}
			return nil
		}
		if res.Status >= 400 {
			if len(batch) > 1 {
				for _, b := range batch {
					if err := send([]batchItem{b}); err != nil {
						return err
					}
				}
				return nil
			}
			out[batch[0].index] = Outcome{Key: batch[0].key, Status: "failed", Error: messageOf(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
			return nil
		}
		byTrace, byMatch := map[string]batchItem{}, map[string]batchItem{}
		for _, b := range batch {
			byTrace[b.key] = b
			byMatch[b.match] = b
		}
		if l := res.Body.Get("results"); l != nil && l.Kind == 'a' {
			for _, r := range l.Vals {
				b, ok := byTrace[str(r.Get("objectWriteTraceId"))]
				if !ok || str(r.Get("objectWriteTraceId")) == "" {
					b, ok = byMatch[matchOf(r)]
				}
				id := r.Get("id")
				if ok && id != nil && id.Kind != 'z' && id.Text() != "" {
					out[b.index] = Outcome{Key: b.key, Status: statusOf(r), ID: id.Text()}
				}
			}
		}
		if l := res.Body.Get("errors"); l != nil && l.Kind == 'a' {
			for _, e := range l.Vals {
				traces := e.Get("context").Get("objectWriteTraceId")
				if traces == nil || traces.Kind != 'a' {
					continue
				}
				for _, tr := range traces.Vals {
					if b, ok := byTrace[str(tr)]; ok {
						msg := str(e.Get("message"))
						if msg == "" {
							msg = "rejected by HubSpot"
						}
						out[b.index] = Outcome{Key: b.key, Status: "failed", Error: msg}
					}
				}
			}
		}
		for _, b := range batch {
			if out[b.index].Status == "" {
				out[b.index] = Outcome{Key: b.key, Status: "failed", Error: "HubSpot didn't report on this row"}
			}
		}
		return nil
	}
	for i := 0; i < len(items); i += HubspotBatch {
		if ctx.Err() != nil {
			return &Error{Message: "push cancelled", Fatal: true}
		}
		batch := items[i:min(i+HubspotBatch, len(items))]
		if err := send(batch); err != nil {
			return err
		}
		tick(len(batch))
	}
	return nil
}

// ------------------------------------------------------------------ push

type hsContactInput struct {
	ID                 string `json:"id"`
	IDProperty         string `json:"idProperty"`
	ObjectWriteTraceID string `json:"objectWriteTraceId"`
	Properties         Props  `json:"properties"`
}

type hsUpdateInput struct {
	ID                 string `json:"id"`
	ObjectWriteTraceID string `json:"objectWriteTraceId"`
	Properties         Props  `json:"properties"`
}

type hsCreateInput struct {
	Associations       []any  `json:"associations"`
	ObjectWriteTraceID string `json:"objectWriteTraceId"`
	Properties         Props  `json:"properties"`
}

// HubspotPush pushes records and returns one outcome per record, in order. Empty properties are
// never sent, so a push never clears a value in HubSpot. It returns an error only when the whole
// push can't go on.
func HubspotPush(ctx context.Context, c *Context, object string, records []Record, onProgress func(done, total int)) ([]Outcome, error) {
	out := make([]Outcome, len(records))
	done := 0
	tick := func(n int) {
		done += n
		if onProgress != nil {
			onProgress(done, len(records))
		}
	}
	skip := func(i int, why string) {
		out[i] = Outcome{Key: records[i].Key, Status: "skipped", Error: why}
		done++
	}
	if object == "contacts" {
		seen := map[string]bool{}
		var items []batchItem
		for i, r := range records {
			email := strings.ToLower(strings.TrimSpace(text(r.Properties.Get("email"))))
			switch {
			case !hsEmail.MatchString(email):
				skip(i, "no email")
			case seen[email]:
				skip(i, "same email as another row in this push")
			default:
				seen[email] = true
				items = append(items, batchItem{index: i, key: r.Key, match: email,
					input: hsContactInput{email, "email", r.Key, r.Properties.With("email", email)}})
			}
		}
		err := sendBatches(ctx, c, "/crm/objects/"+hsVersion+"/contacts/batch/upsert", items,
			func(r *core.JNode) string { return strings.ToLower(str(r.Get("properties").Get("email"))) },
			func(r *core.JNode) string {
				if isTrue(r.Get("new")) {
					return "created"
				}
				return "updated"
			}, out, tick)
		return out, err
	}

	// Companies.
	type valid struct {
		i      int
		r      Record
		domain string
	}
	seen := map[string]bool{}
	var vs []valid
	var lookup []string
	for i, r := range records {
		domain := core.ExtractDomain(text(r.Properties.Get("domain")))
		switch {
		case domain == "":
			skip(i, "no domain")
		case seen[domain]:
			skip(i, "same domain as another row in this push")
		default:
			seen[domain] = true
			vs = append(vs, valid{i, r, domain})
			if r.RemoteID == "" {
				lookup = append(lookup, domain)
			}
		}
	}
	found, err := searchDomains(ctx, c, lookup)
	if err != nil {
		return out, err
	}
	var updates, creates []batchItem
	for _, v := range vs {
		props := v.r.Properties.With("domain", v.domain)
		id := v.r.RemoteID
		if id == "" {
			id = found[v.domain]
		}
		if id != "" {
			updates = append(updates, batchItem{index: v.i, key: v.r.Key, match: id, input: hsUpdateInput{id, v.r.Key, props}})
		} else {
			creates = append(creates, batchItem{index: v.i, key: v.r.Key, match: v.domain, input: hsCreateInput{[]any{}, v.r.Key, props}})
		}
	}
	idOf := func(r *core.JNode) string {
		if id := r.Get("id"); id != nil {
			return id.Text()
		}
		return ""
	}
	if err := sendBatches(ctx, c, "/crm/objects/"+hsVersion+"/companies/batch/update", updates, idOf,
		func(*core.JNode) string { return "updated" }, out, tick); err != nil {
		return out, err
	}
	err = sendBatches(ctx, c, "/crm/objects/"+hsVersion+"/companies/batch/create", creates,
		func(r *core.JNode) string { return core.ExtractDomain(str(r.Get("properties").Get("domain"))) },
		func(*core.JNode) string { return "created" }, out, tick)
	return out, err
}

type hsFilter struct {
	PropertyName string   `json:"propertyName"`
	Operator     string   `json:"operator"`
	Values       []string `json:"values"`
}

type hsSearch struct {
	FilterGroups []struct {
		Filters []hsFilter `json:"filters"`
	} `json:"filterGroups"`
	Properties []string `json:"properties"`
	Limit      int      `json:"limit"`
	After      string   `json:"after,omitempty"`
}

// searchDomains maps domain to company id for the domains HubSpot already has. Search allows 5
// requests a second.
func searchDomains(ctx context.Context, c *Context, domains []string) (map[string]string, error) {
	found := map[string]string{}
	first := true
	for i := 0; i < len(domains); i += HubspotBatch {
		values := domains[i:min(i+HubspotBatch, len(domains))]
		after := ""
		for {
			if !first {
				core.Pause(ctx, &c.ProviderContext, 250*time.Millisecond)
			}
			first = false
			q := hsSearch{Properties: []string{"domain"}, Limit: 200, After: after}
			q.FilterGroups = append(q.FilterGroups, struct {
				Filters []hsFilter `json:"filters"`
			}{[]hsFilter{{"domain", "IN", values}}})
			res, err := hsCall(ctx, c, "POST", "/crm/objects/"+hsVersion+"/companies/search", q)
			if err != nil {
				return nil, err
			}
			if res.Status >= 400 {
				return nil, &Error{Message: "HubSpot search failed: " + messageOf(res.Body, fmt.Sprintf("HTTP %d", res.Status))}
			}
			if l := res.Body.Get("results"); l != nil && l.Kind == 'a' {
				for _, r := range l.Vals {
					d := core.ExtractDomain(str(r.Get("properties").Get("domain")))
					id := r.Get("id")
					if d != "" && id != nil && id.Kind != 'z' && found[d] == "" {
						found[d] = id.Text()
					}
				}
			}
			after = str(res.Body.Get("paging").Get("next").Get("after"))
			if after == "" {
				break
			}
		}
	}
	return found, nil
}
