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
			{map[string]any{"crm": "zoho", "object": "contacts", "every": "daily", "pull": true}, "unknown CRM zoho (hubspot, salesforce, pipedrive or attio)"},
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

func TestCrmSyncSalesforceAndImportedFields(t *testing.T) {
	t.Run("Salesforce: leads the import left out aren't pulled as new (CreatedDate in Salesforce's format)", func(t *testing.T) {
		e := newCrmEnv(t, sfEnv())
		lead := func(i int, created string) map[string]any {
			return map[string]any{"FirstName": fmt.Sprintf("L%d", i), "LastName": "Example", "Company": "Acme", "Email": fmt.Sprintf("l%d@acme.example", i), "CreatedDate": created}
		}
		// Newest first: the import of 2 leaves out the oldest.
		e.sf.seed("Lead", 3, func(i int) map[string]any { return lead(i, fmt.Sprintf("2026-0%d-01T00:00:00.000+0000", 3-i)) })
		res := e.importCRM("salesforce/leads", map[string]any{"limit": 2, "fields": []string{"FirstName", "LastName", "Company", "Email"}})
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		id := path(res.json, "table", "id").(string)
		if set := e.call("PUT", "/tables/"+id+"/crm-sync", map[string]any{"crm": "salesforce", "object": "leads", "every": "daily", "pull": true}); set.status != 200 {
			t.Fatal(set.status, set.text)
		}
		e.sf.seed("Lead", 1, func(int) map[string]any { return lead(9, time.Now().UTC().Format("2006-01-02T15:04:05.000-0700")) })
		start := time.Now()
		run := e.call("POST", "/tables/"+id+"/crm-sync/run", nil)
		testutil.Within(t, "a pull of 4 Salesforce leads", time.Since(start), 2*testutil.ColdCall)
		expectMatch(t, "last", path(run.json, "last"), map[string]any{"status": "done", "added": 1, "summary": "Pulled 1 new Salesforce lead."})
	})

	t.Run("a record made just before the import still comes in, if the import didn't take it", func(t *testing.T) {
		got, took := testutil.Fastest(3, func() []bool {
			table := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
			return []bool{
				olderThan("2026-12-30T08:59:00Z", table),         // a minute before: may have been missed while the import paged
				olderThan("2026-12-30T08:00:00Z", table),         // an hour before: the import chose to leave it out
				olderThan("2026-12-30T08:00:00.000+0000", table), // Salesforce's format
				olderThan("2026-12-30 08:00:00", table),          // Pipedrive's older format, in UTC
				olderThan("", table),                             // no date: counts as new
			}
		})
		testutil.Within(t, "olderThan", took, time.Millisecond)
		sameJSON(t, "older", got, []bool{false, true, true, true, false})
	})

	t.Run("pull fills each column from the field the import put there, even when labels are shared", func(t *testing.T) {
		text := core.ColumnConfig{Type: "text"}
		props := []crm.Property{{Name: "company", Label: "Company Name"}, {Name: "custom_co", Label: "Company Name"}, {Name: "email", Label: "Email"}}
		cols := []core.Column{{ID: "c1", Name: "Company Name", Config: text}, {ID: "c2", Name: "Email", Config: text}, {ID: "id", Name: "HubSpot contact ID", Config: text}}
		got, took := testutil.Fastest(3, func() map[string]string {
			return syncPairsFrom(map[string]string{"custom_co": "c1", "email": "c2", "gone": "c9"}, props, cols, "id")
		})
		testutil.Within(t, "pairing by the import's fields", took, time.Millisecond)
		sameJSON(t, "saved", got, map[string]string{"custom_co": "c1", "email": "c2"})
		// A column added after the import, named after a field no other field shares, is filled too.
		titled := append(cols, core.Column{ID: "c4", Name: "Job Title", Config: text})
		withTitle := append(props, crm.Property{Name: "jobtitle", Label: "Job Title"})
		sameJSON(t, "added later", syncPairsFrom(map[string]string{"custom_co": "c1", "email": "c2"}, withTitle, titled, "id"),
			map[string]string{"custom_co": "c1", "email": "c2", "jobtitle": "c4"})
		// No record of the import (an older table): a shared label isn't guessed at.
		sameJSON(t, "unsaved", syncPairsFrom(nil, props, cols, "id"), map[string]string{"email": "c2"})
	})
}
