package server

// Refresh a warehouse import: the table remembers its query, and running it again adds the new rows
// and updates the changed ones, matched on a key column; on demand or on a schedule.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func importAccounts(t *testing.T, e *appEnv) string {
	t.Helper()
	res := e.call("POST", "/tables/import/bigquery", map[string]any{"query": bqAccounts, "name": "Accounts"})
	if res.status != 201 {
		t.Fatal(res.status, res.text)
	}
	return res.obj()["id"].(string)
}

// cellsByName is each row's cells by column name.
func cellsByName(t *testing.T, e *appEnv, id string) []map[string]string {
	t.Helper()
	names := map[string]string{}
	for _, c := range e.call("GET", "/tables/"+id, nil).obj()["columns"].([]any) {
		names[path(c, "id").(string)] = path(c, "name").(string)
	}
	var out []map[string]string
	for _, r := range e.rows(id) {
		row := map[string]string{}
		for colID, cell := range path(r, "cells").(map[string]any) {
			if v, ok := path(cell, "value").(string); ok {
				row[names[colID]] = v
			}
		}
		out = append(out, row)
	}
	return out
}

func TestWarehouseRefresh(t *testing.T) {
	t.Run("an import remembers its query and the column that tells rows apart", func(t *testing.T) {
		e, _ := newBQImportEnv(t)
		id := importAccounts(t, e)
		start := time.Now()
		res := e.call("GET", "/tables/"+id+"/refresh", nil)
		testutil.Within(t, "reading a table's refresh", time.Since(start), 50*time.Millisecond)
		expectMatch(t, "refresh", res.obj(), map[string]any{"source": "bigquery", "query": bqAccounts, "key": "name", "every": ""})
		csv := e.call("POST", "/tables/import?name=Leads", leadsCSV).obj()["id"].(string)
		if res := e.call("GET", "/tables/"+csv+"/refresh", nil); res.status != 404 || !strings.Contains(res.text, "wasn't imported from a warehouse") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("refreshing adds new rows and updates changed ones; it keeps the rest and never clears a cell", func(t *testing.T) {
		e, g := newBQImportEnv(t)
		id := importAccounts(t, e)
		g.BQResults[bqAccounts] = &gsheetsfake.BQResult{
			Fields: []gsheetsfake.BQField{{Name: "name", Type: "STRING"}, {Name: "domain", Type: "STRING"}, {Name: "employees", Type: "INTEGER"}},
			Rows:   [][]any{{"Acme", nil, "120"}, {"Globex", "globex.example", nil}, {"Hooli", "hooli.example", "2500"}},
		}
		start := time.Now()
		res := e.call("POST", "/tables/"+id+"/refresh/run", nil)
		testutil.Within(t, "refreshing 3 rows from BigQuery", time.Since(start), testutil.ColdCall)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "run", path(res.json, "last"), map[string]any{"status": "done", "added": 1.0, "updated": 2.0, "gone": 1.0, "trigger": "now",
			"summary": "1 new and 2 changed rows from BigQuery. 1 row is no longer in the query: it stays in the table."})
		got := fmt.Sprint(cellsByName(t, e, id))
		for _, want := range []string{"map[domain:acme.example employees:120 name:Acme]", "map[domain:globex.example name:Globex]", "map[domain:initech.example name:Initech]", "map[domain:hooli.example employees:2500 name:Hooli]"} {
			if !strings.Contains(got, want) {
				t.Fatal(want, "not in", got)
			}
		}
		res = e.call("POST", "/tables/"+id+"/refresh/run", nil)
		expectMatch(t, "again", path(res.json, "last"), map[string]any{"added": 0.0, "updated": 0.0, "summary": "Nothing new or changed in BigQuery. 1 row is no longer in the query: it stays in the table."})
	})

	t.Run("the key and the schedule can be changed; a due refresh runs on its own", func(t *testing.T) {
		e, _ := newBQImportEnv(t)
		id := importAccounts(t, e)
		for body, want := range map[string]string{
			`{"key": "nope"}`:       "400 no column named nope",
			`{"every": "minutely"}`: "400 every is hourly, daily, weekly or empty",
		} {
			var b map[string]any
			_ = json.Unmarshal([]byte(body), &b)
			res := e.call("PUT", "/tables/"+id+"/refresh", b)
			if got := fmt.Sprint(res.status, " ", res.obj()["error"]); !strings.HasPrefix(got, want) {
				t.Errorf("%s: %s", body, got)
			}
		}
		res := e.call("PUT", "/tables/"+id+"/refresh", map[string]any{"key": "Domain", "every": "hourly"})
		expectMatch(t, "saved", res.obj(), map[string]any{"key": "domain", "every": "hourly", "nextRunAt": e.clock().Add(time.Hour).Format(time.RFC3339)})
		if ran := e.refresher.Tick(); len(ran) != 0 {
			t.Fatal("ran early", ran)
		}
		e.advance(61 * time.Minute)
		start := time.Now()
		if ran := e.refresher.Tick(); len(ran) != 1 || ran[0] != id {
			t.Fatal(ran)
		}
		e.refresher.Wait()
		testutil.Within(t, "a scheduled refresh", time.Since(start), testutil.ColdCall)
		expectMatch(t, "ran", path(e.call("GET", "/tables/"+id+"/refresh", nil).json, "last"), map[string]any{"status": "done", "trigger": "schedule"})
		res = e.call("PUT", "/tables/"+id+"/refresh", map[string]any{"every": ""})
		expectMatch(t, "off", res.obj(), map[string]any{"every": "", "nextRunAt": ""})
	})

	t.Run("without a key column it asks for one; a failed query is recorded", func(t *testing.T) {
		e, g := newBQImportEnv(t)
		g.BQResults[bqAccounts] = &gsheetsfake.BQResult{Fields: []gsheetsfake.BQField{{Name: "name", Type: "STRING"}}, Rows: [][]any{{"Acme"}, {"Acme"}}}
		id := importAccounts(t, e)
		expectMatch(t, "no key", e.call("GET", "/tables/"+id+"/refresh", nil).obj(), map[string]any{"key": ""})
		if res := e.call("POST", "/tables/"+id+"/refresh/run", nil); res.status != 400 || !strings.Contains(res.text, "Pick the column that tells rows apart") {
			t.Fatal(res.status, res.text)
		}
		e.call("PUT", "/tables/"+id+"/refresh", map[string]any{"key": "name"})
		delete(g.BQResults, bqAccounts)
		res := e.call("POST", "/tables/"+id+"/refresh/run", nil)
		expectMatch(t, "failed", path(res.json, "last"), map[string]any{"status": "failed"})
		if s := path(res.json, "last", "summary").(string); !strings.HasPrefix(s, "The refresh from BigQuery failed: ") {
			t.Fatal(s)
		}
	})

	t.Run("over MCP", func(t *testing.T) {
		g := gsheetsfake.New(t)
		g.BQResults = map[string]*gsheetsfake.BQResult{bqAccounts: {Fields: []gsheetsfake.BQField{{Name: "name", Type: "STRING"}}, Rows: [][]any{{"Acme"}, {"Globex"}}}}
		e := newMCPEnv(t, mcpOpts{env: map[string]string{"DUST_BIGQUERY_URL": g.BigQueryURL(), "DUST_GOOGLE_SERVICE_ACCOUNT": g.KeyJSON()}})
		c := e.connect("", "")
		e.call(c, "import_from_bigquery", map[string]any{"query": bqAccounts, "name": "Accounts"})
		g.BQResults[bqAccounts].Rows = append(g.BQResults[bqAccounts].Rows, []any{"Hooli"})
		start := time.Now()
		got := e.call(c, "refresh_import", map[string]any{"table": "Accounts"})
		testutil.Within(t, "refresh_import", time.Since(start), testutil.ColdCall)
		expectMatch(t, "refreshed", got, map[string]any{"status": "done", "added": 1, "updated": 0, "summary": "1 new row from BigQuery."})
		mustMatch(t, "not an import", e.fail(c, "refresh_import", map[string]any{"table": "Nope"}), `Nope`)
	})
}
