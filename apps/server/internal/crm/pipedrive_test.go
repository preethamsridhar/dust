package crm

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const pdCustom = "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2" // a custom field's 40-character key

func pipedrive(routes map[string]handler) (*fakeAPI, *Context) {
	f := &fakeAPI{routes: routes}
	c := f.ctx("https://pd.example/api/v2")
	c.Token = "pd-token"
	return f, c
}

func TestPipedriveFields(t *testing.T) {
	f, c := pipedrive(map[string]handler{
		"GET /api/v2/personFields": func(q obj) answer {
			if q["cursor"] == nil {
				return answer{body: obj{"success": true, "data": []obj{
					{"field_code": "name", "field_name": "Name", "field_type": "varchar", "is_custom_field": false},
					{"field_code": pdCustom, "field_name": "AI opener", "field_type": "text", "is_custom_field": true},
				}, "additional_data": obj{"next_cursor": "c2"}}}
			}
			return answer{body: obj{"success": true, "data": []obj{
				{"field_code": "b" + pdCustom[1:], "field_name": "Seats", "field_type": "double", "is_custom_field": true},
				{"field_code": "c" + pdCustom[1:], "field_name": "Tier", "field_type": "enum", "is_custom_field": true}, // option ids: not written from text
			}, "additional_data": obj{"next_cursor": nil}}}
		},
	})
	fields := timedErr(t, "listing Pipedrive person fields", func() ([]Property, error) {
		return PipedriveFields(context.Background(), c, "persons")
	})
	var names []string
	for _, p := range fields {
		names = append(names, p.Name+":"+p.Label+":"+p.Type)
	}
	equal(t, names, []string{"name:Name:varchar", "first_name:First name:varchar", "last_name:Last name:varchar", "email:Email:email", "phone:Phone:phone",
		pdCustom + ":AI opener:text", "b" + pdCustom[1:] + ":Seats:double"})
	equal(t, f.calls[0].auth, "x-api-token pd-token")
}

func TestPipedrivePush(t *testing.T) {
	var created, patched []obj
	_, c := pipedrive(map[string]handler{
		"GET /api/v2/persons/search": func(q obj) answer {
			if q["term"] == "grace@globex.example" && q["fields"] == "email" && q["exact_match"] == "true" {
				return answer{body: obj{"success": true, "data": obj{"items": []obj{{"result_score": 1, "item": obj{"id": 77, "name": "Grace Hopper"}}}}}}
			}
			return answer{body: obj{"success": true, "data": obj{"items": []obj{}}}}
		},
		"POST /api/v2/persons": func(b obj) answer {
			created = append(created, b)
			if b["name"] == "Bad" {
				return answer{status: 400, body: obj{"success": false, "error": "Validation failed", "error_info": "custom field value is too long"}}
			}
			return answer{body: obj{"success": true, "data": obj{"id": 100 + len(created)}}}
		},
		"PATCH /api/v2/persons/77": func(b obj) answer {
			patched = append(patched, b)
			return answer{body: obj{"success": true, "data": obj{"id": 77}}}
		},
		"PATCH /api/v2/persons/55": func(b obj) answer {
			patched = append(patched, b)
			return answer{body: obj{"success": true, "data": obj{"id": 55}}}
		},
	})
	records := []Record{
		{Key: "r1", Properties: Props{{"email", "ada@acme.example"}, {"first_name", "Ada"}, {"last_name", "Lovelace"}, {pdCustom, "Loved your talk"}}},
		{Key: "r2", Properties: Props{{"email", "grace@globex.example"}, {"name", "Grace Hopper"}, {"phone", "+1 555 0100"}}},
		{Key: "r3", Properties: Props{{"email", "x@initech.example"}, {"name", "Alan T"}}, RemoteID: "55"},
		{Key: "r4", Properties: Props{{"email", "solo@acme.example"}}},
		{Key: "r5", Properties: Props{{"first_name", "No email"}}},
		{Key: "r6", Properties: Props{{"email", "bad@acme.example"}, {"name", "Bad"}}},
		{Key: "r7", Properties: Props{{"email", "kat@umbrella.example"}, {"last_name", "Johnson"}}},
	}
	var progress []int
	out := timedErr(t, "pushing 7 people to Pipedrive", func() ([]Outcome, error) {
		return PipedrivePush(context.Background(), c, "persons", records, func(done int) { progress = append(progress, done) })
	})
	equal(t, out, []Outcome{
		{Key: "r1", Status: "created", ID: "101"},
		{Key: "r2", Status: "updated", ID: "77"},
		{Key: "r3", Status: "updated", ID: "55"},
		{Key: "r4", Status: "failed", Error: "Pipedrive needs a name to create a person: map a Name, First name or Last name column"},
		{Key: "r5", Status: "skipped", Error: "no email"},
		{Key: "r6", Status: "failed", Error: "Pipedrive: Validation failed (custom field value is too long)"},
		{Key: "r7", Status: "created", ID: "103"},
	})
	// A new person gets their email and phone; first and last name go together, or one alone as the name.
	equal(t, created[0], obj{"first_name": "Ada", "last_name": "Lovelace", "emails": []any{obj{"value": "ada@acme.example", "primary": true, "label": "work"}},
		"custom_fields": obj{pdCustom: "Loved your talk"}})
	equal(t, created[2], obj{"name": "Johnson", "emails": []any{obj{"value": "kat@umbrella.example", "primary": true, "label": "work"}}})
	// An existing person is updated, but their emails and phones are left as Pipedrive has them.
	equal(t, patched, []obj{{"name": "Grace Hopper"}, {"name": "Alan T"}})
	equal(t, progress[len(progress)-1], 7)

	// A token Pipedrive turns away ends the push.
	_, bad := pipedrive(map[string]handler{"GET /api/v2/persons/search": func(obj) answer {
		return answer{status: 401, body: obj{"success": false, "error": "unauthorized access"}}
	}})
	if _, err := PipedrivePush(context.Background(), bad, "persons", records[:1], nil); err == nil || !strings.Contains(err.Error(), "Pipedrive didn't accept the API token") {
		t.Fatal(err)
	}
}

func TestPipedriveOrganizationsAndList(t *testing.T) {
	var created []obj
	_, c := pipedrive(map[string]handler{
		"GET /api/v2/organizations/search": func(q obj) answer {
			return answer{body: obj{"success": true, "data": obj{"items": []obj{}}}}
		},
		"POST /api/v2/organizations": func(b obj) answer {
			created = append(created, b)
			return answer{body: obj{"success": true, "data": obj{"id": 9}}}
		},
		"GET /api/v2/persons": func(q obj) answer {
			if q["cursor"] == nil {
				return answer{body: obj{"success": true, "data": []obj{{"id": 1, "name": "Ada Lovelace", "first_name": "Ada", "add_time": "2026-12-01T00:00:00Z",
					"emails":        []obj{{"value": "old@acme.example", "primary": false}, {"value": "ada@acme.example", "primary": true}},
					"custom_fields": obj{pdCustom: obj{"value": 1500, "currency": "USD"}}}}, "additional_data": obj{"next_cursor": "n2"}}}
			}
			return answer{body: obj{"success": true, "data": []obj{{"id": 2, "name": "Grace Hopper", "emails": []obj{}, "phones": []obj{{"value": "+1 555 0100", "primary": true}}}},
				"additional_data": obj{"next_cursor": nil}}}
		},
	})
	out, err := PipedrivePush(context.Background(), c, "organizations", []Record{
		{Key: "o1", Properties: Props{{"name", "Acme"}, {"website", "https://acme.example"}, {"address", "1 Main St, Denver"}}},
		{Key: "o2", Properties: Props{{"website", "https://nameless.example"}}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, out, []Outcome{{Key: "o1", Status: "created", ID: "9"}, {Key: "o2", Status: "skipped", Error: "no name"}})
	equal(t, created, []obj{{"name": "Acme", "website": "https://acme.example", "address": obj{"value": "1 Main St, Denver"}}})

	pulled := timedErr(t, "reading 2 Pipedrive people", func() ([]Pulled, error) {
		return PipedriveList(context.Background(), c, "persons", []string{"name", "email", "phone", pdCustom}, 10)
	})
	equal(t, pulled, []Pulled{
		{ID: "1", Values: map[string]string{"name": "Ada Lovelace", "email": "ada@acme.example", pdCustom: "1500"}, CreatedAt: "2026-12-01T00:00:00Z"},
		{ID: "2", Values: map[string]string{"name": "Grace Hopper", "phone": "+1 555 0100"}},
	})
}

func TestToPipedriveValue(t *testing.T) {
	type c struct {
		typ, raw string
		want     any
		ok       bool
	}
	for _, tc := range []c{{"double", "$1,200.50", 1200.5, true}, {"double", "lots", nil, false}, {"date", "2026-12-31T10:00:00Z", "2026-12-31", true},
		{"date", "soon", nil, false}, {"varchar", "  hi  ", "hi", true}, {"varchar", strings.Repeat("x", 300), strings.Repeat("x", 255), true},
		{"email", "not an email", nil, false}, {"email", "Ada@Acme.example", "Ada@Acme.example", true}, {"text", "", nil, false}} {
		got, ok := ToPipedriveValue(tc.typ, tc.raw)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Fatalf("%s %q: %v %v", tc.typ, tc.raw, got, ok)
		}
	}
}

// timedErr runs fn within the cold-call budget and fails on its error.
func timedErr[T any](t *testing.T, what string, fn func() (T, error)) T {
	t.Helper()
	start := time.Now()
	v, err := fn()
	testutil.Within(t, what, time.Since(start), testutil.ColdCall)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
