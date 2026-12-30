package server

import (
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// ---------------------------------------------------------------- fakes: reading records

// seedContacts adds n HubSpot contacts: person 0 … n-1 at acme.example.
func (f *fakeHubspot) seedContacts(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range n {
		email := fmt.Sprintf("person%d@acme.example", i)
		f.contacts[email] = &hsRecord{ID: fmt.Sprint(f.next), Properties: map[string]string{
			"email": email, "firstname": fmt.Sprintf("Person%d", i), "lastname": "Example", "jobtitle": "Engineer", "company": "Acme",
		}, CreatedAt: "2026-01-01T00:00:00Z"}
		f.next++
		f.keys = append(f.keys, email)
	}
}

func (f *fakeHubspot) seedCompany(domain, name string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := fmt.Sprint(f.next)
	f.next++
	f.companies[domain] = &hsRecord{ID: id, Properties: map[string]string{"domain": domain, "name": name, "industry": "Aerospace"}}
	return id
}

var hsList = regexp.MustCompile(`^/crm/objects/2026-09/(contacts|companies)$`)

// serveList is HubSpot's list endpoint: pages of up to 100, the properties asked for, a cursor.
// The caller holds f.mu.
func (f *fakeHubspot) serveList(w http.ResponseWriter, r *http.Request) bool {
	m := hsList.FindStringSubmatch(r.URL.Path)
	if m == nil || r.Method != "GET" {
		return false
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit < 1 || limit > 100 {
		writeFake(w, 400, map[string]any{"status": "error", "message": "limit must be 1 to 100"})
		return true
	}
	var all []*hsRecord
	if m[1] == "contacts" {
		for _, k := range f.keys {
			all = append(all, f.contacts[k])
		}
	} else {
		for _, c := range f.companies {
			all = append(all, c)
		}
		slices.SortFunc(all, func(a, b *hsRecord) int { return strings.Compare(a.ID, b.ID) })
	}
	after, _ := strconv.Atoi(q.Get("after"))
	end := min(after+limit, len(all))
	wanted := strings.Split(q.Get("properties"), ",")
	results := []map[string]any{}
	for _, rec := range all[min(after, len(all)):end] {
		props := map[string]any{"hs_object_id": rec.ID}
		for _, p := range wanted {
			if v, ok := rec.Properties[p]; ok {
				props[p] = v
			} else if p != "" {
				props[p] = nil
			}
		}
		item := map[string]any{"id": rec.ID, "properties": props, "archived": false}
		if rec.CreatedAt != "" {
			item["createdAt"] = rec.CreatedAt
		}
		results = append(results, item)
	}
	out := map[string]any{"results": results}
	if end < len(all) {
		out["paging"] = map[string]any{"next": map[string]any{"after": fmt.Sprint(end), "link": "https://api.hubapi.com/next"}}
	}
	writeFake(w, 200, out)
	return true
}

var (
	sfSelect = regexp.MustCompile(`^SELECT (.+?) FROM (\w+)(?: WHERE (.+?))?(?: ORDER BY \w+ (?:ASC|DESC))?(?: LIMIT (\d+))?$`)
	sfCursor = regexp.MustCompile(`^/query/next-(\d+)$`)
)

// sfPage is how many records one fake query page holds (Salesforce's is 2,000; smaller here to page).
const sfPage = 200

// serveSelect answers plain SELECT … FROM … [WHERE IsConverted = false] [ORDER BY …] [LIMIT n]
// queries, in pages. The caller holds f.mu.
func (f *fakeSalesforce) serveSelect(w http.ResponseWriter, r *http.Request, p string) bool {
	if r.Method != "GET" {
		return false
	}
	var rows []map[string]any
	if m := sfCursor.FindStringSubmatch(p); m != nil {
		at, _ := strconv.Atoi(m[1])
		rows = f.pending[at:]
	} else if p == "/query" {
		m := sfSelect.FindStringSubmatch(r.URL.Query().Get("q"))
		if m == nil || strings.Contains(m[3], "Email IN") || strings.Contains(m[3], "LIKE") {
			return false
		}
		fields := strings.Split(m[1], ", ")
		recs := f.records[m[2]]
		if recs == nil {
			writeFake(w, 400, []any{map[string]string{"errorCode": "INVALID_TYPE", "message": "sObject type '" + m[2] + "' is not supported."}})
			return true
		}
		// Every object has CreatedDate (a system field, so not one an import offers).
		known := map[string]bool{"CreatedDate": true}
		for _, d := range fakeSalesforceFields[m[2]] {
			known[d.name] = true
		}
		for _, fl := range fields {
			if !known[fl] {
				writeFake(w, 400, []any{map[string]string{"errorCode": "INVALID_FIELD", "message": "No such column '" + fl + "' on entity '" + m[2] + "'."}})
				return true
			}
		}
		limit := len(recs.ids)
		if m[4] != "" {
			limit, _ = strconv.Atoi(m[4])
		}
		f.pending = nil
		for _, id := range recs.ids {
			rec := recs.byID[id]
			if m[3] == "IsConverted = false" && rec["IsConverted"] == true {
				continue
			}
			if len(f.pending) == limit {
				break
			}
			row := map[string]any{"attributes": map[string]string{"type": m[2]}}
			for _, fl := range fields {
				row[fl] = rec[fl]
			}
			f.pending = append(f.pending, row)
		}
		rows = f.pending
	} else {
		return false
	}
	page := rows[:min(sfPage, len(rows))]
	out := map[string]any{"totalSize": len(f.pending), "done": len(page) == len(rows), "records": page}
	if len(page) < len(rows) {
		out["nextRecordsUrl"] = fmt.Sprintf("/services/data/v62.0/query/next-%d", len(f.pending)-len(rows)+len(page))
	}
	writeFake(w, 200, out)
	return true
}

func (f *fakeSalesforce) seed(typ string, n int, rec func(i int) map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := range n {
		r := rec(i)
		f.seq++
		id := fmt.Sprintf("%s%012dAAA", sfPrefix[typ], f.seq)
		r["Id"] = id
		f.records[typ].set(id, r)
	}
}

// ---------------------------------------------------------------- tests

// importCRM imports a CRM object into a new table and returns the response.
func (e *crmEnv) importCRM(target string, body any) response {
	return e.call("POST", "/crm/"+target+"/import", body)
}

func TestCrmImport(t *testing.T) {
	t.Run("HubSpot contacts become a new table, page by page, with each contact's record ID", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		e.hubspot.seedContacts(250)
		start := time.Now()
		res := e.importCRM("hubspot/contacts", map[string]any{})
		testutil.Within(t, "importing 250 HubSpot contacts (3 pages)", time.Since(start), time.Second)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "import", res.obj(), map[string]any{"rows": 250, "table": map[string]any{"name": "HubSpot contacts"}})
		id := path(res.json, "table", "id").(string)
		expectMatch(t, "columns", e.columnNames(id), []any{"Email", "First Name", "Last Name", "Job Title", "Company Name", "Website URL", "Phone Number", "HubSpot contact ID"})

		rows := e.call("GET", "/tables/"+id, nil).obj()["rows"].([]any)
		if len(rows) != 250 {
			t.Fatal(len(rows))
		}
		cols := e.call("GET", "/tables/"+id, nil).obj()["columns"].([]any)
		cell := func(row int, col int) any { return path(rows[row], "cells", path(cols[col], "id").(string), "value") }
		if cell(0, 0) != "person0@acme.example" || cell(0, 1) != "Person0" || cell(249, 0) != "person249@acme.example" || cell(0, 7) != "1000" {
			t.Fatal(cell(0, 0), cell(0, 1), cell(249, 0), cell(0, 7))
		}
		// An empty property is an empty cell, not "null".
		if v := cell(0, 5); v != nil {
			t.Fatalf("website: %v", v)
		}
		lists := 0
		for _, r := range e.hubspot.requests {
			if r.method == "GET" && r.path == "/crm/objects/2026-09/contacts" {
				lists++
			}
		}
		if lists != 3 {
			t.Fatalf("%d list requests", lists)
		}
	})

	t.Run("pushing an imported HubSpot company updates that company instead of making a new one", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		acme := e.hubspot.seedCompany("acme.example", "Acme Rockets")
		e.hubspot.seedCompany("globex.example", "Globex")
		res := e.importCRM("hubspot/companies", map[string]any{"fields": []any{"name", "domain", "description"}, "name": "Accounts to enrich"})
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		id := path(res.json, "table", "id").(string)
		expectMatch(t, "columns", e.columnNames(id), []any{"Company name", "Company Domain Name", "Description", "HubSpot company ID"})
		snap := e.call("GET", "/tables/"+id, nil).obj()
		cols := snap["columns"].([]any)
		colID := func(i int) string { return path(cols[i], "id").(string) }
		row := path(snap["rows"], 0, "id").(string)
		e.call("PATCH", "/tables/"+id+"/rows/"+row, map[string]any{"columnId": colID(2), "value": "Makes rockets"})

		// The domain moved; only the saved record ID can still find the company.
		e.call("PATCH", "/tables/"+id+"/rows/"+row, map[string]any{"columnId": colID(1), "value": "acme-rockets.example"})
		push := e.push(id, "hubspot/companies", map[string]any{"mapping": map[string]any{colID(0): "name", colID(1): "domain", colID(2): "description"}})
		if push.status != 202 {
			t.Fatal(push.status, push.text)
		}
		done := e.waitForPush(push.obj()["id"].(string))
		expectMatch(t, "push", done, map[string]any{"status": "done", "updated": 2, "created": 0})
		e.hubspot.mu.Lock()
		defer e.hubspot.mu.Unlock()
		if len(e.hubspot.companies) != 2 {
			t.Fatalf("%d companies", len(e.hubspot.companies))
		}
		for _, c := range e.hubspot.companies {
			if c.ID == acme && c.Properties["description"] != "Makes rockets" {
				t.Fatal(c.Properties)
			}
		}
	})

	t.Run("Salesforce contacts and open leads import with their record IDs, across pages", func(t *testing.T) {
		e := newCrmEnv(t, sfEnv())
		e.sf.seed("Contact", 450, func(i int) map[string]any {
			return map[string]any{"FirstName": fmt.Sprint("Person", i), "LastName": "Example", "Email": fmt.Sprintf("person%d@acme.example", i), "Title": "Engineer"}
		})
		start := time.Now()
		res := e.importCRM("salesforce/contacts", map[string]any{})
		testutil.Within(t, "importing 450 Salesforce contacts (3 pages)", time.Since(start), time.Second)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "import", res.obj(), map[string]any{"rows": 450, "table": map[string]any{"name": "Salesforce contacts"}})
		id := path(res.json, "table", "id").(string)
		expectMatch(t, "columns", e.columnNames(id), []any{"First Name", "Last Name", "Email", "Title", "Business Phone", "Salesforce contact ID"})

		e.sf.seed("Lead", 3, func(i int) map[string]any {
			return map[string]any{"FirstName": "Lead", "LastName": fmt.Sprint(i), "Company": "Initech", "Email": fmt.Sprintf("lead%d@initech.example", i), "IsConverted": i == 1}
		})
		leads := e.importCRM("salesforce/leads", map[string]any{"limit": 10})
		if leads.status != 201 || leads.obj()["rows"] != 2.0 {
			t.Fatal("converted leads are left out:", leads.status, leads.text)
		}
	})

	t.Run("a limit caps the rows, and bad requests say what is wrong", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		e.hubspot.seedContacts(150)
		res := e.importCRM("hubspot/contacts", map[string]any{"limit": 120, "fields": []any{"email"}})
		if res.status != 201 || res.obj()["rows"] != 120.0 {
			t.Fatal(res.status, res.text)
		}
		for body, want := range map[string]map[string]any{
			"limit too high": {"limit": 10001},
			"limit zero":     {"limit": 0},
			"unknown field":  {"fields": []any{"email", "favourite_colour"}},
			"no fields":      {"fields": []any{}},
		} {
			start := time.Now()
			bad := e.importCRM("hubspot/contacts", want)
			testutil.Within(t, "refusing "+body, time.Since(start), 100*time.Millisecond)
			if bad.status != 400 {
				t.Fatal(body, bad.status, bad.text)
			}
		}
		mustMatch(t, "unknown field", e.importCRM("hubspot/contacts", map[string]any{"fields": []any{"favourite_colour"}}).text, `favourite_colour`)
		if res := e.importCRM("hubspot/deals", map[string]any{}); res.status != 400 {
			t.Fatal(res.status)
		}
		if res := newCrmEnv(t, map[string]string{}).importCRM("hubspot/contacts", map[string]any{}); res.status != 400 || !strings.Contains(res.text, "HubSpot key") {
			t.Fatal(res.status, res.text)
		}
	})
}
