package server

// Lookup columns: for each row, find the rows of another table whose match column equals this row's
// key (ignoring case and surrounding spaces), and show the first value, all values or how many.

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Fictional companies only.
const companiesCSV = "Domain,Employees,Industry\nacme.io,58,Software\n ACME.io ,60,Robots\nbeta.dev,12,\n"

func (e *appEnv) importCSV(name, csv string) imported {
	e.t.Helper()
	created := e.call("POST", "/tables/import?name="+url.QueryEscape(name), csv)
	if created.status != 201 {
		e.t.Fatal(created.status, created.text)
	}
	id := created.obj()["id"].(string)
	snap := e.call("GET", "/tables/"+id, nil).obj()
	cols := map[string]string{}
	for _, c := range snap["columns"].([]any) {
		cols[path(c, "name").(string)] = path(c, "id").(string)
	}
	return imported{id, snap, cols}
}

// byFirstName is each row's cell in col, keyed by the row's first name.
func (e *appEnv) byFirstName(tb imported, col string) map[string]any {
	out := map[string]any{}
	for _, row := range must(e.store.ListRows(tb.id)) {
		first := row.Cells[tb.col("First name")]
		out[first.Str()] = asJSON(row.Cells[col])
	}
	return out
}

func TestLookupColumns(t *testing.T) {
	setup := func(t *testing.T) (*appEnv, imported, imported, string) {
		e := newAppEnv(t, "", nil)
		leads := e.importTable()
		companies := e.importCSV("Companies", companiesCSV)
		return e, leads, companies, e.domainColumn(leads)
	}
	lookup := func(companies imported, key, ret, output string) map[string]any {
		cfg := map[string]any{"type": "lookup", "table": companies.id, "key": key, "match": companies.col("Domain"), "output": output}
		if ret != "" {
			cfg["return"] = companies.col(ret)
		}
		return cfg
	}

	t.Run("a lookup is checked when saved", func(t *testing.T) {
		e, leads, companies, domain := setup(t)
		base := lookup(companies, domain, "Employees", "first")
		with := func(k string, v any) map[string]any {
			c := map[string]any{}
			for kk, vv := range base {
				c[kk] = vv
			}
			if v == nil {
				delete(c, k)
			} else {
				c[k] = v
			}
			return c
		}
		for _, c := range []struct {
			cfg  map[string]any
			want string
		}{
			{with("table", nil), "pick a table to look up in"},
			{with("table", "tbl_nope"), "pick a table to look up in"},
			{with("table", leads.id), "a lookup reads another table: to compare rows in this one, use Find duplicates"},
			{with("key", companies.col("Domain")), "key: pick a column of this table"},
			{with("match", domain), "match: pick a column of Companies"},
			{with("return", nil), "return: pick the column of Companies to show"},
			{with("output", "sum"), "output must be first, all or count"},
		} {
			res := e.call("POST", "/tables/"+leads.id+"/columns", map[string]any{"name": "Employees", "config": c.cfg})
			if res.status != 400 || !strings.Contains(res.text, c.want) {
				t.Fatalf("%v: %d %s", c.cfg, res.status, res.text)
			}
		}
		start := time.Now()
		col := e.addColumn(leads.id, "Employees", base)
		testutil.Within(t, "saving a lookup column", time.Since(start), 50*time.Millisecond)
		expectMatch(t, "saved", e.column(col)["config"], map[string]any{"type": "lookup", "table": companies.id, "key": domain, "match": companies.col("Domain"), "return": companies.col("Employees"), "output": "first"})
		// count needs no return column.
		e.addColumn(leads.id, "Matches", lookup(companies, domain, "", "count"))

		// What a lookup reads can't be deleted from under it, in its table or the other one.
		if res := e.call("DELETE", "/tables/"+companies.id+"/columns/"+companies.col("Employees"), nil); res.status != 409 || !strings.Contains(res.text, "used by: Leads › Employees") {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("DELETE", "/tables/"+companies.id, nil); res.status != 409 || !strings.Contains(res.text, "Leads looks up rows in this table (Employees, Matches): change or delete those columns first") {
			t.Fatal(res.status, res.text)
		}
		if res := e.call("DELETE", "/tables/"+leads.id+"/columns/"+domain, nil); res.status != 409 || !strings.Contains(res.text, "used by: Employees, Matches") {
			t.Fatal(res.status, res.text)
		}
		// Unused columns of the other table can still go.
		if res := e.call("DELETE", "/tables/"+companies.id+"/columns/"+companies.col("Industry"), nil); res.status != 204 {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("finds the first value, all values or how many, ignoring case and spaces, for no credits", func(t *testing.T) {
		e, leads, companies, domain := setup(t)
		first := e.addColumn(leads.id, "Employees", lookup(companies, domain, "Employees", "first"))
		all := e.addColumn(leads.id, "Industries", lookup(companies, domain, "Industry", "all"))
		count := e.addColumn(leads.id, "Matches", lookup(companies, domain, "", "count"))
		e.addPerson(emailTable{imported: leads}, "Alan", "Example", "https://unknown.example")

		start := time.Now()
		for _, col := range []string{first, all, count} {
			if res := e.run(leads.id, col, map[string]any{}); res.status != 202 {
				t.Fatal(res.status, res.text)
			}
		}
		testutil.Within(t, "three lookup runs over 4 rows", time.Since(start), 300*time.Millisecond)

		expectMatch(t, "first", e.byFirstName(leads, first), map[string]any{
			"Ada":    map[string]any{"value": "58", "status": "done", "meta": map[string]any{"provider": "lookup"}},
			"Nobody": map[string]any{"value": "58", "status": "done"},
			"Grace":  map[string]any{"value": "12", "status": "done"},
			"Alan":   map[string]any{"status": "empty", "meta": map[string]any{"error": "no row of Companies has Domain unknown.example"}},
		})
		ada := e.byFirstName(leads, first)["Ada"]
		expectMatch(t, "attempt", path(ada, "meta", "attempts", 0), map[string]any{"provider": "lookup", "outcome": "hit", "note": "2 rows of Companies match: showing the first"})
		// Empty values are left out of "all"; a match with only empty values is empty.
		expectMatch(t, "all", e.byFirstName(leads, all), map[string]any{
			"Ada":   map[string]any{"value": "Software, Robots", "status": "done"},
			"Grace": map[string]any{"status": "empty", "meta": map[string]any{"error": "the matching row of Companies has no Industry"}},
		})
		expectMatch(t, "count", e.byFirstName(leads, count), map[string]any{
			"Ada":   map[string]any{"value": "2", "status": "done"},
			"Grace": map[string]any{"value": "1", "status": "done"},
			"Alan":  map[string]any{"value": "0", "status": "done"},
		})
		credits := e.call("GET", "/tables/"+leads.id+"/credits", nil).obj()
		expectMatch(t, "no credits", path(credits, "runs", 0), map[string]any{"credits": 0, "rows": 4})
	})

	t.Run("auto-run fills a new row, and follows its key when it changes", func(t *testing.T) {
		e, leads, companies, domain := setup(t)
		cfg := lookup(companies, domain, "Employees", "first")
		cfg["autoRun"] = true
		col := e.addColumn(leads.id, "Employees", cfg)
		start := time.Now()
		row := e.addPerson(emailTable{imported: leads}, "Alan", "Example", "beta.dev")
		e.runner.Wait(col)
		testutil.Within(t, "new row -> looked up", time.Since(start), 300*time.Millisecond)
		expectMatch(t, "new row", e.cell(row, col), map[string]any{"value": "12", "status": "done"})
		e.call("PATCH", "/tables/"+leads.id+"/rows/"+row, map[string]any{"columnId": leads.col("Website"), "value": "https://acme.io/team"})
		e.runner.Wait(col)
		expectMatch(t, "key changed", e.cell(row, col), map[string]any{"value": "58", "status": "done"})
	})

	t.Run("looks up 5,000 rows in a 5,000-row table in well under a second", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		var people, firms strings.Builder
		people.WriteString("First name,Last name,Website\n")
		firms.WriteString("Domain,Employees,Industry\n")
		for i := range 5000 {
			fmt.Fprintf(&people, "P%d,Example,firm%d.example\n", i, i)
			fmt.Fprintf(&firms, "firm%d.example,%d,Software\n", 4999-i, 4999-i)
		}
		leads := e.importCSV("People", people.String())
		companies := e.importCSV("Firms", firms.String())
		col := e.addColumn(leads.id, "Employees", map[string]any{"type": "lookup", "table": companies.id, "key": leads.col("Website"), "match": companies.col("Domain"), "return": companies.col("Employees"), "output": "first"})
		start := time.Now()
		e.run(leads.id, col, map[string]any{})
		testutil.Within(t, "a 5,000 x 5,000 lookup", time.Since(start), time.Second)
		for i, row := range must(e.store.ListRows(leads.id)) {
			if c := row.Cells[col]; c.Str() != fmt.Sprint(i) {
				t.Fatalf("row %d: %+v", i, asJSON(c))
			}
		}
	})
}

func TestLookupOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	c := e.connect("", "")
	e.call(c, "create_table", map[string]any{"name": "Companies", "columns": []string{"Domain", "Employees"}})
	e.call(c, "write_rows", map[string]any{"table": "Companies", "rows": []any{map[string]any{"Domain": "acme.example", "Employees": "58"}}})
	e.call(c, "create_table", map[string]any{"name": "People", "columns": []string{"Name", "Domain"}})
	e.call(c, "write_rows", map[string]any{"table": "People", "rows": []any{map[string]any{"Name": "Ada", "Domain": "ACME.example"}, map[string]any{"Name": "Alan", "Domain": "other.example"}}})
	start := time.Now()
	added := e.call(c, "add_column", map[string]any{"table": "People", "name": "Company size", "type": "lookup",
		"lookup": map[string]any{"table": "companies", "key": "Domain", "match": "domain", "return": "Employees"}})
	expectMatch(t, "added", added, map[string]any{"name": "Company size", "type": "lookup", "looks_up": "Companies › Domain → Employees", "key": "Domain", "output": "first"})
	run := e.call(c, "run_column", map[string]any{"table": "People", "column": "Company size", "wait_seconds": 5})
	testutil.Within(t, "add and run a lookup over MCP", time.Since(start), 300*time.Millisecond)
	expectMatch(t, "run", run, map[string]any{"queued": 2, "finished": true, "filled": 1, "empty": 1})
	mustMatch(t, "no such table", e.fail(c, "add_column", map[string]any{"table": "People", "name": "X", "type": "lookup",
		"lookup": map[string]any{"table": "Nowhere", "key": "Domain", "match": "Domain", "return": "Employees"}}), `no table "Nowhere"`)
	mustMatch(t, "no such column", e.fail(c, "add_column", map[string]any{"table": "People", "name": "X", "type": "lookup",
		"lookup": map[string]any{"table": "Companies", "key": "Domain", "match": "Website", "return": "Employees"}}), `Website`)
}

func TestListColumns(t *testing.T) {
	e := newAppEnv(t, "", nil)
	companies := e.importCSV("Companies", companiesCSV)
	start := time.Now()
	res := e.call("GET", "/tables/"+companies.id+"/columns", nil)
	testutil.Within(t, "listing a table's columns", time.Since(start), 20*time.Millisecond)
	expectMatch(t, "columns", res.list(), []any{
		map[string]any{"id": companies.col("Domain"), "name": "Domain", "type": "text"},
		map[string]any{"id": companies.col("Employees"), "name": "Employees"},
		map[string]any{"id": companies.col("Industry"), "name": "Industry"},
	})
	if res := e.call("GET", "/tables/tbl_nope/columns", nil); res.status != 404 {
		t.Fatal(res.status, res.text)
	}
}

func TestLookupKeyIgnoresSpaces(t *testing.T) {
	if lookupKey(" Acme  Inc ") != lookupKey("acme inc") || lookupKey("Acme Inc") == lookupKey("AcmeInc") {
		t.Fatal(lookupKey(" Acme  Inc "), lookupKey("acme inc"))
	}
	_, took := testutil.Fastest(5, func() string {
		k := ""
		for range 100_000 {
			k = lookupKey(" Acme  Inc ")
		}
		return k
	})
	testutil.Within(t, "100,000 lookup keys", took, 150*time.Millisecond)
}

// rowOf is the id of the row with that first name.
func (e *appEnv) rowOf(tb imported, first string) string {
	for _, r := range must(e.store.ListRows(tb.id)) {
		if c := r.Cells[tb.col("First name")]; c.Str() == first {
			return r.ID
		}
	}
	e.t.Fatal("no row", first)
	return ""
}
