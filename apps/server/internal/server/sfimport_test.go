package server

// Import from Snowflake: one query, checked to be a query and run as the connection's user, into a
// new table.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/sfexport/sffake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const sfAccounts = "SELECT NAME, DOMAIN FROM SALES.ACCOUNTS"

func sfImportFake(t *testing.T) (*sffake.Snowflake, map[string]string) {
	f := sffake.New(t)
	s := func(v string) *string { return &v }
	f.Results = map[string]*sffake.QueryResult{sfAccounts: {
		Columns: []sffake.Column{{Name: "NAME", Type: "text"}, {Name: "DOMAIN", Type: "text"}},
		Rows:    [][]*string{{s("Acme"), s("acme.example")}, {s("Globex"), nil}, {s("Initech"), s("initech.example")}},
	}}
	return f, map[string]string{"DUST_SNOWFLAKE_API_URL": f.URL(), "DUST_SNOWFLAKE_URL": f.ConnURL(), "DUST_SNOWFLAKE_PRIVATE_KEY": f.KeyPEM()}
}

func TestSnowflakeImport(t *testing.T) {
	t.Run("without a connection it says how to add one", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		start := time.Now()
		res := e.call("POST", "/tables/import/snowflake", map[string]any{"query": sfAccounts})
		testutil.Within(t, "refusing an import with no connection", time.Since(start), 50*time.Millisecond)
		if res.status != 400 || !strings.Contains(res.text, NoSnowflakeMessage) {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("a query's rows become a new table; a write makes nothing and never runs", func(t *testing.T) {
		f, env := sfImportFake(t)
		e := newAppEnv(t, "", env)
		start := time.Now()
		res := e.call("POST", "/tables/import/snowflake", map[string]any{"query": sfAccounts, "name": "Accounts"})
		testutil.Within(t, "importing 3 rows from Snowflake", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "table", res.obj(), map[string]any{"name": "Accounts", "rowCount": 3.0})
		if got := fmt.Sprint(path(e.rows(res.obj()["id"].(string)), 2, "cells")); !strings.Contains(got, "initech.example") {
			t.Fatal(got)
		}
		res = e.call("POST", "/tables/import/snowflake", map[string]any{"query": sfAccounts})
		expectMatch(t, "default name", res.obj(), map[string]any{"name": "Snowflake import"})

		before := len(must(e.store.ListTables()))
		res = e.call("POST", "/tables/import/snowflake", map[string]any{"query": "DELETE FROM SALES.ACCOUNTS"})
		if res.status != 400 || !strings.Contains(res.text, "an import only reads") {
			t.Fatal(res.status, res.text)
		}
		if after := len(must(e.store.ListTables())); after != before {
			t.Fatal("a table was made")
		}
		f.Mu.Lock()
		defer f.Mu.Unlock()
		for _, q := range f.Statements {
			if strings.HasPrefix(q, "DELETE") {
				t.Fatal("the DELETE ran")
			}
		}
	})

	t.Run("over MCP", func(t *testing.T) {
		_, env := sfImportFake(t)
		e := newMCPEnv(t, mcpOpts{env: env})
		c := e.connect("", "")
		start := time.Now()
		got := e.call(c, "import_from_snowflake", map[string]any{"query": sfAccounts, "name": "From Snowflake"})
		testutil.Within(t, "import_from_snowflake", time.Since(start), testutil.ColdCall)
		expectMatch(t, "imported", got, map[string]any{"table": "From Snowflake", "rows": 3, "columns": []any{"NAME", "DOMAIN"}})
		mustMatch(t, "a write", e.fail(c, "import_from_snowflake", map[string]any{"query": "DROP TABLE SALES.ACCOUNTS"}), `an import only reads`)
	})
}
