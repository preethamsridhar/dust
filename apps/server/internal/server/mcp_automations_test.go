package server

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestAutomationsOverMCP(t *testing.T) {
	hook := &hookRecorder{}
	e := newMCPEnv(t, mcpOpts{
		fetch:   fakeFetch(map[string]http.Handler{"https://hooks.example/": hook}),
		resolve: func(context.Context, string) ([]string, error) { return []string{"203.0.113.10"}, nil },
	})
	c := e.connect("", "")
	e.call(c, "create_table", map[string]any{"name": "Leads", "columns": []string{"Email", "Score"}})
	e.call(c, "write_rows", map[string]any{"table": "Leads", "rows": []any{map[string]any{"Email": "ada@acme.example", "Score": "90"}}})

	start := time.Now()
	made := e.call(c, "automate", map[string]any{"table": "Leads", "name": "Hot to Slack",
		"when":    map[string]any{"rules": []any{map[string]any{"column": "Score", "test": "greater_than", "value": "70"}}},
		"webhook": "https://hooks.example/x"})
	testutil.Within(t, "automate", time.Since(start), testutil.ColdCall)
	expectMatch(t, "made", made, map[string]any{"name": "Hot to Slack", "enabled": true, "when": `Score > "70"`, "then": "Post to hooks.example", "fired": 0.0})

	e.call(c, "write_rows", map[string]any{"table": "Leads", "rows": []any{map[string]any{"Email": "grace@globex.example", "Score": "80"}}})
	eventually(t, "posted", time.Second, func() bool { return hook.count() == 1 })

	list := e.call(c, "list_automations", map[string]any{"table": "Leads"})
	expectMatch(t, "list", list, map[string]any{"automations": []any{map[string]any{"name": "Hot to Slack", "fired": 1.0}}})

	off := e.call(c, "automate", map[string]any{"table": "Leads", "automation": "hot to slack", "enabled": false})
	expectMatch(t, "off", off, map[string]any{"enabled": false})
	mustMatch(t, "no campaign yet", e.fail(c, "automate", map[string]any{"table": "Leads", "name": "x",
		"when": map[string]any{"rules": []any{map[string]any{"column": "Score", "test": "not_empty"}}}, "campaign": true}),
		"Add rows to a campaign once first")
	mustMatch(t, "unknown column", e.fail(c, "automate", map[string]any{"table": "Leads", "name": "x",
		"when": map[string]any{"rules": []any{map[string]any{"column": "Nope", "test": "not_empty"}}}, "webhook": "https://hooks.example/x"}),
		"Nope")
	gone := e.call(c, "automate", map[string]any{"table": "Leads", "automation": "Hot to Slack", "delete": true})
	expectMatch(t, "deleted", gone, map[string]any{"deleted": "Hot to Slack"})
	expectMatch(t, "empty", e.call(c, "list_automations", map[string]any{"table": "Leads"}), map[string]any{"automations": []any{}})
}
