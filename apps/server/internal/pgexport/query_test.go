package pgexport

import (
	"context"
	"fmt"
	neturl "net/url"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestQuery(t *testing.T) {
	t.Run("reads 5,000 rows of any type as text in under a second, NULL as empty", func(t *testing.T) {
		url := postgresURL(t)
		sc, conn := schema(t, url)
		if _, err := conn.Exec(context.Background(), "CREATE SCHEMA "+sc+"; CREATE TABLE "+sc+".accounts (name text, employees int, arr numeric(12,2), active boolean, founded date, seen timestamptz)"); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(context.Background(), "INSERT INTO "+sc+".accounts SELECT 'Acme '||i, i*10, i*1.5, i%2=0, date '2001-02-03', NULL FROM generate_series(1,5000) i"); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		res, err := Query(context.Background(), url, "SELECT * FROM "+sc+".accounts ORDER BY employees", 50_000)
		testutil.Within(t, "reading 5,000 rows from Postgres", time.Since(start), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(res.Columns) != "[name employees arr active founded seen]" || len(res.Rows) != 5000 {
			t.Fatal(res.Columns, len(res.Rows))
		}
		if fmt.Sprintf("%q", res.Rows[0]) != `["Acme 1" "10" "1.50" "false" "2001-02-03" ""]` {
			t.Fatalf("%q", res.Rows[0])
		}
	})

	t.Run("only reads: writes, several statements, too many rows and bad SQL are refused clearly", func(t *testing.T) {
		url := postgresURL(t)
		sc, conn := schema(t, url)
		if _, err := conn.Exec(context.Background(), "CREATE SCHEMA "+sc+"; CREATE TABLE "+sc+".t (n int); INSERT INTO "+sc+".t SELECT generate_series(1,20)"); err != nil {
			t.Fatal(err)
		}
		for q, want := range map[string]string{
			"":                                   "write a query",
			"   ;  ":                             "write a query",
			"DELETE FROM " + sc + ".t":           "an import only reads",
			"DROP TABLE " + sc + ".t":            "an import only reads",
			"SELECT 1; DELETE FROM " + sc + ".t": "one statement",
			"SELECT * FROM " + sc + ".t":         "more than 10 rows",
			"SELEC 1":                            "Postgres: syntax error",
			"SELECT * FROM " + sc + ".no_such":   "does not exist",
		} {
			start := time.Now()
			_, err := Query(context.Background(), url, q, 10)
			testutil.Within(t, "a refused query", time.Since(start), 500*time.Millisecond)
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%q: %v", q, err)
			}
		}
		var n int
		if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM "+sc+".t").Scan(&n); err != nil || n != 20 {
			t.Fatal("the table changed:", n, err)
		}
		// A trailing semicolon is fine.
		res, err := Query(context.Background(), url, "SELECT n FROM "+sc+".t WHERE n <= 3 ORDER BY n;", 10)
		if err != nil || fmt.Sprint(res.Rows) != "[[1] [2] [3]]" {
			t.Fatal(res, err)
		}
		// An unnamed expression's column is left unnamed (the table calls it Column N), not ?column?.
		start := time.Now()
		res, err = Query(context.Background(), url, "SELECT 1, n * 2 AS doubled FROM "+sc+".t WHERE n = 1", 10)
		testutil.Within(t, "a query with an unnamed column", time.Since(start), 500*time.Millisecond)
		if err != nil || fmt.Sprintf("%q", res.Columns) != `["" "doubled"]` {
			t.Fatal(res, err)
		}
		// A query with no columns makes no table.
		if _, err := Query(context.Background(), url, "SELECT FROM "+sc+".t WHERE n = 1", 10); err == nil || !strings.Contains(err.Error(), "the query returned no columns") {
			t.Fatal(err)
		}
	})

	t.Run("a wrong password never shows up in the error", func(t *testing.T) {
		url := postgresURL(t)
		u, err := neturl.Parse(url)
		if err != nil {
			t.Fatal(err)
		}
		u.User = neturl.UserPassword(u.User.Username(), "wrong-pass")
		bad := u.String()
		_, err = Query(context.Background(), bad, "SELECT 1", 10)
		if err == nil || strings.Contains(err.Error(), "wrong-pass") {
			t.Fatal(err)
		}
	})
}
