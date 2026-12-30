package server

// Import from Postgres: one read-only query from the Settings connection into a new table.

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestPostgresImport(t *testing.T) {
	t.Run("without a connection it says how to add one, before reading anything", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		start := time.Now()
		res := e.call("POST", "/tables/import/postgres", map[string]any{"query": "SELECT 1"})
		testutil.Within(t, "refusing an import with no connection", time.Since(start), 50*time.Millisecond)
		if res.status != 400 || !strings.Contains(res.text, NoPostgresMessage) {
			t.Fatal(res.status, res.text)
		}
	})

	url := os.Getenv("DUST_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("DUST_TEST_POSTGRES_URL is not set")
	}
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	sc := fmt.Sprintf("dust_import_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+sc+" CASCADE")
		conn.Close(context.Background())
	})
	if _, err := conn.Exec(context.Background(), "CREATE SCHEMA "+sc+"; CREATE TABLE "+sc+".accounts (name text, domain text, employees int, customer boolean); INSERT INTO "+sc+".accounts VALUES ('Acme', 'acme.example', 120, true), ('Globex', 'globex.example', NULL, false), ('Initech', NULL, 40, false)"); err != nil {
		t.Fatal(err)
	}

	t.Run("a query's rows become a new table, named as asked or after Postgres", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"DUST_POSTGRES_URL": url})
		start := time.Now()
		res := e.call("POST", "/tables/import/postgres", map[string]any{"query": "SELECT name AS \"Company\", domain, employees, customer FROM " + sc + ".accounts ORDER BY name", "name": "Accounts"})
		testutil.Within(t, "importing 3 rows from Postgres", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "table", res.obj(), map[string]any{"name": "Accounts", "rowCount": 3.0})
		id := res.obj()["id"].(string)
		tb := e.call("GET", "/tables/"+id, nil).obj()
		var names []string
		for _, c := range tb["columns"].([]any) {
			names = append(names, c.(map[string]any)["name"].(string))
		}
		if fmt.Sprint(names) != "[Company domain employees customer]" {
			t.Fatal(names)
		}
		rows := e.rows(id)
		if got := fmt.Sprint(path(rows, 1, "cells")); !strings.Contains(got, "Globex") || !strings.Contains(got, "false") {
			t.Fatal(got)
		}
		// No name: "Postgres import".
		res = e.call("POST", "/tables/import/postgres", map[string]any{"query": "SELECT name FROM " + sc + ".accounts WHERE employees > 100"})
		expectMatch(t, "default name", res.obj(), map[string]any{"name": "Postgres import", "rowCount": 1.0})
	})

	t.Run("a write is refused and nothing is made", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"DUST_POSTGRES_URL": url})
		before := len(must(e.store.ListTables()))
		res := e.call("POST", "/tables/import/postgres", map[string]any{"query": "DELETE FROM " + sc + ".accounts"})
		if res.status != 400 || !strings.Contains(res.text, "an import only reads") {
			t.Fatal(res.status, res.text)
		}
		if after := len(must(e.store.ListTables())); after != before {
			t.Fatal("a table was made:", before, after)
		}
		var n int
		if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM "+sc+".accounts").Scan(&n); err != nil || n != 3 {
			t.Fatal(n, err)
		}
	})

	t.Run("over MCP", func(t *testing.T) {
		e := newMCPEnv(t, mcpOpts{env: map[string]string{"DUST_POSTGRES_URL": url}})
		c := e.connect("", "")
		start := time.Now()
		got := e.call(c, "import_from_postgres", map[string]any{"query": "SELECT name, domain FROM " + sc + ".accounts", "name": "From Postgres"})
		testutil.Within(t, "import_from_postgres", time.Since(start), testutil.ColdCall)
		expectMatch(t, "imported", got, map[string]any{"table": "From Postgres", "rows": 3, "columns": []any{"name", "domain"}})
		mustMatch(t, "a write", e.fail(c, "import_from_postgres", map[string]any{"query": "DROP TABLE " + sc + ".accounts"}), `an import only reads`)
	})
}
