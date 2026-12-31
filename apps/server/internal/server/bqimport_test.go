package server

// Import from BigQuery: one read-only GoogleSQL query, run with the Google service account, into a
// new table.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const bqAccounts = "SELECT name, domain FROM `sales.accounts`"

func newBQImportEnv(t *testing.T) (*appEnv, *gsheetsfake.Google) {
	g := gsheetsfake.New(t)
	g.BQResults = map[string]*gsheetsfake.BQResult{bqAccounts: {
		Fields: []gsheetsfake.BQField{{Name: "name", Type: "STRING"}, {Name: "domain", Type: "STRING"}},
		Rows:   [][]any{{"Acme", "acme.example"}, {"Globex", nil}, {"Initech", "initech.example"}},
	}}
	e := newAppEnv(t, "", map[string]string{"DUST_BIGQUERY_URL": g.BigQueryURL(), "DUST_GOOGLE_SERVICE_ACCOUNT": g.KeyJSON()})
	return e, g
}

func TestBigQueryImport(t *testing.T) {
	t.Run("without a Google key it says how to add one", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		start := time.Now()
		res := e.call("POST", "/tables/import/bigquery", map[string]any{"query": bqAccounts})
		testutil.Within(t, "refusing an import with no key", time.Since(start), 50*time.Millisecond)
		if res.status != 400 || !strings.Contains(res.text, NoGoogleKeyMessage) {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("a query's rows become a new table; a write makes nothing", func(t *testing.T) {
		e, g := newBQImportEnv(t)
		start := time.Now()
		res := e.call("POST", "/tables/import/bigquery", map[string]any{"query": bqAccounts, "name": "Accounts"})
		testutil.Within(t, "importing 3 rows from BigQuery", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "table", res.obj(), map[string]any{"name": "Accounts", "rowCount": 3.0})
		if got := fmt.Sprint(path(e.rows(res.obj()["id"].(string)), 2, "cells")); !strings.Contains(got, "initech.example") {
			t.Fatal(got)
		}
		res = e.call("POST", "/tables/import/bigquery", map[string]any{"query": bqAccounts})
		expectMatch(t, "default name", res.obj(), map[string]any{"name": "BigQuery import"})

		before := len(must(e.store.ListTables()))
		res = e.call("POST", "/tables/import/bigquery", map[string]any{"query": "DELETE FROM `sales.accounts` WHERE true"})
		if res.status != 400 || !strings.Contains(res.text, "an import only reads") {
			t.Fatal(res.status, res.text)
		}
		if after := len(must(e.store.ListTables())); after != before {
			t.Fatal("a table was made")
		}
		g.Mu.Lock()
		g.BQDenied = true
		g.Mu.Unlock()
		if res := e.call("POST", "/tables/import/bigquery", map[string]any{"query": bqAccounts}); res.status != 502 || !strings.Contains(res.text, "BigQuery Data Viewer") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("over MCP", func(t *testing.T) {
		g := gsheetsfake.New(t)
		g.BQResults = map[string]*gsheetsfake.BQResult{bqAccounts: {
			Fields: []gsheetsfake.BQField{{Name: "name", Type: "STRING"}, {Name: "domain", Type: "STRING"}},
			Rows:   [][]any{{"Acme", "acme.example"}},
		}}
		e := newMCPEnv(t, mcpOpts{env: map[string]string{"DUST_BIGQUERY_URL": g.BigQueryURL(), "DUST_GOOGLE_SERVICE_ACCOUNT": g.KeyJSON()}})
		c := e.connect("", "")
		start := time.Now()
		got := e.call(c, "import_from_bigquery", map[string]any{"query": bqAccounts, "name": "From BigQuery"})
		testutil.Within(t, "import_from_bigquery", time.Since(start), testutil.ColdCall)
		expectMatch(t, "imported", got, map[string]any{"table": "From BigQuery", "rows": 1, "columns": []any{"name", "domain"}})
		mustMatch(t, "a write", e.fail(c, "import_from_bigquery", map[string]any{"query": "DROP TABLE `sales.accounts`"}), `an import only reads`)
	})
}
