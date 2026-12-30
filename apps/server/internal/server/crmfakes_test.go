package server

// Small in-memory HubSpot and Salesforce for the CRM push tests: ports of test/fakeHubspot.ts
// and test/fakeSalesforce.ts. Both are http.Handlers; fakeFetch routes requests to them.

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// fakeFetch sends each request to the handler for its URL prefix, or answers 404.
func fakeFetch(routes map[string]http.Handler) func(*http.Request) (*http.Response, error) {
	return func(req *http.Request) (*http.Response, error) {
		for prefix, h := range routes {
			if strings.HasPrefix(req.URL.String(), prefix) {
				rec := httptest.NewRecorder()
				if req.Body == nil {
					req.Body = http.NoBody
				}
				h.ServeHTTP(rec, req)
				return rec.Result(), nil
			}
		}
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader("nope")), Header: http.Header{}}, nil
	}
}

func writeFake(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

type hsRecord struct {
	ID         string
	Properties map[string]string
	// CreatedAt is when the record was made, as HubSpot lists it ("" leaves it out).
	CreatedAt string
}

type hsPropDef struct {
	name, label, typ string
	readOnly         bool
}

var fakeHubspotProps = map[string][]hsPropDef{
	"contacts":  {{"email", "Email", "string", false}, {"firstname", "First Name", "string", false}, {"lastname", "Last Name", "string", false}, {"jobtitle", "Job Title", "string", false}, {"company", "Company Name", "string", false}, {"website", "Website URL", "string", false}, {"phone", "Phone Number", "string", false}, {"hs_object_id", "Record ID", "number", true}},
	"companies": {{"name", "Company name", "string", false}, {"domain", "Company Domain Name", "string", false}, {"description", "Description", "string", false}, {"industry", "Industry", "string", false}, {"numberofemployees", "Number of Employees", "number", false}, {"annualrevenue", "Annual Revenue", "number", false}, {"city", "City", "string", false}, {"hs_object_id", "Record ID", "number", true}},
}

type hsRequest struct{ method, path string }

type fakeHubspot struct {
	mu        sync.Mutex
	token     string
	contacts  map[string]*hsRecord
	keys      []string // contact emails, in the order added
	companies map[string]*hsRecord
	requests  []hsRequest
	delay     time.Duration
	next      int
}

func newFakeHubspot(token string) *fakeHubspot {
	return &fakeHubspot{token: token, contacts: map[string]*hsRecord{}, companies: map[string]*hsRecord{}, next: 1000}
}

type hsInput struct {
	ID         string            `json:"id"`
	Properties map[string]string `json:"properties"`
	TraceID    string            `json:"objectWriteTraceId"`
}

func (f *fakeHubspot) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Inputs       []hsInput `json:"inputs"`
		FilterGroups []struct {
			Filters []struct {
				Values []string `json:"values"`
			} `json:"filters"`
		} `json:"filterGroups"`
	}
	if r.Method == "POST" {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, hsRequest{r.Method, r.URL.Path})
	delay, token := f.delay, f.token
	f.mu.Unlock()
	time.Sleep(delay)
	if r.Header.Get("Authorization") != "Bearer "+token {
		writeFake(w, 401, map[string]any{"status": "error", "message": "Authentication credentials not found.", "category": "INVALID_AUTHENTICATION"})
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	invalid := func(object string, props map[string]string) []string {
		var bad []string
		for k := range props {
			ok := false
			for _, d := range fakeHubspotProps[object] {
				if d.name == k && !d.readOnly {
					ok = true
				}
			}
			if !ok {
				bad = append(bad, k)
			}
		}
		return bad
	}
	validate := func(object string) bool {
		var bad []string
		for _, i := range body.Inputs {
			bad = append(bad, invalid(object, i.Properties)...)
		}
		if len(bad) > 0 {
			writeFake(w, 400, map[string]any{"status": "error", "category": "VALIDATION_ERROR", "message": "Property values were not valid: " + strings.Join(bad, ", ")})
			return false
		}
		return true
	}
	newID := func() string { f.next++; return fmt.Sprint(f.next - 1) }
	p := r.URL.Path
	if m := regexp.MustCompile(`^/crm/properties/2026-09/(contacts|companies)$`).FindStringSubmatch(p); m != nil && r.Method == "GET" {
		var out []map[string]any
		for _, d := range fakeHubspotProps[m[1]] {
			ft := "text"
			if d.typ == "number" {
				ft = "number"
			}
			out = append(out, map[string]any{"name": d.name, "label": d.label, "type": d.typ, "fieldType": ft, "modificationMetadata": map[string]bool{"readOnlyValue": d.readOnly}})
		}
		writeFake(w, 200, map[string]any{"results": out})
		return
	}
	if f.serveList(w, r) {
		return
	}
	switch p {
	case "/crm/objects/2026-09/contacts/batch/upsert":
		if !validate("contacts") {
			return
		}
		var results []map[string]any
		for _, i := range body.Inputs {
			email := strings.ToLower(i.ID)
			rec, existing := f.contacts[email]
			if !existing {
				rec = &hsRecord{ID: newID(), Properties: map[string]string{}}
				f.contacts[email] = rec
				f.keys = append(f.keys, email)
			}
			for k, v := range i.Properties {
				rec.Properties[k] = v
			}
			results = append(results, map[string]any{"id": rec.ID, "new": !existing, "properties": rec.Properties, "objectWriteTraceId": i.TraceID, "archived": false})
		}
		writeFake(w, 200, map[string]any{"status": "COMPLETE", "results": results, "startedAt": "", "completedAt": ""})
	case "/crm/objects/2026-09/companies/search":
		results := []map[string]any{}
		for _, d := range body.FilterGroups[0].Filters[0].Values {
			d = strings.ToLower(d)
			if c, ok := f.companies[d]; ok {
				results = append(results, map[string]any{"id": c.ID, "properties": map[string]string{"domain": d}})
			}
		}
		writeFake(w, 200, map[string]any{"total": len(results), "results": results})
	case "/crm/objects/2026-09/companies/batch/create":
		if !validate("companies") {
			return
		}
		var results []map[string]any
		for _, i := range body.Inputs {
			rec := &hsRecord{ID: newID(), Properties: map[string]string{}}
			for k, v := range i.Properties {
				rec.Properties[k] = v
			}
			f.companies[strings.ToLower(i.Properties["domain"])] = rec
			results = append(results, map[string]any{"id": rec.ID, "properties": rec.Properties, "objectWriteTraceId": i.TraceID})
		}
		writeFake(w, 201, map[string]any{"status": "COMPLETE", "results": results})
	case "/crm/objects/2026-09/companies/batch/update":
		results, errs := []any{}, []any{}
		for _, i := range body.Inputs {
			var rec *hsRecord
			for _, c := range f.companies {
				if c.ID == i.ID {
					rec = c
				}
			}
			if rec == nil {
				errs = append(errs, map[string]any{"status": "error", "category": "OBJECT_NOT_FOUND", "message": "Company " + i.ID + " not found", "context": map[string]any{"objectWriteTraceId": []string{i.TraceID}}})
				continue
			}
			for k, v := range i.Properties {
				rec.Properties[k] = v
			}
			results = append(results, map[string]any{"id": rec.ID, "properties": rec.Properties, "objectWriteTraceId": i.TraceID})
		}
		status := 200
		if len(errs) > 0 {
			status = 207
		}
		writeFake(w, status, map[string]any{"status": "COMPLETE", "results": results, "errors": errs, "numErrors": len(errs)})
	default:
		writeFake(w, 404, map[string]any{"status": "error", "message": "no route " + r.Method + " " + p})
	}
}

func (f *fakeHubspot) contact(email string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if c := f.contacts[email]; c != nil {
		return c.Properties
	}
	return nil
}

// ------------------------------------------------------------ Salesforce

type sfFieldDef struct {
	name, label, typ                                    string
	length                                              int
	createable, updateable, nillable, defaultedOnCreate bool
}

func sff(name, label, typ string, mods ...func(*sfFieldDef)) sfFieldDef {
	d := sfFieldDef{name: name, label: label, typ: typ, createable: true, updateable: true, nillable: true}
	if typ == "string" {
		d.length = 255
	}
	for _, m := range mods {
		m(&d)
	}
	return d
}

func length(n int) func(*sfFieldDef) { return func(d *sfFieldDef) { d.length = n } }
func required(d *sfFieldDef)         { d.nillable = false }

var sfID = sff("Id", "Record ID", "id", func(d *sfFieldDef) { d.createable, d.updateable, d.nillable = false, false, false })

var fakeSalesforceFields = map[string][]sfFieldDef{
	"Lead": {sfID, sff("FirstName", "First Name", "string", length(40)), sff("LastName", "Last Name", "string", length(80), required), sff("Company", "Company", "string", required),
		sff("Email", "Email", "email"), sff("Title", "Title", "string"), sff("Phone", "Phone", "phone"), sff("Website", "Website", "url"), sff("NumberOfEmployees", "Employees", "int"),
		sff("Status", "Lead Status", "picklist", func(d *sfFieldDef) { d.nillable, d.defaultedOnCreate = false, true }),
		sff("IsConverted", "Converted", "boolean", func(d *sfFieldDef) {
			d.createable, d.updateable, d.nillable, d.defaultedOnCreate = false, false, false, true
		})},
	"Contact": {sfID, sff("FirstName", "First Name", "string", length(40)), sff("LastName", "Last Name", "string", length(80), required), sff("Email", "Email", "email"), sff("Title", "Title", "string"), sff("Phone", "Business Phone", "phone")},
	"Account": {sfID, sff("Name", "Account Name", "string", required), sff("Website", "Website", "url"), sff("Industry", "Industry", "picklist"), sff("NumberOfEmployees", "Employees", "int")},
}

type sfRecords struct {
	ids  []string
	byID map[string]map[string]any
}

func (s *sfRecords) set(id string, r map[string]any) {
	if _, ok := s.byID[id]; !ok {
		s.ids = append(s.ids, id)
	}
	s.byID[id] = r
}

type fakeSalesforce struct {
	mu                     sync.Mutex
	clientID, clientSecret string
	records                map[string]*sfRecords
	logins, seq            int
	token                  string
	// pending holds the rows of the last plain SELECT, for its next pages.
	pending []map[string]any
}

func newFakeSalesforce() *fakeSalesforce {
	f := &fakeSalesforce{clientID: "3MVG9test", clientSecret: "test-secret", records: map[string]*sfRecords{}}
	for _, t := range []string{"Lead", "Contact", "Account"} {
		f.records[t] = &sfRecords{byID: map[string]map[string]any{}}
	}
	return f
}

var (
	sfPrefix  = map[string]string{"Lead": "00Q", "Contact": "003", "Account": "001"}
	sfVersion = regexp.MustCompile(`^/services/data/v\d+\.\d+`)
	sfQuoted  = regexp.MustCompile(`'(?:\\.|[^'\\])*'`)
	sfLike    = regexp.MustCompile(`Website LIKE '%((?:\\.|[^'\\])*)%'`)
	sfEscaped = regexp.MustCompile(`\\(.)`)
)

func sfUnquote(s string) string {
	s = s[1 : len(s)-1]
	return strings.ReplaceAll(strings.ReplaceAll(s, `\'`, "'"), `\\`, `\`)
}

func (f *fakeSalesforce) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/services/oauth2/token" {
		form, _ := url.ParseQuery(string(raw))
		if form.Get("grant_type") != "client_credentials" || form.Get("client_id") != f.clientID || form.Get("client_secret") != f.clientSecret {
			writeFake(w, 400, map[string]string{"error": "invalid_client", "error_description": "invalid client credentials"})
			return
		}
		f.logins++
		f.token = fmt.Sprintf("00Dfake!%d", f.logins)
		origin := "https://" + r.URL.Host
		writeFake(w, 200, map[string]string{"access_token": f.token, "instance_url": origin, "token_type": "Bearer", "issued_at": fmt.Sprint(time.Now().UnixMilli())})
		return
	}
	p := sfVersion.ReplaceAllString(r.URL.Path, "")
	if r.Header.Get("Authorization") != "Bearer "+f.token {
		writeFake(w, 401, []any{map[string]string{"errorCode": "INVALID_SESSION_ID", "message": "Session expired or invalid"}})
		return
	}
	if m := regexp.MustCompile(`^/sobjects/(\w+)/describe$`).FindStringSubmatch(p); m != nil && r.Method == "GET" {
		defs, ok := fakeSalesforceFields[m[1]]
		if !ok {
			writeFake(w, 404, []any{map[string]string{"errorCode": "NOT_FOUND", "message": "The requested resource does not exist"}})
			return
		}
		var fields []map[string]any
		for _, d := range defs {
			fd := map[string]any{"name": d.name, "label": d.label, "type": d.typ, "createable": d.createable, "updateable": d.updateable, "nillable": d.nillable, "defaultedOnCreate": d.defaultedOnCreate}
			if d.length > 0 {
				fd["length"] = d.length
			}
			fields = append(fields, fd)
		}
		writeFake(w, 200, map[string]any{"name": m[1], "fields": fields})
		return
	}
	if f.serveSelect(w, r, p) {
		return
	}
	if p == "/query" && r.Method == "GET" {
		q := r.URL.Query().Get("q")
		typ := ""
		if m := regexp.MustCompile(`FROM (\w+)`).FindStringSubmatch(q); m != nil {
			typ = m[1]
		}
		var all []map[string]any
		if recs := f.records[typ]; recs != nil {
			for _, id := range recs.ids {
				rec := recs.byID[id]
				if typ == "Lead" && strings.Contains(q, "IsConverted = false") && rec["IsConverted"] == true {
					continue
				}
				all = append(all, rec)
			}
		}
		str := func(v any) string {
			if v == nil {
				return ""
			}
			return strings.ToLower(fmt.Sprint(v))
		}
		var hits []map[string]any
		if m := regexp.MustCompile(`Email IN \((.*)\)`).FindStringSubmatch(q); m != nil {
			wanted := map[string]bool{}
			for _, s := range sfQuoted.FindAllString(m[1], -1) {
				wanted[strings.ToLower(sfUnquote(s))] = true
			}
			for _, rec := range all {
				if wanted[str(rec["Email"])] {
					hits = append(hits, rec)
				}
			}
		} else {
			var likes []string
			for _, m := range sfLike.FindAllStringSubmatch(q, -1) {
				likes = append(likes, strings.ToLower(sfEscaped.ReplaceAllString(m[1], "$1")))
			}
			for _, rec := range all {
				for _, d := range likes {
					if strings.Contains(str(rec["Website"]), d) {
						hits = append(hits, rec)
						break
					}
				}
			}
		}
		out := []map[string]any{}
		for _, h := range hits {
			out = append(out, map[string]any{"attributes": map[string]string{"type": typ}, "Id": h["Id"], "Email": h["Email"], "Website": h["Website"]})
		}
		writeFake(w, 200, map[string]any{"totalSize": len(out), "done": true, "records": out})
		return
	}
	if p == "/composite/sobjects" && (r.Method == "POST" || r.Method == "PATCH") {
		var body struct {
			Records []map[string]any `json:"records"`
		}
		_ = json.Unmarshal(raw, &body)
		if len(body.Records) > 200 {
			writeFake(w, 400, []any{map[string]string{"errorCode": "EXCEEDED_ID_LIMIT", "message": "record limit reached. cannot submit more than 200 records into this call"}})
			return
		}
		out := []any{}
		for _, rec := range body.Records {
			typ := rec["attributes"].(map[string]any)["type"].(string)
			delete(rec, "attributes")
			defs := fakeSalesforceFields[typ]
			var unknown []string
			for k := range rec {
				known := k == "Id"
				for _, d := range defs {
					known = known || d.name == k
				}
				if !known {
					unknown = append(unknown, k)
				}
			}
			if len(unknown) > 0 {
				out = append(out, map[string]any{"success": false, "errors": []any{map[string]any{"statusCode": "INVALID_FIELD", "message": fmt.Sprintf("No such column '%s' on sobject of type %s", unknown[0], typ), "fields": unknown}}})
				continue
			}
			recs := f.records[typ]
			if r.Method == "PATCH" {
				existing := recs.byID[fmt.Sprint(rec["Id"])]
				if existing == nil {
					out = append(out, map[string]any{"success": false, "errors": []any{map[string]any{"statusCode": "ENTITY_IS_DELETED", "message": "entity is deleted", "fields": []string{}}}})
					continue
				}
				for k, v := range rec {
					existing[k] = v
				}
				out = append(out, map[string]any{"id": existing["Id"], "success": true, "errors": []any{}})
				continue
			}
			var missing []string
			for _, d := range defs {
				if _, set := rec[d.name]; d.createable && !d.nillable && !d.defaultedOnCreate && d.typ != "boolean" && !set {
					missing = append(missing, d.name)
				}
			}
			if len(missing) > 0 {
				out = append(out, map[string]any{"success": false, "errors": []any{map[string]any{"statusCode": "REQUIRED_FIELD_MISSING", "message": "Required fields are missing: [" + strings.Join(missing, ", ") + "]", "fields": missing}}})
				continue
			}
			f.seq++
			id := fmt.Sprintf("%s%012dAAA", sfPrefix[typ], f.seq)
			stored := map[string]any{"Id": id}
			if typ == "Lead" {
				stored["IsConverted"] = false
			}
			for k, v := range rec {
				stored[k] = v
			}
			recs.set(id, stored)
			out = append(out, map[string]any{"id": id, "success": true, "errors": []any{}})
		}
		writeFake(w, 200, out)
		return
	}
	writeFake(w, 404, []any{map[string]string{"errorCode": "NOT_FOUND", "message": "no route " + r.Method + " " + p}})
}

// all returns the records of a type, in the order made (copies, safe to read).
func (f *fakeSalesforce) all(typ string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, id := range f.records[typ].ids {
		c := map[string]any{}
		for k, v := range f.records[typ].byID[id] {
			c[k] = v
		}
		out = append(out, c)
	}
	return out
}
