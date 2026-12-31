package crm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func equal[T any](t *testing.T, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("\n got: %#v\nwant: %#v", got, want)
	}
}

type obj = map[string]any

// answer is a fake API's reply: a status (200 when 0), a body marshalled as JSON, and headers.
type answer struct {
	status int
	body   any
	header map[string]string
}

type handler func(body obj) answer

type call struct {
	method, path, auth string
	body               obj
	query              string
}

// fakeAPI routes "METHOD /path" to handlers and records every request. Waits are recorded, not slept.
type fakeAPI struct {
	routes map[string]handler
	calls  []call
	sleeps []time.Duration
}

func (f *fakeAPI) ctx(base string) *Context {
	return &Context{Token: "pat-na1-test", BaseURL: base, ProviderContext: core.ProviderContext{
		Sleep: func(_ context.Context, d time.Duration) error { f.sleeps = append(f.sleeps, d); return nil },
		Fetch: func(req *http.Request) (*http.Response, error) {
			var body obj
			if req.Body != nil {
				raw, _ := io.ReadAll(req.Body)
				_ = json.Unmarshal(raw, &body)
			}
			// A request without a body hands its query to the handler instead.
			if body == nil && len(req.URL.Query()) > 0 {
				body = obj{}
				for k, v := range req.URL.Query() {
					body[k] = v[0]
				}
			}
			auth := req.Header.Get("authorization")
			if tok := req.Header.Get("x-api-token"); tok != "" {
				auth = "x-api-token " + tok
			}
			f.calls = append(f.calls, call{req.Method, req.URL.Path, auth, body, req.URL.RawQuery})
			h, ok := f.routes[req.Method+" "+req.URL.Path]
			a := answer{status: 404, body: obj{"status": "error", "message": "no route"}}
			if ok {
				a = h(body)
			}
			if a.status == 0 {
				a.status = 200
			}
			raw, _ := json.Marshal(a.body)
			hdr := http.Header{"Content-Type": {"application/json"}}
			for k, v := range a.header {
				hdr.Set(k, v)
			}
			return &http.Response{StatusCode: a.status, Header: hdr, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
		},
	}}
}

func hubspot(routes map[string]handler) (*fakeAPI, *Context) {
	f := &fakeAPI{routes: routes}
	return f, f.ctx("")
}

const (
	upsertRoute = "POST /crm/objects/2026-09/contacts/batch/upsert"
	searchRoute = "POST /crm/objects/2026-09/companies/search"
	createRoute = "POST /crm/objects/2026-09/companies/batch/create"
	updateRoute = "POST /crm/objects/2026-09/companies/batch/update"
)

func inputs(body obj) []obj {
	var out []obj
	for _, i := range body["inputs"].([]any) {
		out = append(out, i.(obj))
	}
	return out
}

// upsertAll creates every contact whose email has "new" in it, and updates the rest.
func upsertAll(body obj) answer {
	var results []obj
	for _, inp := range inputs(body) {
		id := inp["id"].(string)
		results = append(results, obj{"id": "c" + id, "new": strings.Contains(id, "new"), "properties": obj{"email": id},
			"objectWriteTraceId": inp["objectWriteTraceId"], "archived": false})
	}
	return answer{body: obj{"status": "COMPLETE", "results": results}}
}

func props(kv ...string) Props {
	var p Props
	for i := 0; i+1 < len(kv); i += 2 {
		p = append(p, Prop{kv[i], kv[i+1]})
	}
	return p
}

func timed[T any](t *testing.T, what string, fn func() T) T {
	t.Helper()
	start := time.Now()
	v := fn()
	testutil.Within(t, what, time.Since(start), testutil.ColdCall)
	return v
}

func push(t *testing.T, c *Context, object string, records []Record) []Outcome {
	t.Helper()
	out, err := HubspotPush(context.Background(), c, object, records, nil)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHubspot(t *testing.T) {
	bg := context.Background()
	t.Run("hubspot properties > lists writable, visible properties with their types, using a Bearer token", func(t *testing.T) {
		f, c := hubspot(map[string]handler{"GET /crm/properties/2026-09/contacts": func(obj) answer {
			return answer{body: obj{"results": []obj{
				{"name": "email", "label": "Email", "type": "string", "fieldType": "text", "hasUniqueValue": false, "modificationMetadata": obj{"readOnlyValue": false}},
				{"name": "jobtitle", "label": "Job Title", "type": "string", "fieldType": "text", "modificationMetadata": obj{"readOnlyValue": false}},
				{"name": "hs_object_id", "label": "Record ID", "type": "number", "fieldType": "number", "modificationMetadata": obj{"readOnlyValue": true}},
				{"name": "secret_flag", "label": "Hidden", "type": "bool", "fieldType": "booleancheckbox", "hidden": true, "modificationMetadata": obj{"readOnlyValue": false}},
				{"name": "score", "label": "Score", "type": "number", "fieldType": "calculation_equation", "calculated": true, "modificationMetadata": obj{"readOnlyValue": false}},
				{"name": "numemployees", "label": "Employees", "type": "number", "fieldType": "number", "modificationMetadata": obj{"readOnlyValue": false}},
			}}}
		}})
		ps := timed(t, "properties", func() []Property {
			ps, err := HubspotProperties(bg, c, "contacts")
			if err != nil {
				t.Fatal(err)
			}
			return ps
		})
		var names []string
		for _, p := range ps {
			names = append(names, p.Name)
		}
		// Kept in HubSpot's own order, which groups related fields.
		equal(t, names, []string{"email", "jobtitle", "numemployees"})
		equal(t, ps[0], Property{Name: "email", Label: "Email", Type: "string"})
		equal(t, f.calls[0].auth, "Bearer pat-na1-test")
	})
	t.Run("hubspot properties > explains a rejected token and a missing scope", func(t *testing.T) {
		_, rejected := hubspot(map[string]handler{"GET /crm/properties/2026-09/contacts": func(obj) answer {
			return answer{status: 401, body: obj{"status": "error", "message": "Authentication credentials not found."}}
		}})
		if _, err := HubspotProperties(bg, rejected, "contacts"); err == nil || !strings.Contains(err.Error(), "HubSpot rejected the token") {
			t.Fatal(err)
		}
		_, scope := hubspot(map[string]handler{"GET /crm/properties/2026-09/companies": func(obj) answer {
			return answer{status: 403, body: obj{"status": "error", "message": "This app hasn't been granted all required scopes", "category": "MISSING_SCOPES"}}
		}})
		if _, err := HubspotProperties(bg, scope, "companies"); err == nil || !strings.Contains(strings.ToLower(err.Error()), "scope") {
			t.Fatal(err)
		}
	})
	t.Run("toHubspotValue > cleans values for the property's type, and drops what HubSpot would reject", func(t *testing.T) {
		v := func(typ, raw string) any {
			s, ok := ToHubspotValue(typ, raw)
			if !ok {
				return nil
			}
			return s
		}
		_, d := testutil.Fastest(3, func() any { return v("number", "$1,200,000") })
		testutil.Within(t, "one value", d, time.Millisecond)
		equal(t, []any{v("number", "$1,200,000"), v("number", " 42.5 "), v("number", "51-200"), v("bool", "Yes"), v("bool", "false"), v("bool", "maybe"),
			v("date", "2026-03-04"), v("date", "2026-03-04T10:00:00Z"), v("date", "last spring"), v("string", "  Head of Sales "), v("string", "")},
			[]any{"1200000", "42.5", nil, "true", "false", nil, "2026-03-04", "2026-03-04", nil, "Head of Sales", nil})
		equal(t, len(v("string", strings.Repeat("x", 70_000)).(string)), 65_536)
	})

	t.Run("hubspot push: contacts > upserts by email in batches of 100 and reports created vs updated", func(t *testing.T) {
		f, c := hubspot(map[string]handler{upsertRoute: upsertAll})
		var records []Record
		for i := 0; i < 250; i++ {
			email := fmt.Sprintf("old%d@acme.example", i)
			if i%2 == 1 {
				email = fmt.Sprintf("new%d@acme.example", i)
			}
			records = append(records, Record{Key: fmt.Sprintf("row%d", i), Properties: props("email", email, "firstname", "Ada")})
		}
		var progress []int
		out, err := HubspotPush(bg, c, "contacts", records, func(done, _ int) { progress = append(progress, done) })
		if err != nil {
			t.Fatal(err)
		}
		equal(t, HubspotBatch, 100)
		var sizes []int
		for _, cl := range f.calls {
			sizes = append(sizes, len(inputs(cl.body)))
		}
		equal(t, sizes, []int{100, 100, 50})
		equal(t, inputs(f.calls[0].body)[0], obj{"id": "old0@acme.example", "idProperty": "email", "objectWriteTraceId": "row0",
			"properties": obj{"email": "old0@acme.example", "firstname": "Ada"}})
		equal(t, len(out), 250)
		equal(t, out[0], Outcome{Key: "row0", Status: "updated", ID: "cold0@acme.example"})
		equal(t, out[1], Outcome{Key: "row1", Status: "created", ID: "cnew1@acme.example"})
		equal(t, progress, []int{100, 200, 250})
	})
	t.Run("hubspot push: contacts > skips rows without a usable email, and duplicate emails after the first", func(t *testing.T) {
		f, c := hubspot(map[string]handler{upsertRoute: upsertAll})
		out := push(t, c, "contacts", []Record{
			{Key: "a", Properties: props("email", "Ada@Acme.example")},
			{Key: "b", Properties: props("firstname", "No email")},
			{Key: "c", Properties: props("email", "not an email")},
			{Key: "d", Properties: props("email", "ada@acme.example")},
		})
		equal(t, inputs(f.calls[0].body)[0]["id"], any("ada@acme.example"))
		equal(t, len(inputs(f.calls[0].body)), 1)
		equal(t, out, []Outcome{{Key: "a", Status: "updated", ID: "cada@acme.example"}, {Key: "b", Status: "skipped", Error: "no email"},
			{Key: "c", Status: "skipped", Error: "no email"}, {Key: "d", Status: "skipped", Error: "same email as another row in this push"}})
	})
	t.Run("hubspot push: contacts > maps a 207's per-record errors back to rows", func(t *testing.T) {
		_, c := hubspot(map[string]handler{upsertRoute: func(body obj) answer {
			return answer{status: 207, body: obj{"status": "COMPLETE",
				"results":   []obj{{"id": "1", "new": true, "properties": obj{"email": inputs(body)[0]["id"]}, "objectWriteTraceId": "a"}},
				"numErrors": 1,
				"errors": []obj{{"status": "error", "category": "VALIDATION_ERROR", "message": "Property values were not valid: lifecyclestage",
					"context": obj{"objectWriteTraceId": []string{"b"}}}}}}
		}})
		out := push(t, c, "contacts", []Record{{Key: "a", Properties: props("email", "a@acme.example")},
			{Key: "b", Properties: props("email", "b@acme.example", "lifecyclestage", "bogus")}})
		equal(t, out, []Outcome{{Key: "a", Status: "created", ID: "1"}, {Key: "b", Status: "failed", Error: "Property values were not valid: lifecyclestage"}})
	})
	t.Run("hubspot push: contacts > when HubSpot rejects a whole batch, retries rows one by one so only the bad one fails", func(t *testing.T) {
		f, c := hubspot(map[string]handler{upsertRoute: func(body obj) answer {
			for _, i := range inputs(body) {
				if i["properties"].(obj)["lifecyclestage"] == "bogus" {
					return answer{status: 400, body: obj{"status": "error", "message": "Property values were not valid", "category": "VALIDATION_ERROR"}}
				}
			}
			return upsertAll(body)
		}})
		out := push(t, c, "contacts", []Record{{Key: "a", Properties: props("email", "new-a@acme.example")},
			{Key: "b", Properties: props("email", "b@acme.example", "lifecyclestage", "bogus")}, {Key: "c", Properties: props("email", "c@acme.example")}})
		var sizes []int
		for _, cl := range f.calls {
			sizes = append(sizes, len(inputs(cl.body)))
		}
		equal(t, sizes, []int{3, 1, 1, 1})
		equal(t, []string{out[0].Status, out[1].Status, out[2].Status}, []string{"created", "failed", "updated"})
		if !strings.Contains(out[1].Error, "not valid") {
			t.Fatal(out[1].Error)
		}
	})
	t.Run("hubspot push: contacts > waits and retries when rate limited", func(t *testing.T) {
		n := 0
		f, c := hubspot(map[string]handler{upsertRoute: func(body obj) answer {
			n++
			if n == 1 {
				return answer{status: 429, body: obj{"status": "error", "message": "rate limit", "errorType": "RATE_LIMIT"}, header: map[string]string{"retry-after": "2"}}
			}
			return upsertAll(body)
		}})
		out := timed(t, "a retried push with recorded waits", func() []Outcome {
			return push(t, c, "contacts", []Record{{Key: "a", Properties: props("email", "a@acme.example")}})
		})
		equal(t, out[0].Status, "updated")
		equal(t, f.sleeps, []time.Duration{2 * time.Second})
	})
	t.Run("hubspot push: contacts > stops with a clear error on a rejected token rather than failing every row", func(t *testing.T) {
		f, c := hubspot(map[string]handler{upsertRoute: func(obj) answer { return answer{status: 401, body: obj{"status": "error", "message": "expired"}} }})
		var records []Record
		for i := 0; i < 150; i++ {
			records = append(records, Record{Key: fmt.Sprintf("r%d", i), Properties: props("email", fmt.Sprintf("r%d@acme.example", i))})
		}
		_, err := HubspotPush(bg, c, "contacts", records, nil)
		if err == nil || !strings.Contains(err.Error(), "HubSpot rejected the token") {
			t.Fatal(err)
		}
		equal(t, len(f.calls), 1)
	})
	t.Run("hubspot push: contacts > pushes 1,000 contacts in under 200 ms of our own time", func(t *testing.T) {
		_, c := hubspot(map[string]handler{upsertRoute: upsertAll})
		var records []Record
		for i := 0; i < 1000; i++ {
			records = append(records, Record{Key: fmt.Sprintf("r%d", i), Properties: props("email", fmt.Sprintf("r%d@acme.example", i), "firstname", "A", "lastname", "B")})
		}
		out, d := testutil.Fastest(3, func() []Outcome { return push(t, c, "contacts", records) })
		for _, o := range out {
			if o.Status != "updated" {
				t.Fatal(o)
			}
		}
		testutil.Within(t, "1,000 contacts", d, 200*time.Millisecond)
	})

	t.Run("hubspot push: companies > finds existing companies by domain, updates them, and creates the rest", func(t *testing.T) {
		f, c := hubspot(map[string]handler{
			searchRoute: func(body obj) answer {
				values := body["filterGroups"].([]any)[0].(obj)["filters"].([]any)[0].(obj)["values"].([]any)
				results := []obj{}
				for _, v := range values {
					if v == "acme.example" {
						results = append(results, obj{"id": "900", "properties": obj{"domain": "acme.example"}})
					}
				}
				return answer{body: obj{"total": len(results), "results": results}}
			},
			updateRoute: func(body obj) answer {
				var r []obj
				for _, i := range inputs(body) {
					r = append(r, obj{"id": i["id"], "properties": i["properties"]})
				}
				return answer{body: obj{"status": "COMPLETE", "results": r}}
			},
			createRoute: func(body obj) answer {
				var r []obj
				for n, i := range inputs(body) {
					r = append(r, obj{"id": fmt.Sprintf("new%d", n), "properties": i["properties"]})
				}
				return answer{status: 201, body: obj{"status": "COMPLETE", "results": r}}
			},
		})
		out := timed(t, "a company push", func() []Outcome {
			return push(t, c, "companies", []Record{
				{Key: "a", Properties: props("domain", "https://www.Acme.example/about", "name", "Acme")},
				{Key: "b", Properties: props("domain", "globex.example", "name", "Globex")},
				{Key: "c", Properties: props("name", "No domain")},
			})
		})
		find := func(suffix string) obj {
			for _, cl := range f.calls {
				if strings.HasSuffix(cl.path, suffix) {
					return cl.body
				}
			}
			t.Fatalf("no call to %s", suffix)
			return nil
		}
		equal(t, find("/search")["filterGroups"].([]any)[0].(obj)["filters"].([]any)[0].(obj),
			obj{"propertyName": "domain", "operator": "IN", "values": []any{"acme.example", "globex.example"}})
		equal(t, inputs(find("/batch/update")), []obj{{"id": "900", "objectWriteTraceId": "a", "properties": obj{"domain": "acme.example", "name": "Acme"}}})
		equal(t, inputs(find("/batch/create")), []obj{{"associations": []any{}, "objectWriteTraceId": "b", "properties": obj{"domain": "globex.example", "name": "Globex"}}})
		equal(t, out, []Outcome{{Key: "a", Status: "updated", ID: "900"}, {Key: "b", Status: "created", ID: "new0"}, {Key: "c", Status: "skipped", Error: "no domain"}})
	})
	t.Run("hubspot push: companies > updates a company it pushed before by its record ID, without searching", func(t *testing.T) {
		f, c := hubspot(map[string]handler{updateRoute: func(body obj) answer {
			var r []obj
			for _, i := range inputs(body) {
				r = append(r, obj{"id": i["id"], "properties": i["properties"]})
			}
			return answer{body: obj{"status": "COMPLETE", "results": r}}
		}})
		out := push(t, c, "companies", []Record{{Key: "a", RemoteID: "777", Properties: props("domain", "acme.example", "name", "Acme Inc")}})
		equal(t, len(f.calls), 1)
		equal(t, f.calls[0].path, "/crm/objects/2026-09/companies/batch/update")
		equal(t, out, []Outcome{{Key: "a", Status: "updated", ID: "777"}})
	})
}
