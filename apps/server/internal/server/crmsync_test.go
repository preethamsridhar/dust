package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/crm"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// addContact adds a HubSpot contact the table doesn't have yet.
func (f *fakeHubspot) addContact(email, first, title string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.contacts[email] = &hsRecord{ID: "9" + first, Properties: map[string]string{"email": email, "firstname": first, "lastname": "Example", "jobtitle": title, "company": "Acme"}, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)}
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

func TestCrmSyncReviewed(t *testing.T) {
	setup := func(t *testing.T, contacts int) (*crmEnv, string) {
		e := newCrmEnv(t, hubspotEnv())
		e.hubspot.seedContacts(contacts)
		id := e.importContacts()
		if res := e.call("PUT", "/tables/"+id+"/crm-sync", map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily", "pull": true}); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		return e, id
	}

	t.Run("a pull reads past the import's 10,000, and says when it couldn't read everything", func(t *testing.T) {
		e, id := setup(t, 3)
		e.sync.MaxRecords = 4
		e.hubspot.addContact("a@acme.example", "A", "CTO")
		e.hubspot.addContact("b@acme.example", "B", "CTO")
		start := time.Now()
		run := e.call("POST", "/tables/"+id+"/crm-sync/run", nil)
		testutil.Within(t, "a capped pull", time.Since(start), 2*testutil.ColdCall)
		expectMatch(t, "capped", path(run.json, "last"), map[string]any{"status": "done", "added": 1,
			"summary": "Pulled 1 new HubSpot contact. Only the first 4 HubSpot contacts were read: the table can't hold more rows."})
	})

	t.Run("updating rows near the row limit isn't refused", func(t *testing.T) {
		e, id := setup(t, 3)
		e.sync.MaxRecords = 3
		e.hubspot.setTitle("person0@acme.example", "CTO")
		run := e.call("POST", "/tables/"+id+"/crm-sync/run", nil)
		expectMatch(t, "updated", path(run.json, "last"), map[string]any{"status": "done", "updated": 1})
	})

	t.Run("runs from Sync now and from the schedule are told apart", func(t *testing.T) {
		e, id := setup(t, 1)
		run := e.call("POST", "/tables/"+id+"/crm-sync/run", nil)
		expectMatch(t, "now", path(run.json, "last"), map[string]any{"trigger": "now"})
		run = e.call("POST", "/tables/"+id+"/crm-sync/run", map[string]any{"from": "dialog"})
		expectMatch(t, "dialog", path(run.json, "last"), map[string]any{"trigger": "dialog"})
		e.advance(25 * time.Hour)
		e.sync.Tick()
		e.sync.Wait()
		expectMatch(t, "scheduled", path(e.call("GET", "/tables/"+id+"/crm-sync", nil).json, "last"), map[string]any{"trigger": "schedule"})
	})

	t.Run("deleting the table removes its sync", func(t *testing.T) {
		e, id := setup(t, 1)
		if res := e.call("DELETE", "/tables/"+id, nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
		if v := e.store.GetSetting(syncKey(id)); v != "" {
			t.Fatal(v)
		}
	})
}

func TestSyncPairsSkipAmbiguousLabels(t *testing.T) {
	props := []crm.Property{{Name: "company", Label: "Company Name"}, {Name: "custom_co", Label: "Company Name"}, {Name: "email", Label: "Email"}}
	text := core.ColumnConfig{Type: "text"}
	cols := []core.Column{{ID: "c1", Name: "Company Name", Config: text}, {ID: "c2", Name: "Email", Config: text}, {ID: "id", Name: "HubSpot contact ID", Config: text}}
	got, took := testutil.Fastest(3, func() map[string]string { return syncPairs(props, cols, "id") })
	testutil.Within(t, "pairing fields with columns", took, time.Millisecond)
	// Only one of the two was imported (no numbered column): the first field with the label keeps it.
	sameJSON(t, "one imported", got, map[string]string{"company": "c1", "email": "c2"})
	// Both were imported, as "Company Name" and "Company Name (2)": which is which can't be told.
	cols = append(cols, core.Column{ID: "c3", Name: "Company Name (2)", Config: text})
	sameJSON(t, "both imported", syncPairs(props, cols, "id"), map[string]string{"email": "c2"})
}

func TestCrmSyncPullsOnlyNewRecords(t *testing.T) {
	// The import read 2 of the CRM's 3 contacts; a third is added after it.
	e := newCrmEnv(t, hubspotEnv())
	e.hubspot.seedContacts(3)
	res := e.importCRM("hubspot/contacts", map[string]any{"limit": 2})
	if res.status != 201 {
		t.Fatal(res.status, res.text)
	}
	id := path(res.json, "table", "id").(string)
	if set := e.call("PUT", "/tables/"+id+"/crm-sync", map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily", "pull": true}); set.status != 200 {
		t.Fatal(set.status, set.text)
	}
	e.hubspot.addContact("new@acme.example", "Newbie", "VP Sales")
	start := time.Now()
	run := e.call("POST", "/tables/"+id+"/crm-sync/run", nil)
	testutil.Within(t, "a pull of 4 HubSpot contacts", time.Since(start), 2*testutil.ColdCall)
	// The contact the import left out is older than the table: not new, so not added (nor enriched).
	expectMatch(t, "last", path(run.json, "last"), map[string]any{"status": "done", "added": 1, "summary": "Pulled 1 new HubSpot contact."})
	expectMatch(t, "emails", e.columnValues(id, "Email"), []any{"person0@acme.example", "person1@acme.example", "new@acme.example"})
}
