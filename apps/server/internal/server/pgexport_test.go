package server

// Export a table to Postgres: the connection from Settings (or DUST_POSTGRES_URL), the table
// mirrored into one Postgres table, and the last target remembered per table.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestPostgresExportSettings(t *testing.T) {
	t.Run("without a connection it says how to add one, and names are checked before connecting", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		start := time.Now()
		info := e.call("GET", "/tables/"+tb.id+"/export/postgres", nil)
		testutil.Within(t, "reading the export settings", time.Since(start), 50*time.Millisecond)
		expectMatch(t, "not configured", info.obj(), map[string]any{"configured": false, "defaultTable": "leads", "last": nil})
		if res := e.call("POST", "/tables/"+tb.id+"/export/postgres", map[string]any{}); res.status != 400 || !strings.Contains(res.text, "No Postgres connection: add one in Settings or set DUST_POSTGRES_URL") {
			t.Fatal(res.status, res.text)
		}
		e2 := newAppEnv(t, "", map[string]string{"DUST_POSTGRES_URL": "postgres://dust:s3cret@db.example:5432/crm"})
		tb2 := e2.importTable()
		for body, want := range map[string]string{
			`{"table":"Leads"}`:              "table name must be lowercase letters",
			`{"table":"leads","schema":"1"}`: "schema name must be lowercase letters",
		} {
			res := e2.call("POST", "/tables/"+tb2.id+"/export/postgres", json.RawMessage(body))
			if res.status != 400 || !strings.Contains(res.text, want) {
				t.Fatal(body, res.status, res.text)
			}
		}
	})

	t.Run("a connection saved in Settings is checked, wins over the environment, and its password never comes back", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"DUST_POSTGRES_URL": "postgres://envuser:envpass@env.example:5432/a"})
		if res := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"postgres": "not a url"}}); res.status != 400 || !strings.Contains(res.text, "the Postgres connection URL is not valid") {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"postgres": "postgres://dust:s3cret@db.example:6543/crm"}}); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		meta := e.call("GET", "/meta", nil)
		if strings.Contains(meta.text, "s3cret") || strings.Contains(meta.text, "envpass") {
			t.Fatal("a password in /meta:", meta.text)
		}
		expectMatch(t, "postgres in meta", meta.obj()["postgres"], map[string]any{"source": "settings", "target": "dust@db.example:6543/crm"})
		tb := e.importTable()
		expectMatch(t, "configured", e.call("GET", "/tables/"+tb.id+"/export/postgres", nil).obj(), map[string]any{"configured": true, "target": "dust@db.example:6543/crm"})
	})
}

func TestPostgresExport(t *testing.T) {
	url := os.Getenv("DUST_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("DUST_TEST_POSTGRES_URL is not set")
	}
	t.Run("exports a table, remembers where, and a second export mirrors edits and deletions", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"DUST_POSTGRES_URL": url})
		tb := e.importTable()
		conn, err := pgx.Connect(context.Background(), url)
		if err != nil {
			t.Fatal(err)
		}
		sc := fmt.Sprintf("dust_api_%d", time.Now().UnixNano())
		t.Cleanup(func() {
			_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+sc+" CASCADE")
			conn.Close(context.Background())
		})

		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/export/postgres", map[string]any{"schema": sc})
		testutil.Within(t, "exporting a 3-row table over the API", time.Since(start), time.Second)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "first export", res.obj(), map[string]any{"name": sc + ".leads", "rows": 3, "inserted": 3, "updated": 0, "deleted": 0, "columns": []any{"first_name", "last_name", "website"}})
		var n int
		if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM "+sc+".leads WHERE website = 'beta.dev' AND last_name IS NULL").Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		expectMatch(t, "remembered", e.call("GET", "/tables/"+tb.id+"/export/postgres", nil).obj(), map[string]any{
			"configured": true, "last": map[string]any{"schema": sc, "table": "leads", "rows": 3, "at": anyString},
		})

		// Edit one row and delete another, then export again to the remembered place.
		rows := e.rows(tb.id)
		first, second := path(rows, 0, "id").(string), path(rows, 1, "id").(string)
		if res := e.call("PATCH", "/tables/"+tb.id+"/rows/"+first, map[string]any{"columnId": tb.col("First name"), "value": "Augusta"}); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("DELETE", "/tables/"+tb.id+"/rows", map[string]any{"ids": []string{second}}); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
		res = e.call("POST", "/tables/"+tb.id+"/export/postgres", map[string]any{})
		expectMatch(t, "second export", res.obj(), map[string]any{"name": sc + ".leads", "rows": 2, "inserted": 0, "updated": 2, "deleted": 1})
		var name string
		if err := conn.QueryRow(context.Background(), "SELECT first_name FROM "+sc+".leads WHERE dust_row_id = $1", first).Scan(&name); err != nil || name != "Augusta" {
			t.Fatal(name, err)
		}
	})
}
