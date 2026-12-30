package server

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestAudiencesOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	ops := &Ops{Store: e.store, Bus: NewEventBus()}
	contacts, err := ops.TableFromRows("Contacts", []string{"Email", "Name", "Lifecycle"}, [][]string{{"ada@acme.example", "Ada", "lead"}, {"grace@globex.example", "Grace", "customer"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ops.TableFromRows("Signals", []string{"email", "Job change"}, [][]string{{"grace@globex.example", "New role: CTO"}}); err != nil {
		t.Fatal(err)
	}
	cols, _ := e.store.ListColumns(contacts.ID)
	if _, err := e.store.CreateView(contacts.ID, "Leads", []byte(`{"search":"","filters":[{"columnId":"`+cols[2].ID+`","op":"equals","value":"lead"}],"sort":null,"hidden":[]}`)); err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")

	mustMatch(t, "unknown view", e.fail(c, "create_audience", map[string]any{"name": "Hot", "key": "Email",
		"sources": []any{map[string]any{"table": "Contacts", "view": "Nope"}}}), `Contacts has no saved view named Nope \(its views: Leads\)`)
	mustMatch(t, "unknown key", e.fail(c, "create_audience", map[string]any{"name": "Hot", "key": "Phone",
		"sources": []any{map[string]any{"table": "Contacts"}}}), `Contacts has no column Phone to match rows on`)

	start := time.Now()
	made := e.call(c, "create_audience", map[string]any{"name": "Hot leads", "key": "Email",
		"sources": []any{map[string]any{"table": "contacts", "view": "leads"}, map[string]any{"table": "Signals"}}})
	testutil.Within(t, "create_audience", time.Since(start), testutil.ColdCall)
	expectMatch(t, "made", made, map[string]any{"table": "Hot leads", "rows": 2.0, "key": "Email",
		"sources": []any{map[string]any{"table": "Contacts", "view": "Leads"}, map[string]any{"table": "Signals"}}})

	start = time.Now()
	again := e.call(c, "refresh_audience", map[string]any{"table": "Hot leads"})
	testutil.Within(t, "refresh_audience", time.Since(start), testutil.ColdCall)
	expectMatch(t, "refreshed", again, map[string]any{"table": "Hot leads", "rows": 2.0, "added": 0.0, "removed": 0.0})
	mustMatch(t, "not an audience", e.fail(c, "refresh_audience", map[string]any{"table": "Signals"}), `Signals isn't an audience`)
}
