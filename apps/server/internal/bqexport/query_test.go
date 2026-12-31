package bqexport

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets/gsheetsfake"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestQuery(t *testing.T) {
	const accounts = "SELECT name, employees, customer, seen, tags FROM `sales.accounts`"
	g := gsheetsfake.New(t)
	rows := make([][]any, 2500)
	for i := range rows {
		rows[i] = []any{fmt.Sprintf("Acme %d", i), fmt.Sprint(i * 10), "true", "1700000000000000", []any{map[string]any{"v": "saas"}, map[string]any{"v": "b2b"}}}
	}
	rows[1] = []any{"Globex", nil, "false", nil, []any{}}
	g.BQResults = map[string]*gsheetsfake.BQResult{accounts: {
		Fields: []gsheetsfake.BQField{{Name: "name", Type: "STRING"}, {Name: "employees", Type: "INTEGER"}, {Name: "customer", Type: "BOOLEAN"}, {Name: "seen", Type: "TIMESTAMP"}, {Name: "tags", Type: "STRING", Mode: "REPEATED"}},
		Rows:   rows,
	}}
	g.BQPageSize = 1000

	t.Run("reads every page of a query, each value as text", func(t *testing.T) {
		c := client(t, g)
		type out struct {
			res pgexport.QueryResult
			err error
		}
		// The fastest of three: one slow run on a loaded machine isn't a slow query.
		o, took := testutil.Fastest(3, func() out {
			res, err := c.Query(context.Background(), "", accounts+";", 50_000)
			return out{res, err}
		})
		testutil.Within(t, "a 2,500-row query over three pages", took, testutil.ColdCall)
		res, err := o.res, o.err
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(res.Columns) != "[name employees customer seen tags]" || len(res.Rows) != 2500 {
			t.Fatal(res.Columns, len(res.Rows))
		}
		if fmt.Sprintf("%q", res.Rows[0]) != `["Acme 0" "0" "true" "2023-11-14T22:13:20Z" "saas, b2b"]` || fmt.Sprintf("%q", res.Rows[1]) != `["Globex" "" "false" "" ""]` {
			t.Fatalf("%q %q", res.Rows[0], res.Rows[1])
		}
		// Checked with a dry run first, then run as GoogleSQL.
		g.Mu.Lock()
		got := g.BQDryRuns
		g.Mu.Unlock()
		if len(got) == 0 || got[len(got)-1] != accounts {
			t.Fatal(got)
		}
	})

	t.Run("waits for a query BigQuery is still running", func(t *testing.T) {
		g.Mu.Lock()
		g.BQSlow = true
		g.Mu.Unlock()
		defer func() { g.Mu.Lock(); g.BQSlow = false; g.Mu.Unlock() }()
		start := time.Now()
		res, err := client(t, g).Query(context.Background(), "", accounts, 50_000)
		testutil.Within(t, "a query that wasn't done at first", time.Since(start), testutil.ColdCall)
		if err != nil || len(res.Rows) != 2500 {
			t.Fatal(len(res.Rows), err)
		}
	})

	t.Run("only reads: writes, scripts, bad SQL and too many rows are refused before anything runs", func(t *testing.T) {
		c := client(t, g)
		for q, want := range map[string]string{
			"": "write a query",
			"DELETE FROM `sales.accounts` WHERE true": "an import only reads",
			"CREATE TABLE `sales.x` AS SELECT 1":      "an import only reads",
			"SELECT 1; SELECT 2":                      "one statement",
			"SELECT nope FROM `sales.accounts`":       "BigQuery: Unrecognized name",
		} {
			start := time.Now()
			_, err := c.Query(context.Background(), "", q, 50_000)
			testutil.Within(t, "a refused query", time.Since(start), testutil.ColdCall)
			var bad pgexport.BadQuery
			if err == nil || !strings.Contains(err.Error(), want) || !errors.As(err, &bad) {
				t.Fatalf("%q: %v", q, err)
			}
		}
		if _, err := c.Query(context.Background(), "", accounts, 1000); err == nil || !strings.Contains(err.Error(), "more than 1000 rows") {
			t.Fatal(err)
		}
		g.Mu.Lock()
		ran := g.BQRan
		g.Mu.Unlock()
		for _, q := range ran {
			if !strings.HasPrefix(q, "SELECT name") {
				t.Fatal("ran a query it should have refused:", q)
			}
		}
	})

	t.Run("a service account without access is told which roles to ask for", func(t *testing.T) {
		g.Mu.Lock()
		g.BQDenied = true
		g.Mu.Unlock()
		defer func() { g.Mu.Lock(); g.BQDenied = false; g.Mu.Unlock() }()
		_, err := client(t, g).Query(context.Background(), "", accounts, 50_000)
		var bad pgexport.BadQuery
		if err == nil || !strings.Contains(err.Error(), "BigQuery Data Viewer and BigQuery Job User") || errors.As(err, &bad) {
			t.Fatal(err)
		}
	})
}
