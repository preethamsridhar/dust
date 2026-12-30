package main

// The formula helper and Google Sheets from the command line, against a stand-in Claude and a
// stand-in Google: no paid API is called.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// fakeClaude answers every message with reply.
func fakeClaude(t *testing.T, reply string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_fake", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
			"content": []any{map[string]any{"type": "text", "text": reply}}, "stop_reason": "end_turn", "usage": map[string]any{"input_tokens": 1, "output_tokens": 1}})
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
}

func TestCLIFormula(t *testing.T) {
	fakeClaude(t, `{"formula": {"op": "template", "template": "{{first name}} {{Last name}}"}, "explanation": "The first and last name, with a space between."}`)
	env, url := serveDust(t, map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"})
	id := strings.TrimSpace(dust(env, leadsCSV, "import", "-", "--name", "Leads").out)

	r := dust(env, "", "formula", "leads", "their full name")
	testutil.Within(t, "dust formula, not counting the model", r.took, 500*time.Millisecond)
	want := "The first and last name, with a space between.\n" +
		"Formula: {{first name}} {{Last name}}\n" +
		"First rows: Ada Lovelace · Grace Hopper · Alan Turing\n" +
		"Add it with --add <column name>.\n"
	if r.code != 0 || r.out != want {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}

	r = dust(env, "", "formula", "Leads", "their full name", "--add", "Full name")
	if r.code != 0 || !strings.HasSuffix(r.out, "Added Full name to Leads.\n") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	snap := apiJSON(t, "GET", url+"/api/tables/"+id, nil)
	if columnID(snap, "Full name") == "" {
		t.Fatal("no Full name column")
	}
	// Rewriting a formula column's formula.
	if r := dust(env, "", "formula", "Leads", "their full name", "--column", "full name"); r.code != 0 {
		t.Fatal(r.code, r.err)
	}
	if r := dust(env, "", "formula", "Leads", "x", "--column", "Company"); r.code != 1 || !strings.Contains(r.err, "Company isn't a formula column") {
		t.Fatal(r.code, r.err)
	}
	if r := dust(env, "", "formula", "Leads"); r.code != 2 || !strings.Contains(r.err, `usage: dust formula <table> "<description>"`) {
		t.Fatal(r.code, r.err)
	}
}

func TestCLIGoogleSheets(t *testing.T) {
	g := gsheetsfake.New(t)
	link := "https://docs.google.com/spreadsheets/d/sheet123/edit#gid=1"
	env, _ := serveDust(t, map[string]string{"DUST_GOOGLE_SHEETS_URL": g.SheetsURL(), "DUST_GOOGLE_DOCS_URL": g.DocsURL(), "DUST_GOOGLE_SERVICE_ACCOUNT": g.KeyJSON()})

	r := dust(env, "", "import-sheet", link, "--name", "From the sheet")
	testutil.Within(t, "dust import-sheet from a local fake", r.took, 500*time.Millisecond)
	if r.code != 0 || !strings.HasPrefix(r.out, "tbl_") || strings.TrimSpace(r.err) != "Imported 2 rows into From the sheet." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if r := dust(env, "", "import-sheet", link, "--tab", "notes"); r.code != 0 || !strings.Contains(r.err, "into Notes.") {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}

	r = dust(env, "", "export-sheet", "From the sheet", "--url", link, "--tab", "Copy")
	testutil.Within(t, "dust export-sheet to a local fake", r.took, 500*time.Millisecond)
	if r.code != 0 || strings.TrimSpace(r.out) != "From the sheet: wrote 2 rows to a new tab, Copy." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if len(g.Tab("Copy")) != 3 {
		t.Fatal(g.Tab("Copy"))
	}
	// Again: the same sheet and tab, replaced.
	if r := dust(env, "", "export-sheet", "From the sheet"); r.code != 0 || strings.TrimSpace(r.out) != "From the sheet: wrote 2 rows to Copy, replacing what it held." {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	if r := dust(env, "", "import-sheet", "https://example.com/x"); r.code != 1 || !strings.Contains(r.err, "paste the Google Sheet's link") {
		t.Fatal(r.code, r.err)
	}
	if r := dust(env, "", "import-sheet"); r.code != 2 || !strings.Contains(r.err, "usage: dust import-sheet <link>") {
		t.Fatal(r.code, r.err)
	}
	if r := dust(env, "", "export-sheet"); r.code != 2 || !strings.Contains(r.err, "usage: dust export-sheet <table>") {
		t.Fatal(r.code, r.err)
	}
}
