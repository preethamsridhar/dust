package server

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const hubspotToken = "pat-na1-test"

type crmEnv struct {
	caller
	t       *testing.T
	store   *store.Store
	hubspot *fakeHubspot
	sf      *fakeSalesforce
	pd      *fakePipedrive
	at      *fakeAttio
	crm     *CrmPusher
	bus     *EventBus
	evMu    sync.Mutex
	events  []Event
	// sync keeps tables and CRMs in step; its clock is now.
	sync  *CrmSyncer
	nowMu sync.Mutex
	now   time.Time
}

func (e *crmEnv) clock() time.Time {
	e.nowMu.Lock()
	defer e.nowMu.Unlock()
	return e.now
}

func (e *crmEnv) advance(d time.Duration) {
	e.nowMu.Lock()
	e.now = e.now.Add(d)
	e.nowMu.Unlock()
}

func newCrmEnv(t *testing.T, env map[string]string) *crmEnv {
	s := memStore(t)
	settings := NewSettings(s, env)
	bus := NewEventBus()
	e := &crmEnv{t: t, store: s, hubspot: newFakeHubspot(hubspotToken), sf: newFakeSalesforce(), pd: &fakePipedrive{}, at: &fakeAttio{}, bus: bus, now: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}
	fetch := fakeFetch(map[string]http.Handler{"https://api.hubapi.com/": e.hubspot, "https://acme.my.salesforce.com/": e.sf, "https://api.pipedrive.com/": e.pd, "https://api.attio.com/": e.at})
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: fetch})
	e.crm = &CrmPusher{Store: s, Settings: settings, Bus: bus, Fetch: fetch, Sleep: func(context.Context, time.Duration) error { return nil }}
	t.Cleanup(e.crm.Wait)
	e.sync = &CrmSyncer{Store: s, CRM: e.crm, Runner: runner, Bus: bus, Now: e.clock}
	t.Cleanup(e.sync.Stop)
	e.caller = caller{t, NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus, CRM: e.crm, CrmSync: e.sync})}
	return e
}

// leads imports a table and returns its id, a column lookup by name, and its row ids.
func (e *crmEnv) leads(csv string) (string, func(string) string, []string) {
	e.t.Helper()
	id := e.call("POST", "/tables/import?name=Leads", csv).obj()["id"].(string)
	snap := e.call("GET", "/tables/"+id, nil).obj()
	e.bus.Subscribe(id, func(ev Event) { e.evMu.Lock(); e.events = append(e.events, ev); e.evMu.Unlock() })
	col := func(name string) string {
		for _, c := range snap["columns"].([]any) {
			if path(c, "name") == name {
				return path(c, "id").(string)
			}
		}
		e.t.Fatalf("no column %q", name)
		return ""
	}
	var rows []string
	for _, r := range snap["rows"].([]any) {
		rows = append(rows, path(r, "id").(string))
	}
	return id, col, rows
}

func (e *crmEnv) waitForPush(id string) map[string]any {
	e.t.Helper()
	for range 400 {
		p := e.call("GET", "/crm/pushes/"+id, nil).obj()
		if p["status"] != "running" {
			return p
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatal("push never finished")
	return nil
}

func (e *crmEnv) push(tableID, target string, body any) response {
	return e.call("POST", "/tables/"+tableID+"/crm/"+target+"/push", body)
}

func (e *crmEnv) columnNames(tableID string) []string {
	var out []string
	for _, c := range path(e.call("GET", "/tables/"+tableID, nil).json, "columns").([]any) {
		out = append(out, path(c, "name").(string))
	}
	return out
}

// columnValues are a column's values by name, nil for empty cells.
func (e *crmEnv) columnValues(tableID, name string) []any {
	snap := e.call("GET", "/tables/"+tableID, nil).obj()
	colID := ""
	for _, c := range snap["columns"].([]any) {
		if path(c, "name") == name {
			colID = path(c, "id").(string)
		}
	}
	if colID == "" {
		e.t.Fatalf("no column %q", name)
	}
	var out []any
	for _, r := range snap["rows"].([]any) {
		out = append(out, path(r, "cells", colID, "value"))
	}
	return out
}

const people = "First name,Last name,Email,Title,Employees\nAda,Lovelace,ada@acme.example,CTO,\"1,200\"\nGrace,Hopper,,Admiral,\nAlan,Turing,alan@bletchley.example,,lots\n"

func hubspotEnv() map[string]string { return map[string]string{"HUBSPOT_ACCESS_TOKEN": hubspotToken} }

func TestCrm(t *testing.T) {
	t.Run("HubSpot key > comes from HUBSPOT_ACCESS_TOKEN or Settings, and is never sent to the browser", func(t *testing.T) {
		e := newCrmEnv(t, map[string]string{})
		expectMatch(t, "crm", path(e.call("GET", "/settings", nil).json, "crm"), []any{
			map[string]any{"id": "hubspot", "name": "HubSpot", "keyEnv": "HUBSPOT_ACCESS_TOKEN", "keySource": nil},
			map[string]any{"id": "salesforce", "name": "Salesforce", "keySource": nil},
			map[string]any{"id": "pipedrive", "name": "Pipedrive", "keyEnv": "PIPEDRIVE_API_TOKEN", "keySource": nil},
			map[string]any{"id": "attio", "name": "Attio", "keyEnv": "ATTIO_API_TOKEN", "keySource": nil},
		})
		start := time.Now()
		saved := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"hubspot": "pat-na1-saved"}})
		testutil.Within(t, "saving a key", time.Since(start), testutil.ColdCall)
		if path(saved.json, "crm", 0, "keySource") != "settings" || strings.Contains(saved.text, "pat-na1-saved") {
			t.Fatal(saved.text)
		}
		if strings.Contains(e.call("GET", "/meta", nil).text, "pat-na1-saved") {
			t.Fatal("key in /meta")
		}
		env := newCrmEnv(t, hubspotEnv())
		if s := path(env.call("GET", "/settings", nil).json, "crm", 0, "keySource"); s != "env" {
			t.Fatal(s)
		}
	})

	t.Run("HubSpot properties > lists the writable properties for contacts and companies", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		start := time.Now()
		res := e.call("GET", "/crm/hubspot/properties/contacts", nil)
		testutil.Within(t, "property list", time.Since(start), 100*time.Millisecond)
		if res.status != 200 || !strings.Contains(res.text, `"jobtitle"`) || strings.Contains(res.text, "hs_object_id") {
			t.Fatal(res.status, res.text)
		}
		if s := e.call("GET", "/crm/hubspot/properties/deals", nil).status; s != 400 {
			t.Fatal(s)
		}
	})

	t.Run("HubSpot properties > asks for a key when there is none, and explains a rejected one", func(t *testing.T) {
		e := newCrmEnv(t, map[string]string{})
		none := e.call("GET", "/crm/hubspot/properties/contacts", nil)
		if none.status != 400 || !strings.Contains(none.obj()["error"].(string), "HubSpot key") {
			t.Fatal(none.status, none.text)
		}
		e = newCrmEnv(t, map[string]string{"HUBSPOT_ACCESS_TOKEN": "pat-na1-wrong"})
		start := time.Now()
		bad := e.call("GET", "/crm/hubspot/properties/contacts", nil)
		testutil.Within(t, "rejected key", time.Since(start), testutil.ColdCall)
		if bad.status != 502 || !strings.Contains(bad.obj()["error"].(string), "rejected the token") {
			t.Fatal(bad.status, bad.text)
		}
	})

	contactMapping := func(col func(string) string) map[string]any {
		return map[string]any{col("First name"): "firstname", col("Last name"): "lastname", col("Email"): "email", col("Title"): "jobtitle"}
	}

	t.Run("pushing to HubSpot > upserts contacts, skips rows without an email, and writes the record ID back", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, _ := e.leads(people)
		e.hubspot.contacts["alan@bletchley.example"] = &hsRecord{ID: "55", Properties: map[string]string{"email": "alan@bletchley.example"}}
		e.hubspot.keys = append(e.hubspot.keys, "alan@bletchley.example")

		start := time.Now()
		started := e.push(id, "hubspot/contacts", map[string]any{"mapping": contactMapping(col), "writeBack": true})
		if started.status != 202 {
			t.Fatal(started.status, started.text)
		}
		expectMatch(t, "started", started.json, map[string]any{"status": "running", "total": 3, "object": "contacts"})
		done := e.waitForPush(started.obj()["id"].(string))
		testutil.Within(t, "push of 3 rows", time.Since(start), testutil.ColdCall)
		expectMatch(t, "done", done, map[string]any{"status": "done", "total": 3, "done": 3, "created": 1, "updated": 1, "failed": 0, "skipped": 1})
		expectMatch(t, "problems", done["problems"], []any{map[string]any{"status": "skipped", "error": "no email", "rowLabel": "Grace Hopper"}})

		// HubSpot got clean values; empty cells were left out rather than clearing anything.
		sameProps(t, "ada", e.hubspot.contact("ada@acme.example"), map[string]string{"email": "ada@acme.example", "firstname": "Ada", "lastname": "Lovelace", "jobtitle": "CTO"})
		sameProps(t, "alan", e.hubspot.contact("alan@bletchley.example"), map[string]string{"email": "alan@bletchley.example", "firstname": "Alan", "lastname": "Turing"})

		expectMatch(t, "ids", e.columnValues(id, "HubSpot contact ID"), []any{e.hubspot.contacts["ada@acme.example"].ID, nil, "55"})
		e.evMu.Lock()
		sawDone := false
		for _, ev := range e.events {
			sawDone = sawDone || (ev.Type == "push" && ev.Push.Status == "done")
		}
		e.evMu.Unlock()
		if !sawDone {
			t.Fatal("no done event")
		}

		// The mapping is remembered for next time.
		cfg := e.call("GET", "/tables/"+id+"/crm/hubspot/contacts", nil)
		expectMatch(t, "config", cfg.json, map[string]any{"mapping": contactMapping(col), "writeBack": true, "lastPush": map[string]any{"id": started.obj()["id"], "status": "done"}})
	})

	t.Run("pushing to HubSpot > a second push updates the same records and reuses the ID column", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, _ := e.leads(people)
		body := map[string]any{"mapping": contactMapping(col), "writeBack": true}
		first := e.waitForPush(e.push(id, "hubspot/contacts", body).obj()["id"].(string))
		expectMatch(t, "first", first, map[string]any{"created": 2})
		start := time.Now()
		second := e.waitForPush(e.push(id, "hubspot/contacts", body).obj()["id"].(string))
		testutil.Within(t, "second push", time.Since(start), testutil.ColdCall)
		expectMatch(t, "second", second, map[string]any{"created": 0, "updated": 2})
		n := 0
		for _, name := range e.columnNames(id) {
			if strings.HasPrefix(name, "HubSpot contact ID") {
				n++
			}
		}
		if n != 1 {
			t.Fatal(n)
		}
	})

	t.Run("pushing to HubSpot > pushes only the rows asked for", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, rows := e.leads(people)
		start := time.Now()
		done := e.waitForPush(e.push(id, "hubspot/contacts", map[string]any{"mapping": contactMapping(col), "rowIds": []string{rows[2]}}).obj()["id"].(string))
		testutil.Within(t, "one-row push", time.Since(start), testutil.ColdCall)
		expectMatch(t, "done", done, map[string]any{"total": 1, "created": 1})
		expectMatch(t, "keys", e.hubspot.keys, []string{"alan@bletchley.example"})
	})

	t.Run("pushing to HubSpot > companies: cleans numbers, finds existing ones by domain, then remembers their IDs", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, _ := e.leads("Company,Domain,Employees\nAcme,https://www.acme.example,\"1,200\"\nGlobex,globex.example,unknown\n")
		e.hubspot.companies["acme.example"] = &hsRecord{ID: "900", Properties: map[string]string{"domain": "acme.example", "name": "ACME old"}}
		mapping := map[string]any{col("Company"): "name", col("Domain"): "domain", col("Employees"): "numberofemployees"}
		start := time.Now()
		done := e.waitForPush(e.push(id, "hubspot/companies", map[string]any{"mapping": mapping}).obj()["id"].(string))
		testutil.Within(t, "company push", time.Since(start), testutil.ColdCall)
		expectMatch(t, "done", done, map[string]any{"created": 1, "updated": 1, "failed": 0})
		sameProps(t, "acme", e.hubspot.companies["acme.example"].Properties, map[string]string{"domain": "acme.example", "name": "Acme", "numberofemployees": "1200"})
		sameProps(t, "globex", e.hubspot.companies["globex.example"].Properties, map[string]string{"domain": "globex.example", "name": "Globex"})

		e.hubspot.mu.Lock()
		e.hubspot.requests = nil
		e.hubspot.mu.Unlock()
		e.waitForPush(e.push(id, "hubspot/companies", map[string]any{"mapping": mapping}).obj()["id"].(string))
		e.hubspot.mu.Lock()
		defer e.hubspot.mu.Unlock()
		if want := []hsRequest{{"POST", "/crm/objects/2026-09/companies/batch/update"}}; !slices.Equal(e.hubspot.requests, want) {
			t.Fatal(e.hubspot.requests)
		}
	})

	t.Run("pushing to HubSpot > validates the mapping before anything is sent", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, _ := e.leads(people)
		errOf := func(mapping map[string]any, object string) response {
			return e.push(id, "hubspot/"+object, map[string]any{"mapping": mapping})
		}
		start := time.Now()
		if msg := errOf(map[string]any{col("First name"): "firstname"}, "contacts").obj()["error"].(string); !strings.Contains(strings.ToLower(msg), "email") {
			t.Fatal(msg)
		}
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		if msg := errOf(map[string]any{col("Email"): "email", col("Title"): "hs_object_id"}, "contacts").obj()["error"].(string); !strings.Contains(msg, "hs_object_id") {
			t.Fatal(msg)
		}
		if s := errOf(map[string]any{"col_nope": "email"}, "contacts").status; s != 400 {
			t.Fatal(s)
		}
		if msg := errOf(map[string]any{col("Email"): "email", col("Title"): "email"}, "contacts").obj()["error"].(string); !strings.Contains(msg, "twice") {
			t.Fatal(msg)
		}
		if msg := errOf(map[string]any{col("Email"): "name"}, "companies").obj()["error"].(string); !strings.Contains(strings.ToLower(msg), "domain") {
			t.Fatal(msg)
		}
		e.hubspot.mu.Lock()
		defer e.hubspot.mu.Unlock()
		for _, r := range e.hubspot.requests {
			if r.method == "POST" {
				t.Fatal("sent", r)
			}
		}
	})

	t.Run("pushing to HubSpot > refuses a second push on the same table while one runs", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, _ := e.leads(people)
		e.hubspot.delay = 30 * time.Millisecond
		first := e.push(id, "hubspot/contacts", map[string]any{"mapping": contactMapping(col)})
		start := time.Now()
		second := e.push(id, "hubspot/contacts", map[string]any{"mapping": contactMapping(col)})
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		if second.status != 409 {
			t.Fatal(second.status, second.text)
		}
		e.waitForPush(first.obj()["id"].(string))
	})

	t.Run("pushing to HubSpot > a rejected token fails the push with a reason and writes nothing back", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, _ := e.leads(people)
		e.call("GET", "/crm/hubspot/properties/contacts", nil) // warm the property cache
		e.hubspot.mu.Lock()
		e.hubspot.token = "rotated"
		e.hubspot.mu.Unlock()
		start := time.Now()
		done := e.waitForPush(e.push(id, "hubspot/contacts", map[string]any{"mapping": contactMapping(col), "writeBack": true}).obj()["id"].(string))
		testutil.Within(t, "failed push", time.Since(start), testutil.ColdCall)
		if done["status"] != "failed" || !strings.Contains(done["error"].(string), "rejected the token") {
			t.Fatal(done)
		}
		for _, n := range e.columnNames(id) {
			if n == "HubSpot contact ID" {
				t.Fatal("wrote back")
			}
		}
	})

	t.Run("pushing to HubSpot > pushes 500 contacts end to end in under a second", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		var csv strings.Builder
		csv.WriteString("Email,First name\n")
		for i := range 500 {
			fmt.Fprintf(&csv, "p%d@acme.example,P%d\n", i, i)
		}
		id, col, _ := e.leads(csv.String())
		start := time.Now()
		done := e.waitForPush(e.push(id, "hubspot/contacts", map[string]any{"mapping": map[string]any{col("Email"): "email", col("First name"): "firstname"}, "writeBack": true}).obj()["id"].(string))
		testutil.Within(t, "500-contact push", time.Since(start), time.Second)
		expectMatch(t, "done", done, map[string]any{"status": "done", "created": 500})
	})

	t.Run("deleting a table > drops its saved HubSpot mapping, push history and record links", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, _ := e.leads(people)
		e.waitForPush(e.push(id, "hubspot/contacts", map[string]any{"mapping": map[string]any{col("Email"): "email"}, "writeBack": true}).obj()["id"].(string))
		if e.store.GetSetting("crm_mapping:"+id+":hubspot:contacts") == "" {
			t.Fatal("mapping not saved")
		}
		start := time.Now()
		if s := e.call("DELETE", "/tables/"+id, nil).status; s != 204 {
			t.Fatal(s)
		}
		testutil.Within(t, "delete", time.Since(start), testutil.ColdCall)
		for _, q := range []string{"SELECT COUNT(*) FROM settings WHERE key LIKE 'crm_%'", "SELECT COUNT(*) FROM crm_pushes", "SELECT COUNT(*) FROM crm_links"} {
			if n := e.store.Count(q); n != 0 {
				t.Fatal(q, n)
			}
		}
	})
}

const sfOrg = "https://acme.my.salesforce.com"

func sfEnv() map[string]string {
	return map[string]string{"SALESFORCE_DOMAIN": "acme.my.salesforce.com", "SALESFORCE_CLIENT_ID": "3MVG9test", "SALESFORCE_CLIENT_SECRET": "test-secret"}
}

const sfPeople = "First name,Last name,Company,Email,Employees\nAda,Lovelace,Acme,ada@acme.example,\"1,200\"\nGrace,Hopper,,grace@navy.example,\nAlan,Turing,Bletchley,,\n"

func TestSalesforcePush(t *testing.T) {
	t.Run("Salesforce connection > needs all three settings, normalizes the domain, and never sends the secret to the browser", func(t *testing.T) {
		e := newCrmEnv(t, map[string]string{})
		sfInfo := func() any { return path(e.call("GET", "/settings", nil).json, "crm", 1) }
		expectMatch(t, "empty", sfInfo(), map[string]any{"keySource": nil, "domain": nil, "clientId": nil})
		if s := e.call("GET", "/crm/salesforce/properties/leads", nil).status; s != 400 {
			t.Fatal(s)
		}
		if s := e.call("PUT", "/settings", map[string]any{"salesforce": map[string]any{"domain": "https://evil.example"}}).status; s != 400 {
			t.Fatal(s)
		}
		start := time.Now()
		saved := e.call("PUT", "/settings", map[string]any{"salesforce": map[string]any{"domain": "https://acme.lightning.force.com", "clientId": "3MVG9test"}, "keys": map[string]any{"salesforce": "test-secret"}})
		testutil.Within(t, "saving", time.Since(start), testutil.ColdCall)
		if saved.status != 200 || strings.Contains(saved.text, "test-secret") {
			t.Fatal(saved.status, saved.text)
		}
		expectMatch(t, "saved", sfInfo(), map[string]any{"keySource": "settings", "domain": sfOrg, "clientId": "3MVG9test"})
		if strings.Contains(e.call("GET", "/meta", nil).text, "test-secret") {
			t.Fatal("secret in /meta")
		}
	})

	t.Run("Salesforce connection > lists writable fields and says which a new Lead needs", func(t *testing.T) {
		e := newCrmEnv(t, sfEnv())
		start := time.Now()
		res := e.call("GET", "/crm/salesforce/properties/leads", nil)
		// One cold call: sign-in + describe.
		testutil.Within(t, "field list", time.Since(start), testutil.ColdCall)
		var names, needed []any
		for _, p := range path(res.json, "properties").([]any) {
			names = append(names, path(p, "name"))
			if path(p, "requiredOnCreate") == true {
				needed = append(needed, path(p, "name"))
			}
		}
		expectMatch(t, "names", names, []any{"FirstName", "LastName", "Company", "Email", "Title", "Phone", "Website", "NumberOfEmployees", "Status"})
		expectMatch(t, "needed", needed, []any{"LastName", "Company"})
		if s := e.call("GET", "/crm/salesforce/properties/opportunities", nil).status; s != 400 {
			t.Fatal(s)
		}
	})

	t.Run("Salesforce connection > explains a wrong consumer secret", func(t *testing.T) {
		env := sfEnv()
		env["SALESFORCE_CLIENT_SECRET"] = "wrong"
		e := newCrmEnv(t, env)
		start := time.Now()
		res := e.call("GET", "/crm/salesforce/properties/leads", nil)
		testutil.Within(t, "refused sign-in", time.Since(start), testutil.ColdCall)
		if res.status != 502 || !strings.Contains(res.obj()["error"].(string), "rejected the consumer key or secret") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("Salesforce push > creates Leads, writes their IDs back, and updates the same Leads next time", func(t *testing.T) {
		e := newCrmEnv(t, sfEnv())
		id, col, _ := e.leads(sfPeople)
		mapping := map[string]any{col("First name"): "FirstName", col("Last name"): "LastName", col("Company"): "Company", col("Email"): "Email", col("Employees"): "NumberOfEmployees"}
		start := time.Now()
		first := e.push(id, "salesforce/leads", map[string]any{"mapping": mapping, "writeBack": true})
		if first.status != 202 {
			t.Fatal(first.status, first.text)
		}
		done := e.waitForPush(first.obj()["id"].(string))
		testutil.Within(t, "push of 3 rows", time.Since(start), 300*time.Millisecond)
		expectMatch(t, "done", done, map[string]any{"crm": "salesforce", "object": "leads", "status": "done", "created": 1, "updated": 0, "skipped": 2, "failed": 0})
		expectMatch(t, "problems", done["problems"], []any{
			map[string]any{"rowLabel": "Grace Hopper", "error": "no Company (needed to create a Lead)"},
			map[string]any{"rowLabel": "Alan Turing", "error": "no email"},
		})
		leads := e.sf.all("Lead")
		if len(leads) != 1 {
			t.Fatal(leads)
		}
		// Typed: the employee count goes over as a number.
		expectMatch(t, "lead", leads[0], map[string]any{"FirstName": "Ada", "LastName": "Lovelace", "Company": "Acme", "Email": "ada@acme.example", "NumberOfEmployees": 1200})
		if v := e.columnValues(id, "Salesforce lead ID")[0]; v != leads[0]["Id"] {
			t.Fatal(v)
		}

		// Second push: same Lead, by its record ID; no search needed for it.
		e.sf.mu.Lock()
		e.sf.records["Lead"].byID[leads[0]["Id"].(string)]["Title"] = "Countess"
		e.sf.mu.Unlock()
		again := e.waitForPush(e.push(id, "salesforce/leads", map[string]any{"mapping": mapping, "writeBack": true}).obj()["id"].(string))
		expectMatch(t, "again", again, map[string]any{"created": 0, "updated": 1, "skipped": 2})
		if n, logins := len(e.sf.all("Lead")), e.sf.logins; n != 1 || logins != 1 {
			t.Fatal(n, logins)
		}
		expectMatch(t, "config", e.call("GET", "/tables/"+id+"/crm/salesforce/leads", nil).json, map[string]any{"mapping": mapping, "writeBack": true, "lastPush": map[string]any{"id": again["id"]}})
	})

	t.Run("Salesforce push > refuses a mapping Salesforce couldn't use, before pushing anything", func(t *testing.T) {
		e := newCrmEnv(t, sfEnv())
		id, col, _ := e.leads(sfPeople)
		errOf := func(mapping map[string]any) string {
			return e.push(id, "salesforce/leads", map[string]any{"mapping": mapping}).obj()["error"].(string)
		}
		start := time.Now()
		if msg := errOf(map[string]any{col("Last name"): "LastName"}); !strings.Contains(msg, "Map a column to Email") {
			t.Fatal(msg)
		}
		testutil.Within(t, "refusal", time.Since(start), testutil.ColdCall)
		expectMatch(t, "company", errOf(map[string]any{col("Email"): "Email", col("Last name"): "LastName"}), re(`Company \(Company\).*create new leads`))
		if msg := errOf(map[string]any{col("Email"): "Email", col("Last name"): "LastName", col("Company"): "Rating__c"}); !strings.Contains(msg, `no writable leads field "Rating__c"`) {
			t.Fatal(msg)
		}
		if n := len(e.sf.all("Lead")); n != 0 {
			t.Fatal(n)
		}
	})

	t.Run("Salesforce push > updates an Account that already has the website, and creates the others", func(t *testing.T) {
		e := newCrmEnv(t, sfEnv())
		e.sf.records["Account"].set("001000000000999AAA", map[string]any{"Id": "001000000000999AAA", "Name": "Acme Corp", "Website": "https://www.acme.example"})
		id, col, _ := e.leads("Company,Site,Industry\nAcme,acme.example,Rockets\nHooli,https://hooli.example/about,Tech\n")
		start := time.Now()
		done := e.waitForPush(e.push(id, "salesforce/accounts", map[string]any{"mapping": map[string]any{col("Company"): "Name", col("Site"): "Website", col("Industry"): "Industry"}}).obj()["id"].(string))
		testutil.Within(t, "account push", time.Since(start), testutil.ColdCall)
		expectMatch(t, "done", done, map[string]any{"created": 1, "updated": 1})
		expectMatch(t, "acme", e.sf.all("Account")[0], map[string]any{"Name": "Acme", "Industry": "Rockets"})
	})

	t.Run("Salesforce push > pushes 500 Leads in under a second", func(t *testing.T) {
		e := newCrmEnv(t, sfEnv())
		var csv strings.Builder
		csv.WriteString("Last name,Company,Email")
		for i := range 500 {
			fmt.Fprintf(&csv, "\nL%d,Acme,l%d@acme.example", i, i)
		}
		id, col, _ := e.leads(csv.String())
		start := time.Now()
		done := e.waitForPush(e.push(id, "salesforce/leads", map[string]any{"mapping": map[string]any{col("Last name"): "LastName", col("Company"): "Company", col("Email"): "Email"}}).obj()["id"].(string))
		testutil.Within(t, "500-lead push", time.Since(start), time.Second)
		expectMatch(t, "done", done, map[string]any{"created": 500})
	})
}

// sameProps checks a fake CRM record's properties exactly (toEqual: nothing more, nothing less).
func sameProps(t *testing.T, what string, got, want map[string]string) {
	t.Helper()
	if !maps.Equal(got, want) {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}
