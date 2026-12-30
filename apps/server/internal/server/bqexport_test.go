package server

// Export a table to BigQuery with the Google service account key from Settings: the dataset and
// table default to dust.<table name>, the last target is remembered, and a second export mirrors
// edits and deletions.

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestBigQueryExport(t *testing.T) {
	t.Run("without a Google key it says how to add one", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		start := time.Now()
		info := e.call("GET", "/tables/"+tb.id+"/export/bigquery", nil)
		testutil.Within(t, "reading the BigQuery export settings", time.Since(start), 50*time.Millisecond)
		expectMatch(t, "not configured", info.obj(), map[string]any{"configured": false, "defaultDataset": "dust", "defaultTable": "leads", "last": nil})
		if res := e.call("POST", "/tables/"+tb.id+"/export/bigquery", map[string]any{}); res.status != 400 || !strings.Contains(res.text, "No Google service account key: add one in Settings") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("exports, remembers where, mirrors edits and deletions, and checks names", func(t *testing.T) {
		g := gsheetsfake.New(t)
		e := newAppEnv(t, "", map[string]string{"DUST_BIGQUERY_URL": g.BigQueryURL()})
		if res := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"google": g.KeyJSON()}}); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		tb := e.importTable()
		expectMatch(t, "configured", e.call("GET", "/tables/"+tb.id+"/export/bigquery", nil).obj(),
			map[string]any{"configured": true, "email": gsheetsfake.Email, "project": gsheetsfake.Project})

		if res := e.call("POST", "/tables/"+tb.id+"/export/bigquery", map[string]any{"dataset": "has-dash"}); res.status != 400 || !strings.Contains(res.text, "dataset name is letters, digits and _ only") {
			t.Fatal(res.status, res.text)
		}

		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/export/bigquery", map[string]any{"dataset": "sales"})
		testutil.Within(t, "exporting a small table to a local fake BigQuery", time.Since(start), testutil.ColdCall)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "first", res.obj(), map[string]any{"name": "proj-123.sales.leads", "rows": 3.0, "inserted": 3.0, "columns": []any{"first_name", "last_name", "website"}})
		expectMatch(t, "last", e.call("GET", "/tables/"+tb.id+"/export/bigquery", nil).obj()["last"],
			map[string]any{"project": gsheetsfake.Project, "dataset": "sales", "table": "leads", "rows": 3.0})

		rows := e.call("GET", "/tables/"+tb.id, nil).obj()["rows"].([]any)
		if r := e.call("DELETE", "/tables/"+tb.id+"/rows", map[string]any{"ids": []any{path(rows[0], "id")}}); r.status >= 300 {
			t.Fatal(r.status, r.text)
		}
		// No body: the last target again.
		res = e.call("POST", "/tables/"+tb.id+"/export/bigquery", nil)
		expectMatch(t, "second", res.obj(), map[string]any{"name": "proj-123.sales.leads", "updated": 2.0, "deleted": 1.0, "inserted": 0.0})
		g.Mu.Lock()
		n := len(g.BQTables["sales.leads"].Rows)
		g.Mu.Unlock()
		if n != 2 {
			t.Fatal(n)
		}

		g.Mu.Lock()
		g.BQDenied = true
		g.Mu.Unlock()
		if res := e.call("POST", "/tables/"+tb.id+"/export/bigquery", nil); res.status != 502 || !strings.Contains(res.text, "BigQuery Data Editor and BigQuery Job User roles") {
			t.Fatal(res.status, res.text)
		}
	})
}
