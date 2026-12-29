package crm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const (
	sfOrg  = "https://acme.my.salesforce.com"
	sfData = "/services/data/v66.0"
)

type sfHandler func(body any, u *url.URL) answer

type sfCallRec struct {
	method, path, auth string
	body               any
	form               url.Values
}

type fakeSF struct {
	routes map[string]sfHandler
	token  func(form url.Values) answer
	calls  []sfCallRec
	logins int
	c      *SalesforceContext
}

// newSF is a fake Salesforce org. Routes are "METHOD /path" (data paths without the version prefix).
func newSF(routes map[string]sfHandler, token func(url.Values) answer) *fakeSF {
	if token == nil {
		token = func(url.Values) answer {
			return answer{body: obj{"access_token": "00Dtok!1", "instance_url": sfOrg, "token_type": "Bearer"}}
		}
	}
	f := &fakeSF{routes: routes, token: token}
	reply := func(a answer) *http.Response {
		if a.status == 0 {
			a.status = 200
		}
		raw, _ := json.Marshal(a.body)
		return &http.Response{StatusCode: a.status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw)))}
	}
	f.c = &SalesforceContext{
		Credentials: SalesforceCredentials{Domain: "acme.my.salesforce.com", ClientID: "3MVG9key", ClientSecret: "s3cret"},
		Session:     &SalesforceSession{},
	}
	f.c.Sleep = func(context.Context, time.Duration) error { return nil }
	f.c.Fetch = func(req *http.Request) (*http.Response, error) {
		var raw []byte
		if req.Body != nil {
			raw, _ = io.ReadAll(req.Body)
		}
		if req.URL.Path == "/services/oauth2/token" {
			f.logins++
			form, _ := url.ParseQuery(string(raw))
			f.calls = append(f.calls, sfCallRec{method: req.Method, path: req.URL.Path, form: form})
			return reply(f.token(form)), nil
		}
		var body any
		if len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		path := strings.TrimPrefix(req.URL.Path, sfData)
		f.calls = append(f.calls, sfCallRec{method: req.Method, path: path, body: body, auth: req.Header.Get("authorization")})
		h, ok := f.routes[req.Method+" "+path]
		if !ok {
			return reply(answer{status: 404, body: []obj{{"errorCode": "NOT_FOUND", "message": "no route " + req.Method + " " + path}}}), nil
		}
		return reply(h(body, req.URL)), nil
	}
	return f
}

func pb(b bool) *bool { return &b }
func ip(n int) *int   { return &n }

var leadFields = []Property{
	{Name: "Email", Label: "Email", Type: "email", Createable: pb(true), Updateable: pb(true), RequiredOnCreate: pb(false)},
	{Name: "FirstName", Label: "First Name", Type: "string", MaxLength: ip(40), Createable: pb(true), Updateable: pb(true), RequiredOnCreate: pb(false)},
	{Name: "LastName", Label: "Last Name", Type: "string", MaxLength: ip(80), Createable: pb(true), Updateable: pb(true), RequiredOnCreate: pb(true)},
	{Name: "Company", Label: "Company", Type: "string", MaxLength: ip(255), Createable: pb(true), Updateable: pb(true), RequiredOnCreate: pb(true)},
	{Name: "LeadSource", Label: "Lead Source", Type: "picklist", Createable: pb(true), Updateable: pb(false), RequiredOnCreate: pb(false)},
}

func sfRecords(body any) []obj {
	var out []obj
	for _, r := range body.(obj)["records"].([]any) {
		out = append(out, r.(obj))
	}
	return out
}

// okAll answers every create/update with success and made-up ids.
func okAll(prefix string) sfHandler {
	return func(body any, _ *url.URL) answer {
		var res []obj
		for i, r := range sfRecords(body) {
			id, _ := r["Id"].(string)
			if id == "" {
				id = fmt.Sprintf("%s%012d", prefix, i)
			}
			res = append(res, obj{"id": id, "success": true, "errors": []any{}})
		}
		return answer{body: res}
	}
}

func emptyQuery(any, *url.URL) answer { return answer{body: obj{"done": true, "records": []any{}}} }

func lead(key string, remoteID string, kv ...string) Record {
	return Record{Key: key, Properties: props(kv...), RemoteID: remoteID}
}

func TestSalesforce(t *testing.T) {
	bg := context.Background()
	t.Run("salesforceDomain > normalizes what people paste and refuses anything that isn't Salesforce", func(t *testing.T) {
		d := func(s string) string {
			v, err := SalesforceDomain(s, false)
			if err != nil {
				t.Fatalf("%s: %v", s, err)
			}
			return v
		}
		_, took := testutil.Fastest(3, func() string { return d("acme.my.salesforce.com/") })
		testutil.Within(t, "normalize", took, time.Millisecond)
		equal(t, []string{d("acme.my.salesforce.com/"), d(" https://acme.my.salesforce.com/lightning/page/home "), d("https://acme.lightning.force.com"),
			d("https://acme--dev.sandbox.my.salesforce.com")}, []string{sfOrg, sfOrg, sfOrg, "https://acme--dev.sandbox.my.salesforce.com"})
		for _, bad := range []string{"https://evil.example", "http://acme.my.salesforce.com", "https://salesforce.com.evil.example", "not a url at all"} {
			if _, err := SalesforceDomain(bad, false); err == nil || !strings.Contains(err.Error(), "My Domain URL") {
				t.Fatalf("%s: %v", bad, err)
			}
		}
	})

	t.Run("salesforceFields > logs in with client credentials, then lists writable fields and what a create needs", func(t *testing.T) {
		sf := newSF(map[string]sfHandler{"GET /sobjects/Lead/describe": func(any, *url.URL) answer {
			return answer{body: obj{"fields": []obj{
				{"name": "Id", "label": "Lead ID", "type": "id", "createable": false, "updateable": false, "nillable": false},
				{"name": "LastName", "label": "Last Name", "type": "string", "length": 80, "createable": true, "updateable": true, "nillable": false, "defaultedOnCreate": false},
				{"name": "Company", "label": "Company", "type": "string", "length": 255, "createable": true, "updateable": true, "nillable": false, "defaultedOnCreate": false},
				{"name": "Status", "label": "Lead Status", "type": "picklist", "createable": true, "updateable": true, "nillable": false, "defaultedOnCreate": true},
				{"name": "Email", "label": "Email", "type": "email", "length": 80, "createable": true, "updateable": true, "nillable": true},
				{"name": "Name", "label": "Full Name", "type": "string", "createable": false, "updateable": false, "nillable": false},
				{"name": "Score__c", "label": "Score", "type": "double", "createable": false, "updateable": false, "calculated": true},
				{"name": "Address", "label": "Address", "type": "address", "createable": false, "updateable": false},
				{"name": "HasOptedOutOfEmail", "label": "Email Opt Out", "type": "boolean", "createable": true, "updateable": true, "nillable": false, "defaultedOnCreate": true},
			}}}
		}}, nil)
		fields := timed(t, "login and describe", func() []Property {
			fs, err := SalesforceFields(bg, sf.c, "leads")
			if err != nil {
				t.Fatal(err)
			}
			return fs
		})
		var names, required []string
		for _, f := range fields {
			names = append(names, f.Name)
			if *f.RequiredOnCreate {
				required = append(required, f.Name)
			}
		}
		equal(t, names, []string{"LastName", "Company", "Status", "Email", "HasOptedOutOfEmail"})
		equal(t, required, []string{"LastName", "Company"})
		equal(t, [3]any{*fields[0].MaxLength, *fields[0].Createable, *fields[0].Updateable}, [3]any{80, true, true})
		equal(t, sf.calls[0].path, "/services/oauth2/token")
		equal(t, sf.calls[0].form, url.Values{"grant_type": {"client_credentials"}, "client_id": {"3MVG9key"}, "client_secret": {"s3cret"}})
		equal(t, sf.calls[1].auth, "Bearer 00Dtok!1")
		equal(t, *sf.c.Session, SalesforceSession{Token: "00Dtok!1", InstanceURL: sfOrg})
	})
	t.Run("salesforceFields > explains a bad key, a flow that isn't turned on, and a session that won't stick", func(t *testing.T) {
		bad := newSF(nil, func(url.Values) answer {
			return answer{status: 400, body: obj{"error": "invalid_client", "error_description": "invalid client credentials"}}
		})
		if _, err := SalesforceFields(bg, bad.c, "leads"); err == nil || !strings.Contains(err.Error(), "rejected the consumer key or secret") {
			t.Fatal(err)
		}
		noFlow := newSF(nil, func(url.Values) answer {
			return answer{status: 400, body: obj{"error": "invalid_grant", "error_description": "no client credentials user enabled"}}
		})
		if _, err := SalesforceFields(bg, noFlow.c, "leads"); err == nil || !strings.Contains(err.Error(), "Run As user") {
			t.Fatal(err)
		}
		// A 401 logs in again once; a second 401 stops the push.
		n := 0
		flaky := newSF(map[string]sfHandler{"GET /sobjects/Contact/describe": func(any, *url.URL) answer {
			n++
			if n == 1 {
				return answer{status: 401, body: []obj{{"errorCode": "INVALID_SESSION_ID", "message": "Session expired"}}}
			}
			return answer{body: obj{"fields": []any{}}}
		}}, nil)
		fs, err := SalesforceFields(bg, flaky.c, "contacts")
		if err != nil {
			t.Fatal(err)
		}
		equal(t, fs, []Property{})
		equal(t, flaky.logins, 2)
		dead := newSF(map[string]sfHandler{"GET /sobjects/Contact/describe": func(any, *url.URL) answer {
			return answer{status: 401, body: []obj{{"errorCode": "INVALID_SESSION_ID"}}}
		}}, nil)
		_, err = SalesforceFields(bg, dead.c, "contacts")
		var ce *Error
		if !errors.As(err, &ce) || !ce.Fatal {
			t.Fatal(err)
		}
	})
	t.Run("salesforceFields > never sends the secret to a host that isn't Salesforce, even if the token reply says so", func(t *testing.T) {
		evil := newSF(nil, func(url.Values) answer {
			return answer{body: obj{"access_token": "x", "instance_url": "https://evil.example"}}
		})
		if _, err := SalesforceFields(bg, evil.c, "leads"); err == nil || !strings.Contains(err.Error(), "My Domain URL") {
			t.Fatal(err)
		}
		equal(t, len(evil.calls), 1)
	})

	t.Run("toSalesforceValue > sends typed values and leaves out what the field won't take", func(t *testing.T) {
		v := func(typ, raw string, max ...int) any {
			m := 0
			if len(max) > 0 {
				m = max[0]
			}
			return ToSalesforceValue(typ, m, raw)
		}
		_, took := testutil.Fastest(3, func() any { return v("double", "$1,250.50") })
		testutil.Within(t, "one value", took, time.Millisecond)
		equal(t, []any{v("int", "1,250"), v("double", "$1,250.50"), v("percent", "12.5%"), v("currency", "lots"), v("boolean", "Yes"), v("boolean", "maybe"),
			v("date", "2026-03-04T10:00:00Z"), v("datetime", "2026-03-04"), v("email", "Ada@Acme.Example"), v("email", "not-an-email"),
			v("reference", "001xx000003DGb2AAG"), v("reference", "Acme"), v("string", "abcdef", 3), v("string", "   ")},
			[]any{1250.0, 1250.5, 12.5, nil, true, nil, "2026-03-04", "2026-03-04T00:00:00.000Z", "ada@acme.example", nil, "001xx000003DGb2AAG", nil, "abc", nil})
	})

	pushSF := func(t *testing.T, sf *fakeSF, object string, records []Record, fields []Property, onProgress func(int)) []Outcome {
		t.Helper()
		out, err := SalesforcePush(bg, sf.c, object, records, fields, onProgress)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	t.Run("salesforcePush > updates Leads found by email, creates the rest, and says why rows were skipped", func(t *testing.T) {
		var query string
		sf := newSF(map[string]sfHandler{
			"GET /query": func(_ any, u *url.URL) answer {
				query = u.Query().Get("q")
				return answer{body: obj{"done": true, "records": []obj{{"Id": "00Q000000000001AAA", "Email": "Ada@acme.example"}}}}
			},
			"PATCH /composite/sobjects": okAll("00Q"),
			"POST /composite/sobjects": func(body any, _ *url.URL) answer {
				var res []obj
				for i, r := range sfRecords(body) {
					if r["Email"] == "dup@acme.example" {
						res = append(res, obj{"success": false, "errors": []obj{{"statusCode": "DUPLICATES_DETECTED", "message": "Use one of these records?", "fields": []any{}}}})
					} else {
						res = append(res, obj{"id": fmt.Sprintf("00Q00000000010%dAAA", i), "success": true, "errors": []any{}})
					}
				}
				return answer{body: res}
			},
		}, nil)
		var progress []int
		out := timed(t, "a lead push", func() []Outcome {
			return pushSF(t, sf, "leads", []Record{
				lead("r1", "", "Email", "ada@acme.example", "LastName", "Lovelace", "Company", "Acme", "LeadSource", "Web"),
				lead("r2", "", "Email", "o'brien@acme.example", "LastName", "O'Brien", "Company", "Acme"),
				lead("r3", "", "LastName", "NoEmail", "Company", "Acme"),
				lead("r4", "", "Email", "ADA@acme.example", "LastName", "Twin", "Company", "Acme"),
				lead("r5", "", "Email", "solo@acme.example", "LastName", "Solo"),
				lead("r6", "", "Email", "dup@acme.example", "LastName", "Dup", "Company", "Acme"),
			}, leadFields, func(d int) { progress = append(progress, d) })
		})
		if !strings.Contains(query, "FROM Lead WHERE IsConverted = false AND Email IN (") || !strings.Contains(query, `'o\'brien@acme.example'`) {
			t.Fatal(query)
		}
		equal(t, out, []Outcome{
			{Key: "r1", Status: "updated", ID: "00Q000000000001AAA"},
			{Key: "r2", Status: "created", ID: "00Q000000000100AAA"},
			{Key: "r3", Status: "skipped", Error: "no email"},
			{Key: "r4", Status: "skipped", Error: "same email as another row in this push"},
			{Key: "r5", Status: "skipped", Error: "no Company (needed to create a Lead)"},
			{Key: "r6", Status: "failed", Error: "Salesforce's duplicate rules blocked it: Use one of these records?"},
		})
		var patch any
		for _, c := range sf.calls {
			if c.method == "PATCH" {
				patch = c.body
			}
		}
		// LeadSource can't be updated, so it's left out of the update.
		equal(t, patch, any(obj{"allOrNone": false, "records": []any{obj{"attributes": obj{"type": "Lead"}, "Id": "00Q000000000001AAA",
			"Email": "ada@acme.example", "LastName": "Lovelace", "Company": "Acme"}}}))
		equal(t, progress[len(progress)-1], 6)
	})
	t.Run("salesforcePush > updates rows pushed before by record ID, and re-matches ones whose record was deleted", func(t *testing.T) {
		sf := newSF(map[string]sfHandler{
			"PATCH /composite/sobjects": func(body any, _ *url.URL) answer {
				var res []obj
				for _, r := range sfRecords(body) {
					if r["Id"] == "003000000000GONEAA" {
						res = append(res, obj{"success": false, "errors": []obj{{"statusCode": "ENTITY_IS_DELETED", "message": "entity is deleted"}}})
					} else {
						res = append(res, obj{"id": r["Id"], "success": true, "errors": []any{}})
					}
				}
				return answer{body: res}
			},
			"GET /query":               emptyQuery,
			"POST /composite/sobjects": okAll("003NEW"),
		}, nil)
		fields := append([]Property(nil), leadFields...)
		fields[3].RequiredOnCreate = pb(false)
		out := pushSF(t, sf, "contacts", []Record{
			lead("a", "003000000000KEEPAA", "Email", "a@acme.example", "LastName", "A"),
			lead("b", "003000000000GONEAA", "Email", "b@acme.example", "LastName", "B"),
		}, fields, nil)
		equal(t, out, []Outcome{{Key: "a", Status: "updated", ID: "003000000000KEEPAA"}, {Key: "b", Status: "created", ID: "003NEW000000000000"}})
		queried := false
		for _, c := range sf.calls {
			queried = queried || (c.method == "GET" && c.path == "/query")
		}
		if !queried {
			t.Fatal("no query")
		}
	})
	t.Run("salesforcePush > matches Accounts on the exact website domain, not just a look-alike", func(t *testing.T) {
		var query string
		sf := newSF(map[string]sfHandler{
			"GET /query": func(_ any, u *url.URL) answer {
				query = u.Query().Get("q")
				return answer{body: obj{"done": true, "records": []obj{
					{"Id": "001000000000LOOK", "Website": "https://notacme.example"},
					{"Id": "001000000000ACME", "Website": "www.acme.example/about"}}}}
			},
			"PATCH /composite/sobjects": okAll("001"),
			"POST /composite/sobjects":  okAll("001NEW"),
		}, nil)
		fields := []Property{
			{Name: "Name", Label: "Account Name", Type: "string", Createable: pb(true), Updateable: pb(true), RequiredOnCreate: pb(true)},
			{Name: "Website", Label: "Website", Type: "url", Createable: pb(true), Updateable: pb(true)},
		}
		out := pushSF(t, sf, "accounts", []Record{lead("x", "", "Name", "Acme", "Website", "https://acme.example"),
			lead("y", "", "Name", "Hooli", "Website", "hooli.example"), lead("z", "", "Name", "No site")}, fields, nil)
		if !strings.Contains(query, "Website LIKE '%acme.example%'") {
			t.Fatal(query)
		}
		equal(t, out, []Outcome{{Key: "x", Status: "updated", ID: "001000000000ACME"}, {Key: "y", Status: "created", ID: "001NEW000000000000"},
			{Key: "z", Status: "skipped", Error: "no website"}})
	})
	t.Run("salesforcePush > follows query pages and sends creates in batches of 200", func(t *testing.T) {
		pages := 0
		sf := newSF(map[string]sfHandler{
			"GET /query": func(any, *url.URL) answer {
				pages++
				if pages == 1 {
					return answer{body: obj{"done": false, "nextRecordsUrl": sfData + "/query/01g-2000", "records": []any{}}}
				}
				return answer{body: obj{"done": true, "records": []any{}}}
			},
			"GET /query/01g-2000": func(any, *url.URL) answer {
				return answer{body: obj{"done": true, "records": []obj{{"Id": "00Q00000000000PG", "Email": "p0@acme.example"}}}}
			},
			"PATCH /composite/sobjects": okAll("00Q"),
			"POST /composite/sobjects":  okAll("00QNEW"),
		}, nil)
		var records []Record
		for i := 0; i < 450; i++ {
			records = append(records, lead(fmt.Sprintf("p%d", i), "", "Email", fmt.Sprintf("p%d@acme.example", i), "LastName", "P", "Company", "Acme"))
		}
		out := pushSF(t, sf, "leads", records, leadFields, nil)
		equal(t, [2]string{out[0].Status, out[0].ID}, [2]string{"updated", "00Q00000000000PG"})
		created, queries := 0, 0
		for _, o := range out {
			if o.Status == "created" {
				created++
			}
		}
		equal(t, created, 449)
		var sizes []int
		for _, c := range sf.calls {
			if c.method == "POST" && c.path == "/composite/sobjects" {
				sizes = append(sizes, len(sfRecords(c.body)))
			}
			if strings.HasPrefix(c.path, "/query") {
				queries++
			}
		}
		equal(t, sizes, []int{SalesforceBatch, SalesforceBatch, 49})
		equal(t, queries, 6) // 5 chunks of 100 emails, one with a second page
	})
	t.Run("salesforcePush > stops the push when the org is out of API requests", func(t *testing.T) {
		sf := newSF(map[string]sfHandler{"GET /query": func(any, *url.URL) answer {
			return answer{status: 403, body: []obj{{"errorCode": "REQUEST_LIMIT_EXCEEDED", "message": "TotalRequests Limit exceeded."}}}
		}}, nil)
		_, err := SalesforcePush(bg, sf.c, "leads", []Record{lead("a", "", "Email", "a@acme.example")}, leadFields, nil)
		if err == nil || !strings.Contains(err.Error(), "API requests for the day") {
			t.Fatal(err)
		}
	})
	t.Run("salesforcePush > pushes 1,000 Leads in under 200 ms of our own time", func(t *testing.T) {
		var records []Record
		for i := 0; i < 1000; i++ {
			records = append(records, lead(fmt.Sprintf("r%d", i), "", "Email", fmt.Sprintf("r%d@acme.example", i), "LastName", "R", "Company", "Acme"))
		}
		out, d := testutil.Fastest(3, func() []Outcome {
			sf := newSF(map[string]sfHandler{"GET /query": emptyQuery, "POST /composite/sobjects": okAll("00Q")}, nil)
			return pushSF(t, sf, "leads", records, leadFields, nil)
		})
		for _, o := range out {
			if o.Status != "created" {
				t.Fatal(o)
			}
		}
		testutil.Within(t, "1,000 leads", d, 200*time.Millisecond)
	})
}
