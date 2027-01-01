package sfexport

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/sfexport/sffake"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestQuery(t *testing.T) {
	const accounts = "SELECT NAME, EMPLOYEES, CUSTOMER, FOUNDED, SEEN, SEEN_TZ FROM SALES.ACCOUNTS ORDER BY EMPLOYEES"
	f := sffake.New(t)
	rows := make([][]*string, 2500)
	for i := range rows {
		rows[i] = []*string{s(fmt.Sprintf("Acme %d", i)), s(fmt.Sprint(i * 10)), s("true"), s("11354"), s("1700000000.000000000"), s("1700000000.000000000 1770")}
	}
	rows[1] = []*string{s("Globex"), nil, s("false"), nil, nil, nil}
	f.Results = map[string]*sffake.QueryResult{accounts: {
		Columns: []sffake.Column{{Name: "NAME", Type: "text"}, {Name: "EMPLOYEES", Type: "fixed"}, {Name: "CUSTOMER", Type: "boolean"}, {Name: "FOUNDED", Type: "date"}, {Name: "SEEN", Type: "timestamp_ntz"}, {Name: "SEEN_TZ", Type: "timestamp_tz"}},
		Rows:    rows,
	}}
	f.PartitionSize = 1000

	t.Run("reads every partition of a query, each value as text", func(t *testing.T) {
		start := time.Now()
		res, err := client(t, f).Query(context.Background(), accounts+";", 50_000)
		testutil.Within(t, "a 2,500-row query in three partitions", time.Since(start), testutil.ColdCall)
		if err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(res.Columns) != "[NAME EMPLOYEES CUSTOMER FOUNDED SEEN SEEN_TZ]" || len(res.Rows) != 2500 {
			t.Fatal(res.Columns, len(res.Rows))
		}
		if fmt.Sprintf("%q", res.Rows[0]) != `["Acme 0" "0" "true" "2001-02-01" "2023-11-14T22:13:20Z" "2023-11-15T03:43:20+05:30"]` || fmt.Sprintf("%q", res.Rows[1]) != `["Globex" "" "false" "" "" ""]` {
			t.Fatalf("%q %q", res.Rows[0], res.Rows[1])
		}
		// Checked first by compiling it as a subquery (which runs nothing), then run as it is. The query is on
		// lines of its own, so one ending in a -- comment doesn't swallow the closing bracket.
		f.Mu.Lock()
		got := f.Statements
		f.Mu.Unlock()
		if len(got) < 2 || got[len(got)-2] != "EXPLAIN SELECT * FROM (\n"+accounts+"\n)" || got[len(got)-1] != accounts {
			t.Fatal(got)
		}
	})

	t.Run("waits for a query Snowflake is still running", func(t *testing.T) {
		f.Mu.Lock()
		f.Async = true
		f.Mu.Unlock()
		defer func() { f.Mu.Lock(); f.Async = false; f.Mu.Unlock() }()
		start := time.Now()
		res, err := client(t, f).Query(context.Background(), accounts, 50_000)
		testutil.Within(t, "a query that wasn't done at first", time.Since(start), testutil.ColdCall)
		if err != nil || len(res.Rows) != 2500 {
			t.Fatal(len(res.Rows), err)
		}
	})

	t.Run("only reads: writes, several statements, bad SQL and too many rows are refused before anything runs", func(t *testing.T) {
		c := client(t, f)
		f.Mu.Lock()
		f.Statements = nil
		f.Mu.Unlock()
		for q, want := range map[string]string{
			"":                                     "write a query",
			"DELETE FROM SALES.ACCOUNTS":           "an import only reads",
			"create table x as select 1":           "an import only reads",
			"SELECT 1; DELETE FROM SALES.ACCOUNTS": "one statement",
			"SELECT NOPE FROM SALES.ACCOUNTS":      "Snowflake: ",
		} {
			start := time.Now()
			_, err := c.Query(context.Background(), q, 50_000)
			testutil.Within(t, "a refused query", time.Since(start), testutil.ColdCall)
			var bad pgexport.BadQuery
			if err == nil || !strings.Contains(err.Error(), want) || !errors.As(err, &bad) {
				t.Fatalf("%q: %v", q, err)
			}
		}
		if _, err := c.Query(context.Background(), accounts, 1000); err == nil || !strings.Contains(err.Error(), "more than 1000 rows") {
			t.Fatal(err)
		}
		f.Mu.Lock()
		for _, q := range f.Statements {
			if !strings.HasPrefix(q, "EXPLAIN ") && q != accounts {
				t.Fatal("ran a statement it should have refused:", q)
			}
		}
		// Something that isn't a query isn't even sent to be compiled; a query after a comment is fine.
		f.Statements = nil
		f.Mu.Unlock()
		for _, q := range []string{"DELETE FROM SALES.ACCOUNTS", "/* note */ CALL CLEANUP()", "-- x\nTRUNCATE TABLE SALES.ACCOUNTS"} {
			if _, err := c.Query(context.Background(), q, 50_000); err == nil || !strings.Contains(err.Error(), "an import only reads") {
				t.Fatal(q, err)
			}
		}
		f.Mu.Lock()
		sent := len(f.Statements)
		f.Mu.Unlock()
		if sent != 0 {
			t.Fatal("sent a statement that isn't a query:", sent)
		}
		// The stand-in knows only accounts as written, so these fail to compile, but as queries.
		for _, q := range []string{"-- the big ones\n" + accounts, "/* a */ (" + accounts + ")"} {
			if _, err := c.Query(context.Background(), q, 50_000); err != nil && strings.Contains(err.Error(), "an import only reads") {
				t.Fatal(q, err)
			}
		}
	})
}
