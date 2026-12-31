package server

// Import from Databricks: one query, compiled first so only a query runs, into a new table that can
// be refreshed.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/dbxexport/dbxfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const dbxAccounts = "SELECT name, domain FROM main.sales.accounts"

func TestDatabricksImport(t *testing.T) {
	s := func(v string) *string { return &v }
	t.Run("without a connection it says how to add one", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		start := time.Now()
		res := e.call("POST", "/tables/import/databricks", map[string]any{"query": dbxAccounts})
		testutil.Within(t, "refusing an import with no connection", time.Since(start), 50*time.Millisecond)
		if res.status != 400 || !strings.Contains(res.text, NoDatabricksMessage) {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("a query's rows become a new table that refreshes; a write never runs", func(t *testing.T) {
		f := dbxfake.New(t)
		f.Results[dbxAccounts] = &dbxfake.QueryResult{Columns: []dbxfake.Column{{Name: "name", Type: "STRING"}, {Name: "domain", Type: "STRING"}},
			Rows: [][]*string{{s("Acme"), s("acme.example")}, {s("Globex"), nil}}}
		e := newAppEnv(t, "", map[string]string{"DUST_DATABRICKS_API_URL": f.URL(), "DUST_DATABRICKS_URL": f.ConnURL("main"), "DUST_DATABRICKS_TOKEN": dbxfake.Token})
		start := time.Now()
		res := e.call("POST", "/tables/import/databricks", map[string]any{"query": dbxAccounts, "name": "Accounts"})
		testutil.Within(t, "importing 2 rows from Databricks", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		id := res.obj()["id"].(string)
		expectMatch(t, "table", res.obj(), map[string]any{"name": "Accounts", "rowCount": 2.0})
		expectMatch(t, "default name", e.call("POST", "/tables/import/databricks", map[string]any{"query": dbxAccounts}).obj(), map[string]any{"name": "Databricks import"})

		// The warehouse gains a row: refreshing adds it, matched on the name column.
		f.Mu.Lock()
		f.Results[dbxAccounts].Rows = append(f.Results[dbxAccounts].Rows, []*string{s("Initech"), s("initech.example")})
		f.Mu.Unlock()
		start = time.Now()
		ref := e.call("POST", "/tables/"+id+"/refresh/run", map[string]any{})
		testutil.Within(t, "refreshing a Databricks import", time.Since(start), testutil.ColdCall)
		if ref.status >= 300 {
			t.Fatal(ref.status, ref.text)
		}
		if got := fmt.Sprint(e.rows(id)); !strings.Contains(got, "initech.example") {
			t.Fatal(got)
		}

		n := len(f.Statements)
		res = e.call("POST", "/tables/import/databricks", map[string]any{"query": "DROP TABLE main.sales.accounts"})
		if res.status != 400 || !strings.Contains(res.text, "an import only reads") || len(f.Statements) != n {
			t.Fatal(res.status, res.text, f.Statements[n:])
		}
	})
}
