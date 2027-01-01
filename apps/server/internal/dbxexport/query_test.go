package dbxexport

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/dbxexport/dbxfake"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestQuery(t *testing.T) {
	f := dbxfake.New(t)
	f.Pending = true
	f.ChunkRows = 2
	q := "SELECT name, domain, employees FROM main.sales.accounts"
	f.Results[q] = &dbxfake.QueryResult{Columns: []dbxfake.Column{{Name: "name", Type: "STRING"}, {Name: "domain", Type: "STRING"}, {Name: "employees", Type: "INT"}},
		Rows: [][]*string{{s("Acme"), s("acme.example"), s("1200")}, {s("Globex"), nil, s("40")}, {s("Initech"), s("initech.example"), nil}}}
	c := client(t, f, dbxfake.Token)

	start := time.Now()
	res, err := c.Query(context.Background(), " "+q+" ; ", 10)
	testutil.Within(t, "a 3-row query over two chunks", time.Since(start), testutil.ColdCall)
	if err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(res.Columns, res.Rows) != "[name domain employees] [[Acme acme.example 1200] [Globex  40] [Initech initech.example ]]" {
		t.Fatalf("%v %q", res.Columns, res.Rows)
	}
	// It was compiled first, as a subquery, which only a query can be and which runs nothing.
	if f.Statements[0] != "EXPLAIN SELECT * FROM (\n"+q+"\n) AS dust_q" || f.Statements[1] != q {
		t.Fatalf("%q", f.Statements)
	}

	if _, err := c.Query(context.Background(), q, 2); err == nil || err.Error() != "the query returned more than 2 rows: add a LIMIT or a WHERE" {
		t.Fatal(err)
	}
	for sql, want := range map[string]string{
		"":                                "write a query",
		"DELETE FROM main.sales.accounts": "that isn't a query",
		"SELECT 1; DROP TABLE x":          "an import runs one statement",
		"SELECT nme FROM main.sales.oops": "Databricks: [PARSE_SYNTAX_ERROR]",
	} {
		n := len(f.Statements)
		_, err := c.Query(context.Background(), sql, 10)
		var bad pgexport.BadQuery
		if err == nil || !errors.As(err, &bad) || !strings.Contains(err.Error(), want) {
			t.Fatalf("%q: %v", sql, err)
		}
		for _, st := range f.Statements[n:] {
			if !strings.HasPrefix(st, "EXPLAIN ") {
				t.Fatalf("%q ran: %q", sql, st)
			}
		}
	}
}

// A statement Dust stops waiting for is cancelled, so the warehouse doesn't keep running (and billing) it.
func TestCancelOnGivingUp(t *testing.T) {
	f := dbxfake.New(t)
	f.Stuck = true
	q := "SELECT name FROM main.sales.accounts"
	f.Results[q] = &dbxfake.QueryResult{Columns: []dbxfake.Column{{Name: "name", Type: "STRING"}}}
	c := client(t, f, dbxfake.Token)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.Query(ctx, q, 10)
	testutil.Within(t, "giving up on a stuck statement and cancelling it", time.Since(start), 50*time.Millisecond+testutil.ColdCall)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if len(f.Cancelled) != 1 || f.Cancelled[0] != "stmt-1" {
		t.Fatalf("%q", f.Cancelled)
	}
}
