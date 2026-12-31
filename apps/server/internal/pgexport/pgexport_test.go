package pgexport

import (
	"context"
	"errors"
	"fmt"
	"net"
	neturl "net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestNames(t *testing.T) {
	t.Run("turns a table's name into a Postgres table name", func(t *testing.T) {
		for in, want := range map[string]string{
			"Leads":                  "leads",
			"Q3 Leads — EMEA (2026)": "q3_leads_emea_2026",
			"  HubSpot contacts ":    "hubspot_contacts",
			"2026 pipeline":          "t_2026_pipeline",
			"Café ünïcode":           "caf_n_code",
			"!!!":                    "dust_table",
			strings.Repeat("a", 80):  strings.Repeat("a", 63),
		} {
			if got := TableName(in); got != want {
				t.Errorf("%q: got %q, want %q", in, got, want)
			}
		}
	})

	t.Run("names columns in snake case, never twice, and never as Dust's own columns", func(t *testing.T) {
		got := ColumnNames(cols("First name", "first-name", "Email", "", "dust_row_id", "Dust exported at", "1st touch", "First name"))
		want := []string{"first_name", "first_name_2", "email", "column", "dust_row_id_2", "dust_exported_at_2", "c_1st_touch", "first_name_3"}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("got %v\nwant %v", got, want)
		}
		_, d := testutil.Fastest(5, func() int {
			many := make([]Column, 500)
			for i := range many {
				many[i] = Column{Key: fmt.Sprintf("col_%03d", i), Name: fmt.Sprintf("Column %d", i%50)}
			}
			return len(ColumnNames(many))
		})
		testutil.Within(t, "naming 500 columns", d, 5*time.Millisecond)
	})

	t.Run("two columns whose names clash keep their Postgres names when they swap places", func(t *testing.T) {
		a, b := Column{Key: "col_a", Name: "Name"}, Column{Key: "col_b", Name: "name "}
		before, after := ColumnNames([]Column{a, b}), ColumnNames([]Column{b, a})
		if before[0] != after[1] || before[1] != after[0] {
			t.Fatalf("before %v, after the swap %v", before, after)
		}
	})

	t.Run("checks a target table and schema name someone typed", func(t *testing.T) {
		for _, ok := range []string{"leads", "_x", "a1_b2", strings.Repeat("a", 63)} {
			if err := CheckName("table", ok); err != nil {
				t.Errorf("%q: %v", ok, err)
			}
		}
		for _, bad := range []string{"", "Leads", "1leads", "le ads", "le-ads", `x";drop`, strings.Repeat("a", 64)} {
			if err := CheckName("table", bad); err == nil || !strings.Contains(err.Error(), "table name must be lowercase letters, digits and _") {
				t.Errorf("%q: %v", bad, err)
			}
		}
	})

	t.Run("never shows the connection's password in an error", func(t *testing.T) {
		err := Explain(errors.New(`failed to connect to user=dust password=hunter2 host=db: x`), "postgres://dust:hunter2@db.example:5432/crm")
		if strings.Contains(err.Error(), "hunter2") {
			t.Fatal(err)
		}
		// A short password is hidden where it stands alone, never cut out of other words.
		err, took := testutil.Fastest(5, func() error {
			return Explain(errors.New(`s.orders already exists; tried dust:x@db with x`), "postgres://dust:x@db.example:5432/crm")
		})
		testutil.Within(t, "scrubbing an error (best of 5)", took, time.Millisecond)
		if err.Error() != `s.orders already exists; tried dust:***@db with ***` {
			t.Fatal(err)
		}
		if _, err := Export(context.Background(), "not a url", Target{Table: "x"}, nil, nil); err == nil || !strings.Contains(err.Error(), "the Postgres connection URL is not valid") {
			t.Fatal(err)
		}
	})

	t.Run("says clearly when Postgres can't be reached, within its connect timeout", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		l.Close() // nothing listens there now
		start := time.Now()
		_, err = Export(context.Background(), "postgres://dust:secret@"+addr+"/crm?connect_timeout=1", Target{Table: "leads"}, cols("Name"), []Row{})
		testutil.Within(t, "failing on a closed port", time.Since(start), 2*time.Second)
		if err == nil || !strings.Contains(err.Error(), "can't reach Postgres at "+addr) || strings.Contains(err.Error(), "secret") {
			t.Fatal(err)
		}
	})
}

// postgresURL is a database the export tests may write to, or "" to skip them.
// CI starts one; locally: docker run -e POSTGRES_PASSWORD=x -p 55432:5432 postgres:17, then
// DUST_TEST_POSTGRES_URL=postgres://postgres:x@127.0.0.1:55432/postgres go test ./internal/pgexport/
func postgresURL(t *testing.T) string {
	u := os.Getenv("DUST_TEST_POSTGRES_URL")
	if u == "" {
		t.Skip("DUST_TEST_POSTGRES_URL is not set")
	}
	return u
}

// schema makes a schema for one test and drops it afterwards.
func schema(t *testing.T, url string) (string, *pgx.Conn) {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("dust_test_%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+name+" CASCADE")
		conn.Close(context.Background())
	})
	return name, conn
}

func s(v string) *string { return &v }

func rowsOf(t *testing.T, conn *pgx.Conn, q string) []string {
	t.Helper()
	rows, err := conn.Query(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprint(vals...))
	}
	return out
}

func TestExport(t *testing.T) {
	t.Run("creates the table and copies 5,000 rows in under a second", func(t *testing.T) {
		url := postgresURL(t)
		sc, conn := schema(t, url)
		header := cols("First name", "Email", "Employees")
		rows := make([]Row, 5000)
		for i := range rows {
			email := s(fmt.Sprintf("p%d@acme.example", i))
			if i%10 == 0 {
				email = nil // an empty cell is NULL
			}
			rows[i] = Row{ID: fmt.Sprintf("row_%05d", i), Values: []*string{s(fmt.Sprint("Person ", i)), email, s(fmt.Sprint(i * 3))}}
		}
		start := time.Now()
		res, err := Export(context.Background(), url, Target{Schema: sc, Table: "leads"}, header, rows)
		testutil.Within(t, "exporting 5,000 rows to a new table", time.Since(start), time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if res.Name != sc+".leads" || res.Rows != 5000 || res.Inserted != 5000 || res.Updated != 0 || res.Deleted != 0 || fmt.Sprint(res.Columns) != "[first_name email employees]" {
			t.Fatalf("%+v", res)
		}
		got := rowsOf(t, conn, "SELECT dust_row_id, first_name, email, employees, dust_exported_at IS NOT NULL FROM "+sc+".leads WHERE dust_row_id IN ('row_00000','row_00001') ORDER BY 1")
		if fmt.Sprint(got) != "[row_00000Person 0<nil>0true row_00001Person 1p1@acme.example3true]" {
			t.Fatal(got)
		}
	})

	t.Run("exporting again updates changed rows, removes deleted ones and adds new columns", func(t *testing.T) {
		url := postgresURL(t)
		sc, conn := schema(t, url)
		target := Target{Schema: sc, Table: "accounts"}
		first := []Row{{ID: "r1", Values: []*string{s("Acme")}}, {ID: "r2", Values: []*string{s("Globex")}}, {ID: "r3", Values: []*string{s("Initech")}}}
		if _, err := Export(context.Background(), url, target, cols("Company"), first); err != nil {
			t.Fatal(err)
		}
		// A column someone added in Postgres stays, and so does its data.
		if _, err := conn.Exec(context.Background(), "ALTER TABLE "+sc+".accounts ADD COLUMN owner text; UPDATE "+sc+".accounts SET owner = 'kim'"); err != nil {
			t.Fatal(err)
		}
		second := []Row{{ID: "r1", Values: []*string{s("Acme Corp"), s("acme.example")}}, {ID: "r3", Values: []*string{s("Initech"), nil}}, {ID: "r4", Values: []*string{s("Hooli"), s("hooli.example")}}}
		start := time.Now()
		res, err := Export(context.Background(), url, target, cols("Company", "Domain"), second)
		testutil.Within(t, "a re-export with a new column", time.Since(start), 500*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		if res.Rows != 3 || res.Inserted != 1 || res.Updated != 2 || res.Deleted != 1 || fmt.Sprint(res.Added) != "[domain]" {
			t.Fatalf("%+v", res)
		}
		got := rowsOf(t, conn, "SELECT dust_row_id, company, domain, owner FROM "+sc+".accounts ORDER BY 1")
		if fmt.Sprint(got) != "[r1Acme Corpacme.examplekim r3Initech<nil>kim r4Hoolihooli.example<nil>]" {
			t.Fatal(got)
		}
	})

	t.Run("won't write into a table Dust didn't make, or a name Postgres refuses", func(t *testing.T) {
		url := postgresURL(t)
		sc, conn := schema(t, url)
		if _, err := conn.Exec(context.Background(), "CREATE SCHEMA "+sc+"; CREATE TABLE "+sc+".orders (id int primary key, total numeric)"); err != nil {
			t.Fatal(err)
		}
		_, err := Export(context.Background(), url, Target{Schema: sc, Table: "orders"}, cols("Name"), []Row{{ID: "r1", Values: []*string{s("x")}}})
		if err == nil || !strings.Contains(err.Error(), sc+".orders already exists and wasn't made by Dust (it has no dust_row_id column): pick another table name") {
			t.Fatal(err)
		}
		if n := rowsOf(t, conn, "SELECT count(*) FROM "+sc+".orders"); fmt.Sprint(n) != "[0]" {
			t.Fatal("orders was touched:", n)
		}
		if _, err := Export(context.Background(), url, Target{Schema: sc, Table: "Orders"}, nil, nil); err == nil || !strings.Contains(err.Error(), "table name must be") {
			t.Fatal(err)
		}
	})

	t.Run("a wrong password is named as such", func(t *testing.T) {
		url := postgresURL(t)
		u, err := neturl.Parse(url)
		if err != nil {
			t.Fatal(err)
		}
		u.User = neturl.UserPassword("nobody_here", "wrongpw")
		bad := u.String()
		start := time.Now()
		_, err = Export(context.Background(), bad, Target{Table: "leads"}, nil, nil)
		testutil.Within(t, "a refused login", time.Since(start), time.Second)
		if err == nil || !strings.Contains(err.Error(), "Postgres refused the user name or password") || strings.Contains(err.Error(), "wrongpw") {
			t.Fatal(err)
		}
	})
}

// cols names columns in order, with keys that sort the same way.
func cols(names ...string) []Column {
	out := make([]Column, len(names))
	for i, n := range names {
		out[i] = Column{Key: fmt.Sprintf("col_%03d", i), Name: n}
	}
	return out
}
