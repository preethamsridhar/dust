package crm

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func attio(routes map[string]handler) (*fakeAPI, *Context) {
	f := &fakeAPI{routes: routes}
	c := f.ctx("https://attio.example")
	c.Token = "attio-token"
	return f, c
}

// attioRecord is a record as Attio returns it: each attribute a list of value objects.
func attioRecord(id string, values obj) obj {
	return obj{"id": obj{"workspace_id": "w", "object_id": "o", "record_id": id}, "created_at": "2026-12-01T00:00:00.000000000Z", "web_url": "https://app.attio.com/x", "values": values}
}

func TestAttioFields(t *testing.T) {
	f, c := attio(map[string]handler{
		"GET /v2/objects/people/attributes": func(obj) answer {
			return answer{body: obj{"data": []obj{
				{"api_slug": "name", "title": "Name", "type": "personal-name", "is_writable": true, "is_multiselect": false, "is_archived": false},
				{"api_slug": "email_addresses", "title": "Email addresses", "type": "email-address", "is_writable": true, "is_multiselect": true, "is_archived": false},
				{"api_slug": "company", "title": "Company", "type": "record-reference", "is_writable": true, "is_multiselect": false, "is_archived": false},
				{"api_slug": "job_title", "title": "Job title", "type": "text", "is_writable": true, "is_multiselect": false, "is_archived": false},
				{"api_slug": "phone_numbers", "title": "Phone numbers", "type": "phone-number", "is_writable": true, "is_multiselect": true, "is_archived": false},
				{"api_slug": "seats", "title": "Seats", "type": "number", "is_writable": true, "is_multiselect": false, "is_archived": false},
				{"api_slug": "tier", "title": "Tier", "type": "select", "is_writable": true, "is_multiselect": false, "is_archived": false},      // option titles: not written from text
				{"api_slug": "old_note", "title": "Old note", "type": "text", "is_writable": true, "is_multiselect": false, "is_archived": true}, // archived
				{"api_slug": "score", "title": "Score", "type": "number", "is_writable": false, "is_multiselect": false, "is_archived": false},   // formula
			}}}
		},
	})
	fields := timedErr(t, "listing Attio person attributes", func() ([]Property, error) { return AttioFields(context.Background(), c, "people") })
	var names []string
	for _, p := range fields {
		multi := ""
		if p.Multiselect != nil && *p.Multiselect {
			multi = ":multi"
		}
		names = append(names, p.Name+":"+p.Label+":"+p.Type+multi)
	}
	// A person's name is written whole, so Dust also offers its first and last name on their own.
	equal(t, names, []string{"name:Name:personal-name", "first_name:First name:first-name", "last_name:Last name:last-name",
		"email_addresses:Email addresses:email-address:multi", "job_title:Job title:text", "phone_numbers:Phone numbers:phone-number:multi", "seats:Seats:number"})
	equal(t, f.calls[0].auth, "Bearer attio-token")
	// Without the scope to read attributes, nothing can be pushed: that ends it, saying which scopes.
	_, noScope := attio(map[string]handler{"GET /v2/objects/people/attributes": func(obj) answer {
		return answer{status: 403, body: obj{"status_code": 403, "type": "auth_error", "code": "unauthorized", "message": "Missing scope"}}
	}})
	if _, err := AttioFields(context.Background(), noScope, "people"); err == nil || !strings.Contains(err.Error(), "object_configuration:read") {
		t.Fatal(err)
	}
	if _, err := AttioFields(context.Background(), c, "deals"); err == nil {
		t.Fatal("deals isn't an object Dust pushes to")
	}
}

func TestAttioPush(t *testing.T) {
	var asserted []obj
	_, c := attio(map[string]handler{
		"PUT /v2/objects/people/records": func(b obj) answer {
			asserted = append(asserted, b)
			v := b["data"].(obj)["values"].(obj)
			email := v["email_addresses"].([]any)[0].(string)
			switch email {
			case "bad@acme.example":
				return answer{status: 400, body: obj{"status_code": 400, "type": "invalid_request_error", "code": "validation_type", "message": "Invalid value for job_title"}}
			case "grace@globex.example":
				return answer{body: obj{"data": obj{"id": obj{"record_id": "rec-grace"}, "upsert_result": "updated"}}}
			}
			return answer{body: obj{"data": obj{"id": obj{"record_id": "rec-" + strings.Split(email, "@")[0]}, "upsert_result": "created"}}}
		},
		"PATCH /v2/objects/people/records/rec-55": func(b obj) answer {
			asserted = append(asserted, b)
			return answer{body: obj{"data": obj{"id": obj{"record_id": "rec-55"}}}}
		},
		"PATCH /v2/objects/people/records/rec-gone": func(obj) answer {
			return answer{status: 404, body: obj{"status_code": 404, "type": "invalid_request_error", "code": "not_found", "message": "Record not found."}}
		},
	})
	fields := []Property{{Name: "email_addresses", Type: "email-address", Multiselect: ptr(true)}, {Name: "phone_numbers", Type: "phone-number", Multiselect: ptr(true)}}
	records := []Record{
		{Key: "r1", Properties: Props{{"email_addresses", "ada@acme.example"}, {"first_name", "Ada"}, {"last_name", "Lovelace"}, {"job_title", "Engineer"}}},
		{Key: "r2", Properties: Props{{"email_addresses", "grace@globex.example"}, {"name", "Grace Hopper"}, {"phone_numbers", "+15550100"}}},
		{Key: "r3", Properties: Props{{"email_addresses", "x@initech.example"}, {"job_title", "CTO"}}, RemoteID: "rec-55"},
		{Key: "r4", Properties: Props{{"first_name", "No email"}}},
		{Key: "r5", Properties: Props{{"email_addresses", "bad@acme.example"}, {"job_title", "x"}}},
		{Key: "r6", Properties: Props{{"email_addresses", "kat@umbrella.example"}, {"last_name", "Johnson"}}, RemoteID: "rec-gone"},
	}
	var progress []int
	out := timedErr(t, "pushing 6 people to Attio", func() ([]Outcome, error) {
		return AttioPush(context.Background(), c, "people", records, fields, func(done int) { progress = append(progress, done) })
	})
	equal(t, out, []Outcome{
		{Key: "r1", Status: "created", ID: "rec-ada"},
		{Key: "r2", Status: "updated", ID: "rec-grace"},
		{Key: "r3", Status: "updated", ID: "rec-55"},
		{Key: "r4", Status: "skipped", Error: "no email"},
		{Key: "r5", Status: "failed", Error: "Attio: Invalid value for job_title"},
		{Key: "r6", Status: "created", ID: "rec-kat"},
	})
	// The whole name goes as Attio's personal-name; lists are added to, never replaced.
	equal(t, asserted[0], obj{"data": obj{"values": obj{"email_addresses": []any{"ada@acme.example"}, "name": obj{"first_name": "Ada", "last_name": "Lovelace", "full_name": "Ada Lovelace"}, "job_title": "Engineer"}}})
	equal(t, asserted[1], obj{"data": obj{"values": obj{"email_addresses": []any{"grace@globex.example"}, "name": obj{"first_name": "Grace", "last_name": "Hopper", "full_name": "Grace Hopper"}, "phone_numbers": []any{"+15550100"}}}})
	// A record pushed before is updated by its id, and its email list is left alone.
	equal(t, asserted[2], obj{"data": obj{"values": obj{"job_title": "CTO"}}})
	equal(t, asserted[4], obj{"data": obj{"values": obj{"email_addresses": []any{"kat@umbrella.example"}, "name": obj{"first_name": "", "last_name": "Johnson", "full_name": "Johnson"}}}})
	equal(t, progress[len(progress)-1], 6)

	// A record this token may not edit fails on its own; the rest of the push goes on.
	_, locked := attio(map[string]handler{"PUT /v2/objects/people/records": func(b obj) answer {
		if b["data"].(obj)["values"].(obj)["email_addresses"].([]any)[0] == "ada@acme.example" {
			return answer{status: 403, body: obj{"status_code": 403, "type": "auth_error", "code": "unauthorized", "message": "You do not have the necessary permissions to update this record."}}
		}
		return answer{body: obj{"data": obj{"id": obj{"record_id": "rec-grace"}, "upsert_result": "created"}}}
	}})
	out, err := AttioPush(context.Background(), locked, "people", records[:2], fields, nil)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, out, []Outcome{
		{Key: "r1", Status: "failed", Error: "Attio: You do not have the necessary permissions to update this record."},
		{Key: "r2", Status: "created", ID: "rec-grace"},
	})

	// A token Attio turns away ends the push.
	for _, a := range []answer{
		{status: 401, body: obj{"status_code": 401, "type": "auth_error", "code": "invalid_token", "message": "Invalid token"}},
	} {
		_, bad := attio(map[string]handler{"PUT /v2/objects/people/records": func(obj) answer { return a }})
		_, err := AttioPush(context.Background(), bad, "people", records[:1], fields, nil)
		if err == nil || !strings.Contains(err.Error(), "Attio") {
			t.Fatal(err)
		}
		var e *Error
		if !errors.As(err, &e) || !e.Fatal {
			t.Fatal("not fatal", err)
		}
	}
}

func TestAttioUpsertQuery(t *testing.T) {
	f, c := attio(map[string]handler{
		"PUT /v2/objects/companies/records": func(obj) answer {
			return answer{body: obj{"data": obj{"id": obj{"record_id": "rec-acme"}, "upsert_result": "unchanged"}}}
		},
	})
	out, err := AttioPush(context.Background(), c, "companies", []Record{
		{Key: "c1", Properties: Props{{"domains", "www.acme.example"}, {"name", "Acme"}}}, // cleaned by ToAttioValue before a push
		{Key: "c2", Properties: Props{{"name", "No domain"}}},
	}, []Property{{Name: "domains", Type: "domain", Multiselect: ptr(true)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, out, []Outcome{{Key: "c1", Status: "updated", ID: "rec-acme"}, {Key: "c2", Status: "skipped", Error: "no domain"}})
	// Matched on the domain, and lists are added to rather than replaced.
	equal(t, f.calls[0].query, "matching_attribute=domains&multiselect_values=add")
	equal(t, f.calls[0].body, obj{"data": obj{"values": obj{"domains": []any{"www.acme.example"}, "name": "Acme"}}})
}

func TestAttioList(t *testing.T) {
	f, c := attio(map[string]handler{
		"POST /v2/objects/people/records/query": func(b obj) answer {
			if b["offset"] == float64(0) {
				return answer{body: obj{"data": []obj{
					attioRecord("rec-1", obj{
						"name":            []obj{{"first_name": "Ada", "last_name": "Lovelace", "full_name": "Ada Lovelace", "active_until": nil}},
						"email_addresses": []obj{{"email_address": "old@acme.example", "active_until": "2026-01-01T00:00:00Z"}, {"email_address": "ada@acme.example", "active_until": nil}},
						"job_title":       []obj{{"value": "Engineer", "active_until": nil}},
						"seats":           []obj{{"value": 12, "active_until": nil}},
					}),
					attioRecord("rec-2", obj{"name": []obj{{"full_name": "Grace Hopper", "first_name": "Grace", "last_name": "Hopper"}}, "phone_numbers": []obj{{"phone_number": "+15550100", "original_phone_number": "+1 555 0100"}}}),
				}}}
			}
			return answer{body: obj{"data": []obj{attioRecord("rec-3", obj{"name": []obj{{"full_name": "Alan Turing", "first_name": "Alan", "last_name": "Turing"}}})}}}
		},
	})
	pulled := timedErr(t, "reading 3 Attio people", func() ([]Pulled, error) {
		return attioListPage(context.Background(), c, "people", []string{"name", "first_name", "email_addresses", "job_title", "phone_numbers", "seats"}, 10, 2)
	})
	equal(t, pulled, []Pulled{
		{ID: "rec-1", Values: map[string]string{"name": "Ada Lovelace", "first_name": "Ada", "email_addresses": "ada@acme.example", "job_title": "Engineer", "seats": "12"}, CreatedAt: "2026-12-01T00:00:00.000000000Z"},
		{ID: "rec-2", Values: map[string]string{"name": "Grace Hopper", "first_name": "Grace", "phone_numbers": "+15550100"}, CreatedAt: "2026-12-01T00:00:00.000000000Z"},
		{ID: "rec-3", Values: map[string]string{"name": "Alan Turing", "first_name": "Alan"}, CreatedAt: "2026-12-01T00:00:00.000000000Z"},
	})
	equal(t, f.calls[0].body, obj{"limit": float64(2), "offset": float64(0)})
	equal(t, f.calls[1].body, obj{"limit": float64(2), "offset": float64(2)})
	equal(t, len(f.calls), 2) // the second page was short, so that was the last
}

func TestToAttioValue(t *testing.T) {
	type c struct {
		typ, raw string
		want     any
		ok       bool
	}
	for _, tc := range []c{{"number", "$1,200.50", 1200.5, true}, {"number", "lots", nil, false}, {"date", "2026-12-31T10:00:00Z", "2026-12-31", true},
		{"checkbox", "Yes", true, true}, {"checkbox", "false", false, true}, {"checkbox", "maybe", nil, false},
		{"email-address", "not an email", nil, false}, {"email-address", "Ada@Acme.example", "Ada@Acme.example", true},
		{"phone-number", "+1 (415) 555-0142", "+14155550142", true}, {"phone-number", "415 555 0142", nil, false},
		// www. goes: Attio matches companies on the domain, and www.acme.example would be a second Acme.
		{"domain", "https://www.Acme.example/about?x=1", "acme.example", true}, {"domain", "www.globex.example.", "globex.example", true}, {"domain", "acme", nil, false},
		{"text", "  hi  ", "hi", true}, {"text", "", nil, false}} {
		got, ok := ToAttioValue(tc.typ, tc.raw)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("%s %q: %v %v", tc.typ, tc.raw, got, ok)
		}
	}
}

func ptr[T any](v T) *T { return &v }
