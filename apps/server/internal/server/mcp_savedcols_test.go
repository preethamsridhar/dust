package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestSavedColumnsOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	ops := &Ops{Store: e.store, Bus: NewEventBus()}
	if _, err := ops.TableFromRows("Q1", []string{"First name", "Last name", "Domain"}, [][]string{{"Ada", "Lovelace", "acme.example"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.TableFromRows("Q2", []string{"First name", "Last name", "Website domain"}, [][]string{{"Grace", "Hopper", "globex.example"}}); err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")
	e.call(c, "add_column", map[string]any{"table": "Q1", "name": "Work email", "type": "enrichment",
		"enrichment": map[string]any{"recipe": "work_email", "output": "email", "inputs": map[string]any{"first_name": "First name", "last_name": "Last name", "domain": "Domain"}}})

	start := time.Now()
	saved := e.call(c, "save_column", map[string]any{"table": "Q1", "column": "Work email", "name": "Email waterfall"})
	testutil.Within(t, "save_column", time.Since(start), testutil.ColdCall)
	expectMatch(t, "saved", saved, map[string]any{"name": "Email waterfall", "kind": "enrich", "needs": []any{"Domain", "First name", "Last name"}})
	expectMatch(t, "listed", e.call(c, "list_saved_columns", map[string]any{}), map[string]any{
		"saved_columns": []any{map[string]any{"name": "Email waterfall", "needs": []any{"Domain", "First name", "Last name"}}}})

	mustMatch(t, "missing input", e.fail(c, "add_saved_column", map[string]any{"table": "Q2", "saved": "email waterfall"}), `Pick a column for Domain`)
	start = time.Now()
	added := e.call(c, "add_saved_column", map[string]any{"table": "Q2", "saved": "email waterfall", "name": "Work email", "inputs": map[string]any{"Domain": "Website domain"}})
	testutil.Within(t, "add_saved_column", time.Since(start), testutil.ColdCall)
	expectMatch(t, "added", added, map[string]any{"column": "Work email", "kind": "enrich"})
	desc := e.call(c, "describe_table", map[string]any{"table": "Q2"})
	raw, _ := json.Marshal(desc)
	mustMatch(t, "reads the picked column", string(raw), `Website domain`)
}
