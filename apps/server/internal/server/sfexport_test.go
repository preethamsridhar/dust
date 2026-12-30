package server

// Export a table to Snowflake with the connection and private key from Settings: the schema and
// table default to DUST.<TABLE NAME> in the connection's database, the last target is remembered,
// and a second export mirrors edits and deletions.

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/sfexport/sffake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestSnowflakeExport(t *testing.T) {
	t.Run("without a connection it says how to add one", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		start := time.Now()
		info := e.call("GET", "/tables/"+tb.id+"/export/snowflake", nil)
		testutil.Within(t, "reading the Snowflake export settings", time.Since(start), 50*time.Millisecond)
		expectMatch(t, "not configured", info.obj(), map[string]any{"configured": false, "defaultSchema": "DUST", "defaultTable": "LEADS", "last": nil})
		if res := e.call("POST", "/tables/"+tb.id+"/export/snowflake", map[string]any{}); res.status != 400 || !strings.Contains(res.text, "No Snowflake connection: add one in Settings") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("settings check the connection and key, and never show the key", func(t *testing.T) {
		f := sffake.New(t)
		e := newAppEnv(t, "", nil)
		for body, want := range map[string]string{
			"postgres://u@h/db": "snowflake://USER@ACCOUNT/DATABASE",
		} {
			if res := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"snowflake": body}}); res.status != 400 || !strings.Contains(res.text, want) {
				t.Fatal(res.status, res.text)
			}
		}
		if res := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"snowflake_key": "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----"}}); res.status != 400 || !strings.Contains(res.text, "that's the public key") {
			t.Fatal(res.status, res.text)
		}
		start := time.Now()
		res := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"snowflake": f.ConnURL(), "snowflake_key": f.KeyPEM()}})
		testutil.Within(t, "saving the Snowflake connection", time.Since(start), testutil.ColdCall)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		got := e.call("GET", "/settings", nil)
		expectMatch(t, "described", got.obj()["snowflake"], map[string]any{"source": "settings", "keySource": "settings",
			"target": sffake.User + "@" + sffake.Account + "/" + sffake.Database, "fingerprint": f.Fingerprint()})
		if strings.Contains(got.text, "PRIVATE KEY") {
			t.Fatal("Settings showed the private key")
		}
	})

	t.Run("exports, remembers where, mirrors edits and deletions, and checks names", func(t *testing.T) {
		f := sffake.New(t)
		e := newAppEnv(t, "", map[string]string{"DUST_SNOWFLAKE_API_URL": f.URL(), "DUST_SNOWFLAKE_URL": f.ConnURL(), "DUST_SNOWFLAKE_PRIVATE_KEY": f.KeyPEM()})
		tb := e.importTable()
		expectMatch(t, "configured", e.call("GET", "/tables/"+tb.id+"/export/snowflake", nil).obj(),
			map[string]any{"configured": true, "database": sffake.Database, "user": sffake.User, "fingerprint": f.Fingerprint()})

		if res := e.call("POST", "/tables/"+tb.id+"/export/snowflake", map[string]any{"schema": "has-dash"}); res.status != 400 || !strings.Contains(res.text, `schema name \"has-dash\" isn't valid`) {
			t.Fatal(res.status, res.text)
		}

		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/export/snowflake", map[string]any{"schema": "sales"})
		testutil.Within(t, "exporting a small table to a local fake Snowflake", time.Since(start), testutil.ColdCall)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "first", res.obj(), map[string]any{"name": "ANALYTICS.SALES.LEADS", "rows": 3.0, "inserted": 3.0, "columns": []any{"FIRST_NAME", "LAST_NAME", "WEBSITE"}})
		expectMatch(t, "last", e.call("GET", "/tables/"+tb.id+"/export/snowflake", nil).obj()["last"],
			map[string]any{"database": sffake.Database, "schema": "SALES", "table": "LEADS", "rows": 3.0})

		rows := e.call("GET", "/tables/"+tb.id, nil).obj()["rows"].([]any)
		if r := e.call("DELETE", "/tables/"+tb.id+"/rows", map[string]any{"ids": []any{path(rows[0], "id")}}); r.status >= 300 {
			t.Fatal(r.status, r.text)
		}
		// No body: the last target again. Unchanged rows aren't rewritten.
		res = e.call("POST", "/tables/"+tb.id+"/export/snowflake", nil)
		expectMatch(t, "second", res.obj(), map[string]any{"name": "ANALYTICS.SALES.LEADS", "updated": 0.0, "deleted": 1.0, "inserted": 0.0})

		f.Mu.Lock()
		f.Denied = true
		delete(f.Schemas, "ANALYTICS.SALES")
		f.Mu.Unlock()
		if res := e.call("POST", "/tables/"+tb.id+"/export/snowflake", nil); res.status != 502 || !strings.Contains(res.text, "Insufficient privileges") {
			t.Fatal(res.status, res.text)
		}

		// Deleting the table forgets where it went.
		if r := e.call("DELETE", "/tables/"+tb.id, nil); r.status != 204 {
			t.Fatal(r.status, r.text)
		}
		if v := e.store.GetSetting("sf_export:" + tb.id); v != "" {
			t.Fatal("left behind", v)
		}
	})
}
