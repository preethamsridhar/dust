package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestCrmSyncOverMCP(t *testing.T) {
	hs := newFakeHubspot(hubspotToken)
	hs.seedContacts(2)
	e := newMCPEnv(t, mcpOpts{crm: true, env: hubspotEnv(), fetch: fakeFetch(map[string]http.Handler{"https://api.hubapi.com/": hs})})
	imported, err := e.crm.Import(context.Background(), "hubspot", "contacts", ImportRequest{Name: "Customers", Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")

	start := time.Now()
	got := e.call(c, "sync_with_crm", map[string]any{"table": "Customers", "crm": "hubspot", "object": "contacts", "every": "daily", "pull": true})
	testutil.Within(t, "sync_with_crm", time.Since(start), testutil.ColdCall)
	expectMatch(t, "set", got, map[string]any{"crm": "hubspot", "object": "contacts", "every": "daily", "pull": true, "push": false})

	hs.addContact("new@acme.example", "Newbie", "VP Sales")
	ran := e.call(c, "sync_with_crm", map[string]any{"table": "Customers", "run_now": true})
	expectMatch(t, "ran", ran, map[string]any{"last": map[string]any{"status": "done", "added": 1, "summary": "Pulled 1 new HubSpot contact."}})
	if rows, _ := e.store.ListRows(imported.Table.ID); len(rows) != 3 {
		t.Fatal(len(rows))
	}

	off := e.call(c, "sync_with_crm", map[string]any{"table": "Customers", "every": "off"})
	expectMatch(t, "off", off, map[string]any{"sync": "off"})
	mustMatch(t, "nothing to run", e.fail(c, "sync_with_crm", map[string]any{"table": "Customers", "run_now": true}), "This table has no CRM sync.")
	mustMatch(t, "bad", e.fail(c, "sync_with_crm", map[string]any{"table": "Customers", "crm": "hubspot", "object": "contacts", "every": "daily"}), "Pick pull, push or both.")
}
