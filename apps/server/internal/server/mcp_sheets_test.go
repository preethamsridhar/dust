package server

// The formula helper and Google Sheets over MCP.

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestFormulaHelperOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	c := e.connect("", "")
	e.call(c, "create_table", map[string]any{"name": "Leads", "columns": []string{"Name", "Website", "Score"}})
	e.call(c, "write_rows", map[string]any{"table": "Leads", "rows": []any{
		map[string]any{"Name": "Ada", "Website": "https://www.acme.example"},
		map[string]any{"Name": "Grace", "Website": "globex.example"},
	}})
	e.aiReply = func(req ResearchRequest) (string, error) {
		return `{"formula": {"op": "score", "rules": [{"column": "website", "test": "contains", "value": "acme", "points": 10}]}, "explanation": "10 for Acme."}`, nil
	}

	start := time.Now()
	got := e.call(c, "suggest_formula", map[string]any{"table": "leads", "description": "score acme leads"})
	testutil.Within(t, "suggest_formula over MCP, not counting the model", time.Since(start), 100*time.Millisecond)
	// The formula comes back as add_column takes it: columns by name.
	expectMatch(t, "suggestion", got, map[string]any{
		"formula":     map[string]any{"op": "score", "rules": []any{map[string]any{"column": "Website", "test": "contains", "value": "acme", "points": 10.0}}},
		"explanation": "10 for Acme.",
		"preview":     []any{map[string]any{"value": "10"}, map[string]any{"value": "0"}},
		"tries":       1,
	})
	if p := got["preview"].([]any)[0].(map[string]any); p["row"] == "" || p["row"] == nil {
		t.Fatal("no row id in the preview:", p)
	}
	added := e.call(c, "add_column", map[string]any{"table": "Leads", "name": "Acme score", "type": "formula", "formula": got["formula"]})
	expectMatch(t, "added", added, map[string]any{"name": "Acme score"})

	// Rewriting the formula of a column: that column isn't offered to Claude.
	e.call(c, "suggest_formula", map[string]any{"table": "Leads", "description": "score acme leads", "column": "Acme score"})
	if last := e.prompts[len(e.prompts)-1]; strings.Contains(last, `"Acme score"`) {
		t.Fatalf("the column being rewritten was offered:\n%s", last)
	}

	e.aiReply = func(ResearchRequest) (string, error) { return "I can't.", nil }
	mustMatch(t, "no formula", e.fail(c, "suggest_formula", map[string]any{"table": "Leads", "description": "the weather"}), `Couldn't turn that into a formula`)
	mustMatch(t, "no description", e.fail(c, "suggest_formula", map[string]any{"table": "Leads", "description": " "}), `describe the formula`)
	mustMatch(t, "no column", e.fail(c, "suggest_formula", map[string]any{"table": "Leads", "description": "x", "column": "Nope"}), `Nope`)
}

func TestGoogleSheetsOverMCP(t *testing.T) {
	g := gsheetsfake.New(t)
	env := map[string]string{"DUST_GOOGLE_SHEETS_URL": g.SheetsURL(), "DUST_GOOGLE_DOCS_URL": g.DocsURL()}
	link := "https://docs.google.com/spreadsheets/d/sheet123/edit#gid=1"

	t.Run("imports without a key, and says what's needed to export", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{env: env})
		c := e.connect("", "")
		start := time.Now()
		got := e.call(c, "import_google_sheet", map[string]any{"url": link, "name": "From the sheet"})
		testutil.Within(t, "import_google_sheet from a local fake", time.Since(start), testutil.ColdCall)
		expectMatch(t, "imported", got, map[string]any{"table": "From the sheet", "rows": 2, "columns": []any{"Name", "Email"}})
		if got["table_id"] == "" {
			t.Fatal(got)
		}
		mustMatch(t, "no key", e.fail(c, "export_to_google_sheet", map[string]any{"table": "From the sheet", "url": link}), `needs a Google service account`)
		mustMatch(t, "bad link", e.fail(c, "import_google_sheet", map[string]any{"url": "https://example.com/x"}), `paste the Google Sheet's link`)
	})

	t.Run("with a service account: exports into a tab, then again to the same place", func(t *testing.T) {
		withKey := map[string]string{"DUST_GOOGLE_SERVICE_ACCOUNT": g.KeyJSON()}
		for k, v := range env {
			withKey[k] = v
		}
		e := newMCPEnv(t, mcpOpts{env: withKey})
		c := e.connect("", "")
		e.call(c, "create_table", map[string]any{"name": "Scored", "columns": []string{"Name", "Score"}})
		e.call(c, "write_rows", map[string]any{"table": "Scored", "rows": []any{map[string]any{"Name": "Ada", "Score": "50"}}})
		start := time.Now()
		got := e.call(c, "export_to_google_sheet", map[string]any{"table": "Scored", "url": link, "tab": "Scored leads"})
		testutil.Within(t, "export_to_google_sheet to a local fake", time.Since(start), testutil.ColdCall)
		expectMatch(t, "exported", got, map[string]any{"tab": "Scored leads", "rows": 1, "created": true, "shared_with": gsheetsfake.Email})
		if tab := g.Tab("Scored leads"); len(tab) != 2 || tab[1][1] != "50" {
			t.Fatal(tab)
		}
		expectMatch(t, "again", e.call(c, "export_to_google_sheet", map[string]any{"table": "Scored"}), map[string]any{"tab": "Scored leads", "created": false})
		expectMatch(t, "a tab by name", e.call(c, "import_google_sheet", map[string]any{"url": link, "tab": "scored leads"}), map[string]any{"table": "Scored leads", "rows": 1})
	})
}
