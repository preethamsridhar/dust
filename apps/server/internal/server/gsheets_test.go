package server

// Google Sheets: import a tab as a table, and write a table into a tab.

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const sheetLink = "https://docs.google.com/spreadsheets/d/sheet123/edit#gid=1"

func newSheetsEnv(t *testing.T) (*appEnv, *gsheetsfake.Google) {
	g := gsheetsfake.New(t)
	e := newAppEnv(t, "", map[string]string{"DUST_GOOGLE_SHEETS_URL": g.SheetsURL(), "DUST_GOOGLE_DOCS_URL": g.DocsURL()})
	return e, g
}

func TestGoogleSheets(t *testing.T) {
	t.Run("imports a sheet shared with anyone with the link, with no key", func(t *testing.T) {
		e, _ := newSheetsEnv(t)
		start := time.Now()
		res := e.call("POST", "/tables/import/sheets", map[string]any{"url": sheetLink})
		testutil.Within(t, "importing a small sheet from a local fake", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "table", res.obj(), map[string]any{"name": "Google Sheet", "rowCount": 2.0})
		tb := e.call("GET", "/tables/"+res.obj()["id"].(string), nil).obj()
		cols := tb["columns"].([]any)
		if len(cols) != 2 || cols[0].(map[string]any)["name"] != "Name" || cols[1].(map[string]any)["name"] != "Email" {
			t.Fatal(cols)
		}
		// Another tab by its link, and a name of one's own.
		res = e.call("POST", "/tables/import/sheets", map[string]any{"url": strings.Replace(sheetLink, "gid=1", "gid=2", 1), "name": "My notes"})
		expectMatch(t, "named", res.obj(), map[string]any{"name": "My notes", "rowCount": 1.0})
	})

	t.Run("a service account key is checked when saved, and then reads tabs by name", func(t *testing.T) {
		e, g := newSheetsEnv(t)
		bad := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"google": `{"type":"authorized_user"}`}})
		if bad.status != 400 || !strings.Contains(bad.text, "service account key is the JSON file") {
			t.Fatal(bad.status, bad.text)
		}
		if res := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"google": g.KeyJSON()}}); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "settings", e.call("GET", "/settings", nil).obj(), map[string]any{"google": map[string]any{"source": "settings", "email": gsheetsfake.Email}})
		if strings.Contains(e.call("GET", "/settings", nil).text, "PRIVATE KEY") {
			t.Fatal("the key is shown")
		}
		g.Mu.Lock()
		g.Public = false
		g.Mu.Unlock()
		res := e.call("POST", "/tables/import/sheets", map[string]any{"url": sheetLink, "tab": "notes"})
		expectMatch(t, "tab by name", res.obj(), map[string]any{"name": "Notes", "rowCount": 1.0})
	})

	t.Run("writes a table into a tab, remembers where, and writes there again", func(t *testing.T) {
		e, g := newSheetsEnv(t)
		e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"google": g.KeyJSON()}})
		tb := e.importCSV("Leads export", "Name,Note\nAda,=1+1\nGrace,\n")
		expectMatch(t, "before", e.call("GET", "/tables/"+tb.id+"/sheets", nil).obj(), map[string]any{"configured": true, "email": gsheetsfake.Email, "defaultTab": "Leads export", "last": nil})

		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/sheets/export", map[string]any{"url": sheetLink})
		testutil.Within(t, "writing a small table to a local fake", time.Since(start), testutil.ColdCall)
		expectMatch(t, "export", res.obj(), map[string]any{"tab": "Leads export", "rows": 2.0, "created": true})
		if got := g.Tab("Leads export"); len(got) != 3 || got[1][1] != "=1+1" || got[2][1] != "" {
			t.Fatal(got)
		}
		expectMatch(t, "remembered", e.call("GET", "/tables/"+tb.id+"/sheets", nil).obj(), map[string]any{"last": map[string]any{"url": sheetLink, "tab": "Leads export", "rows": 2.0}})
		res = e.call("POST", "/tables/"+tb.id+"/sheets/export", map[string]any{})
		expectMatch(t, "again", res.obj(), map[string]any{"tab": "Leads export", "created": false})
	})

	t.Run("says what's wrong in words", func(t *testing.T) {
		e, g := newSheetsEnv(t)
		tb := e.importCSV("T", "A\n1\n")
		for _, c := range []struct {
			method, path string
			body         map[string]any
			status       int
			want         string
		}{
			{"POST", "/tables/import/sheets", map[string]any{"url": "https://example.com/x"}, 400, "paste the Google Sheet's link"},
			{"POST", "/tables/import/sheets", map[string]any{"url": "https://docs.google.com/spreadsheets/d/other/edit"}, 502, "no Google Sheet at that link"},
			{"POST", "/tables/" + tb.id + "/sheets/export", map[string]any{"url": sheetLink}, 400, "needs a Google service account"},
			{"POST", "/tables/" + tb.id + "/sheets/export", map[string]any{}, 400, "paste the Google Sheet's link"},
		} {
			if res := e.call(c.method, c.path, c.body); res.status != c.status || !strings.Contains(res.text, c.want) {
				t.Fatal(c.path, c.body, res.status, res.text)
			}
		}
		g.Mu.Lock()
		g.Public = false
		g.Mu.Unlock()
		if res := e.call("POST", "/tables/import/sheets", map[string]any{"url": sheetLink}); res.status != 502 || !strings.Contains(res.text, "isn't shared with anyone with the link") {
			t.Fatal(res.status, res.text)
		}
		e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"google": g.KeyJSON()}})
		g.Mu.Lock()
		g.Shared = false
		g.Mu.Unlock()
		if res := e.call("POST", "/tables/"+tb.id+"/sheets/export", map[string]any{"url": sheetLink}); res.status != 502 || !strings.Contains(res.text, "share the sheet with "+gsheetsfake.Email) {
			t.Fatal(res.status, res.text)
		}
	})
}

func TestGoogleSheetsReviewFixes(t *testing.T) {
	t.Run("data past the last header is kept, as a CSV import keeps it", func(t *testing.T) {
		e, g := newSheetsEnv(t)
		e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"google": g.KeyJSON()}})
		g.Mu.Lock()
		g.AddTab("Wide", [][]string{{"Name", "Email"}, {"Ada", "ada@acme.example", "a note"}})
		g.Mu.Unlock()
		res := e.call("POST", "/tables/import/sheets", map[string]any{"url": sheetLink, "tab": "Wide"})
		cols := e.call("GET", "/tables/"+res.obj()["id"].(string), nil).obj()["columns"].([]any)
		if len(cols) != 3 || cols[2].(map[string]any)["name"] != "Column 3" {
			t.Fatal(cols)
		}
	})

	t.Run("a cell too big for Google is the user's to fix: 400, and nothing is sent", func(t *testing.T) {
		e, g := newSheetsEnv(t)
		e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"google": g.KeyJSON()}})
		tb := e.importCSV("Big", "Name,Note\nAda,"+strings.Repeat("x", 50_001)+"\n")
		res := e.call("POST", "/tables/"+tb.id+"/sheets/export", map[string]any{"url": sheetLink})
		if res.status != 400 || !strings.Contains(res.text, "over Google Sheets' limit") {
			t.Fatal(res.status, res.text)
		}
	})
}
