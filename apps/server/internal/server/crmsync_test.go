package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// addContact adds a HubSpot contact the table doesn't have yet.
func (f *fakeHubspot) addContact(email, first, title string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.contacts[email] = &hsRecord{ID: "9" + first, Properties: map[string]string{"email": email, "firstname": first, "lastname": "Example", "jobtitle": title, "company": "Acme"}}
	f.keys = append(f.keys, email)
}

func (f *fakeHubspot) setTitle(email, title string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.contacts[email].Properties["jobtitle"] = title
}

func (e *crmEnv) importContacts() string {
	e.t.Helper()
	res := e.importCRM("hubspot/contacts", map[string]any{})
	if res.status != 201 {
		e.t.Fatal(res.status, res.text)
	}
	return path(res.json, "table", "id").(string)
}

func TestCrmSync(t *testing.T) {
	t.Run("pull: new and changed HubSpot contacts come into the table they were imported into", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		e.hubspot.seedContacts(3)
		id := e.importContacts()
		set := e.call("PUT", "/tables/"+id+"/crm-sync", map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily", "pull": true})
		if set.status != 200 {
			t.Fatal(set.status, set.text)
		}
		expectMatch(t, "sync", set.obj(), map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily", "pull": true, "push": false,
			"nextRunAt": "2026-12-31T09:00:00Z"})

		e.hubspot.setTitle("person1@acme.example", "CTO")
		e.hubspot.addContact("new@acme.example", "Newbie", "VP Sales")
		start := time.Now()
		run := e.call("POST", "/tables/"+id+"/crm-sync/run", nil)
		testutil.Within(t, "a pull of 4 HubSpot contacts", time.Since(start), 2*testutil.ColdCall)
		if run.status != 200 {
			t.Fatal(run.status, run.text)
		}
		expectMatch(t, "last", path(run.json, "last"), map[string]any{"status": "done", "added": 1, "updated": 1,
			"summary": "Pulled 1 new and 1 changed HubSpot contact."})
		expectMatch(t, "titles", e.columnValues(id, "Job Title"), []any{"Engineer", "CTO", "Engineer", "VP Sales"})
		expectMatch(t, "ids", e.columnValues(id, "HubSpot contact ID")[3], "9Newbie")

		// Nothing changed: nothing written.
		again := e.call("POST", "/tables/"+id+"/crm-sync/run", nil)
		expectMatch(t, "again", path(again.json, "last"), map[string]any{"status": "done", "added": 0, "updated": 0, "summary": "HubSpot contacts: nothing new or changed."})
	})

	t.Run("push: the table goes to HubSpot with the mapping saved by the last push", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, col, rows := e.leads(people)
		first := e.push(id, "hubspot/contacts", map[string]any{"mapping": map[string]any{col("Email"): "email", col("Title"): "jobtitle"}})
		e.waitForPush(first.obj()["id"].(string))
		if res := e.call("PUT", "/tables/"+id+"/crm-sync", map[string]any{"crm": "hubspot", "object": "contacts", "every": "hourly", "push": true}); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		e.call("PATCH", "/tables/"+id+"/rows/"+rows[0], map[string]any{"columnId": col("Title"), "value": "Chief Scientist"})
		run := e.call("POST", "/tables/"+id+"/crm-sync/run", nil)
		if run.status != 200 || path(run.json, "last", "status") != "done" {
			t.Fatal(run.status, run.text)
		}
		pushID, _ := path(run.json, "last", "pushId").(string)
		if pushID == "" {
			t.Fatal(run.text)
		}
		done := e.waitForPush(pushID)
		if done["status"] != "done" || e.hubspot.contact("ada@acme.example")["jobtitle"] != "Chief Scientist" {
			t.Fatal(done, e.hubspot.contact("ada@acme.example"))
		}
		mustMatch(t, "summary", path(run.json, "last", "summary").(string), "Pushing 3 rows to HubSpot contacts.")
	})

	t.Run("runs by itself when due, and records a failure without giving up", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		e.hubspot.seedContacts(2)
		id := e.importContacts()
		e.call("PUT", "/tables/"+id+"/crm-sync", map[string]any{"crm": "hubspot", "object": "contacts", "every": "hourly", "pull": true})
		e.hubspot.addContact("new@acme.example", "Newbie", "VP Sales")

		e.advance(30 * time.Minute)
		start := time.Now()
		if ran := e.sync.Tick(); len(ran) != 0 {
			t.Fatal("ran early", ran)
		}
		testutil.Within(t, "a tick with nothing due", time.Since(start), 20*time.Millisecond)
		e.advance(31 * time.Minute)
		if ran := e.sync.Tick(); len(ran) != 1 || ran[0] != id {
			t.Fatal(ran)
		}
		e.sync.Wait()
		if n := len(e.columnValues(id, "Email")); n != 3 {
			t.Fatal(n)
		}
		got := e.call("GET", "/tables/"+id+"/crm-sync", nil).obj()
		expectMatch(t, "after", got, map[string]any{"last": map[string]any{"status": "done", "added": 1}, "nextRunAt": "2026-12-30T11:01:00Z"})

		// The token is revoked: the run fails, says why, and the next one is still on.
		e.hubspot.mu.Lock()
		e.hubspot.token = "rotated"
		e.hubspot.mu.Unlock()
		e.advance(time.Hour)
		e.sync.Tick()
		e.sync.Wait()
		failed := e.call("GET", "/tables/"+id+"/crm-sync", nil).obj()
		expectMatch(t, "failed", failed, map[string]any{"last": map[string]any{"status": "failed"}, "nextRunAt": "2026-12-30T12:01:00Z"})
		mustMatch(t, "error", fmt.Sprint(path(failed, "last", "error")), "HubSpot")
	})

	t.Run("refuses a sync it can't run, and turns off", func(t *testing.T) {
		e := newCrmEnv(t, hubspotEnv())
		id, _, _ := e.leads(people)
		cases := []struct {
			body any
			want string
		}{
			{map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily"}, "Pick pull, push or both."},
			{map[string]any{"crm": "hubspot", "object": "contacts", "every": "monthly", "pull": true}, "every must be hourly, daily or weekly"},
			{map[string]any{"crm": "pipedrive", "object": "contacts", "every": "daily", "pull": true}, "unknown CRM pipedrive (hubspot or salesforce)"},
			{map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily", "pull": true}, "Pull needs a HubSpot contact ID column: import the table from HubSpot, or turn pull off."},
			{map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily", "push": true}, "Push needs a saved column mapping: push to HubSpot contacts once first."},
		}
		for _, c := range cases {
			start := time.Now()
			res := e.call("PUT", "/tables/"+id+"/crm-sync", c.body)
			testutil.Within(t, "refusing a sync", time.Since(start), testutil.ColdCall)
			if res.status != 400 || path(res.json, "error") != c.want {
				t.Fatalf("%v: %d %s", c.body, res.status, res.text)
			}
		}
		if res := e.call("GET", "/tables/"+id+"/crm-sync", nil); res.status != 200 || res.json != nil {
			t.Fatal(res.status, res.text)
		}
		e.hubspot.seedContacts(1)
		imported := e.importContacts()
		e.call("PUT", "/tables/"+imported+"/crm-sync", map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily", "pull": true})
		if res := e.call("DELETE", "/tables/"+imported+"/crm-sync", nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
		e.advance(48 * time.Hour)
		if ran := e.sync.Tick(); len(ran) != 0 {
			t.Fatal("ran after being turned off")
		}
	})
}
