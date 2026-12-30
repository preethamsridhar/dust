package server

// Find and merge duplicate rows: rows whose chosen columns hold the same value once case, spaces,
// "www." and URL paths are set aside. Merging keeps each group's first row, fills its empty cells
// from the others and deletes them.

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Fictional people only.
const peopleCSV = "Name,Email,Website,Phone\n" +
	"Ada Lovelace,ada@acme.example,https://www.acme.example/about,\n" +
	"ADA  LOVELACE , Ada@Acme.example ,acme.example,+1 555 0100\n" +
	"Grace Hopper,grace@globex.example,globex.example,\n" +
	"Alan Turing,,initech.example,\n" +
	"Alan Turing,alan@other.example,,+44 20 0000\n"

func TestDuplicates(t *testing.T) {
	setup := func(t *testing.T) (*appEnv, imported) {
		e := newAppEnv(t, "", nil)
		return e, e.importCSV("People", peopleCSV)
	}
	ids := func(e *appEnv, tb imported) []string {
		var out []string
		for _, r := range must(e.store.ListRows(tb.id)) {
			out = append(out, r.ID)
		}
		return out
	}
	find := func(e *appEnv, tb imported, cols ...string) response {
		var colIDs []string
		for _, c := range cols {
			colIDs = append(colIDs, tb.col(c))
		}
		return e.call("POST", "/tables/"+tb.id+"/duplicates", map[string]any{"columns": colIDs})
	}

	t.Run("finds rows that match once case, spaces, www and URL paths are set aside", func(t *testing.T) {
		e, tb := setup(t)
		r := ids(e, tb)
		start := time.Now()
		res := find(e, tb, "Email")
		testutil.Within(t, "finding duplicates in 5 rows", time.Since(start), 50*time.Millisecond)
		expectMatch(t, "by email", res.obj(), map[string]any{"groups": []any{map[string]any{"rows": []any{r[0], r[1]}, "keep": r[0], "fills": 1, "conflicts": []any{}}}, "duplicates": 1})
		expectMatch(t, "by website", find(e, tb, "Website").obj(), map[string]any{"duplicates": 1, "groups": []any{map[string]any{"rows": []any{r[0], r[1]}}}})
		// By name, Alan's two rows disagree on nothing (one side is empty each time).
		expectMatch(t, "by name", find(e, tb, "Name").obj(), map[string]any{"duplicates": 2, "groups": []any{
			map[string]any{"rows": []any{r[0], r[1]}, "fills": 1},
			map[string]any{"rows": []any{r[3], r[4]}, "fills": 2, "conflicts": []any{}},
		}})
		// Several columns: every one must be filled and match.
		expectMatch(t, "by name and email", find(e, tb, "Name", "Email").obj(), map[string]any{"duplicates": 1, "groups": []any{map[string]any{"rows": []any{r[0], r[1]}}}})
	})

	t.Run("the preview names values that merging would drop", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importCSV("People", "Name,Email\nAda,ada@acme.example\nada,ada@other.example\nAda,\n")
		r := ids(e, tb)
		expectMatch(t, "conflict", find(e, tb, "Name").obj(), map[string]any{"duplicates": 2, "groups": []any{map[string]any{
			"rows": []any{r[0], r[1], r[2]}, "keep": r[0], "fills": 0,
			"conflicts": []any{map[string]any{"rowId": r[1], "columnId": tb.col("Email"), "kept": "ada@acme.example", "dropped": "ada@other.example"}},
		}}})
	})

	t.Run("merging keeps each group's first row, fills its gaps, and deletes the rest", func(t *testing.T) {
		e, tb := setup(t)
		r := ids(e, tb)
		events := e.events(tb.id)
		start := time.Now()
		res := e.call("POST", "/tables/"+tb.id+"/duplicates/merge", map[string]any{"columns": []string{tb.col("Name")}})
		testutil.Within(t, "merging 2 groups", time.Since(start), 100*time.Millisecond)
		expectMatch(t, "merged", res.obj(), map[string]any{"groups": 2, "removed": 2, "filled": 3, "conflicts": 0})
		if got := ids(e, tb); strings.Join(got, ",") != strings.Join([]string{r[0], r[2], r[3]}, ",") {
			t.Fatalf("rows left: %v", got)
		}
		expectMatch(t, "ada", e.cell(r[0], tb.col("Phone")), map[string]any{"value": "+1 555 0100"})
		expectMatch(t, "alan email", e.cell(r[3], tb.col("Email")), map[string]any{"value": "alan@other.example"})
		expectMatch(t, "alan phone", e.cell(r[3], tb.col("Phone")), map[string]any{"value": "+44 20 0000"})
		expectMatch(t, "alan website kept", e.cell(r[3], tb.col("Website")), map[string]any{"value": "initech.example"})
		reloaded := false
		for _, ev := range events() {
			reloaded = reloaded || ev.Type == "reload"
		}
		if !reloaded {
			t.Fatal("open tabs weren't told to reload")
		}
		// Nothing left to merge.
		expectMatch(t, "again", e.call("POST", "/tables/"+tb.id+"/duplicates/merge", map[string]any{"columns": []string{tb.col("Name")}}).obj(), map[string]any{"groups": 0, "removed": 0})
	})

	t.Run("merges only the groups asked for, when given", func(t *testing.T) {
		e, tb := setup(t)
		r := ids(e, tb)
		res := e.call("POST", "/tables/"+tb.id+"/duplicates/merge", map[string]any{"columns": []string{tb.col("Name")}, "groups": [][]string{{r[3], r[4]}}})
		expectMatch(t, "one group", res.obj(), map[string]any{"groups": 1, "removed": 1})
		if len(ids(e, tb)) != 4 {
			t.Fatal("merged more than asked")
		}
		// A group that isn't one any more (or never was) is refused, and nothing is deleted.
		for _, g := range [][]string{{r[0], r[2]}, {r[0]}, {r[0], "row_nope"}} {
			res := e.call("POST", "/tables/"+tb.id+"/duplicates/merge", map[string]any{"columns": []string{tb.col("Name")}, "groups": [][]string{g}})
			if res.status != 409 || !strings.Contains(res.text, "those rows are no longer duplicates: look again") {
				t.Fatal(g, res.status, res.text)
			}
		}
		// Groups in the wrong shape, or the same group twice, are refused rather than read as "all".
		for _, groups := range []any{"all", []any{"x"}, [][]string{{r[0], r[1]}, {r[1], r[0]}}} {
			res := e.call("POST", "/tables/"+tb.id+"/duplicates/merge", map[string]any{"columns": []string{tb.col("Name")}, "groups": groups})
			if res.status != 400 && res.status != 409 {
				t.Fatal(groups, res.status, res.text)
			}
		}
		if len(ids(e, tb)) != 4 {
			t.Fatal("a refused merge deleted rows")
		}
	})

	t.Run("columns are checked, and nothing merges while a column runs", func(t *testing.T) {
		e, tb := setup(t)
		for body, want := range map[string]string{
			`{}`:                        "pick the columns that identify a duplicate",
			`{"columns": []}`:           "pick the columns that identify a duplicate",
			`{"columns": ["col_nope"]}`: "no column col_nope in People",
			`{"columns": "Email"}`:      "columns must be a list of column ids",
		} {
			for _, p := range []string{"/duplicates", "/duplicates/merge"} {
				res := e.call("POST", "/tables/"+tb.id+p, jsonRaw(body))
				if res.status != 400 || !strings.Contains(res.text, want) {
					t.Fatal(p, body, res.status, res.text)
				}
			}
		}
		// A run in progress on a column of the table.
		col := e.addColumn(tb.id, "Busy", map[string]any{"type": "text"})
		ctx, cancel := context.WithCancel(context.Background())
		e.runner.mu.Lock()
		e.runner.jobs[col] = &job{ctx: ctx, cancel: cancel, end: make(chan struct{})}
		e.runner.mu.Unlock()
		t.Cleanup(func() {
			e.runner.mu.Lock()
			delete(e.runner.jobs, col)
			e.runner.mu.Unlock()
			cancel()
		})
		res := e.call("POST", "/tables/"+tb.id+"/duplicates/merge", map[string]any{"columns": []string{tb.col("Name")}})
		if res.status != 409 || !strings.Contains(res.text, "Busy is running: merge when it has finished") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("finds duplicates among 10,000 rows quickly, and merges 1,000 groups in under a second", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		var b strings.Builder
		b.WriteString("Email,Phone\n")
		for i := range 10_000 {
			if i%10 == 9 {
				fmt.Fprintf(&b, " Person%d@Example.com ,+1 555 %04d\n", i-1, i)
			} else {
				fmt.Fprintf(&b, "person%d@example.com,\n", i)
			}
		}
		tb := e.importCSV("Big", b.String())
		start := time.Now()
		res := find(e, tb, "Email")
		testutil.Within(t, "finding 1,000 groups among 10,000 rows", time.Since(start), 300*time.Millisecond)
		expectMatch(t, "found", res.obj(), map[string]any{"duplicates": 1000, "more": 500})
		start = time.Now()
		merged := e.call("POST", "/tables/"+tb.id+"/duplicates/merge", map[string]any{"columns": []string{tb.col("Email")}})
		testutil.Within(t, "merging 1,000 groups", time.Since(start), time.Second)
		expectMatch(t, "merged", merged.obj(), map[string]any{"groups": 1000, "removed": 1000, "filled": 1000})
		if n := len(must(e.store.ListRows(tb.id))); n != 9000 {
			t.Fatal(n)
		}
	})
}

// jsonRaw sends body as written (a string body would go as CSV).
func jsonRaw(body string) any { return rawJSON(body) }

type rawJSON string

func (r rawJSON) MarshalJSON() ([]byte, error) { return []byte(r), nil }

func TestDuplicatesOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	c := e.connect("", "")
	e.call(c, "create_table", map[string]any{"name": "People", "columns": []string{"Name", "Website", "Phone"}})
	e.call(c, "write_rows", map[string]any{"table": "People", "rows": []any{
		map[string]any{"Name": "Ada", "Website": "https://www.acme.example/about"},
		map[string]any{"Name": "Ada L.", "Website": "acme.example", "Phone": "+1 555 0100"},
		map[string]any{"Name": "Grace", "Website": "globex.example"},
	}})
	start := time.Now()
	found := e.call(c, "find_duplicates", map[string]any{"table": "People", "columns": []string{"website"}})
	testutil.Within(t, "find_duplicates over MCP", time.Since(start), 100*time.Millisecond)
	expectMatch(t, "found", found, map[string]any{"groups": 1, "duplicate_rows": 1, "shown": []any{map[string]any{
		"fills": 1, "conflicts": []any{map[string]any{"column": "Name", "kept": "Ada", "dropped": "Ada L."}},
	}}})
	merged := e.call(c, "merge_duplicates", map[string]any{"table": "People", "columns": []string{"Website"}})
	expectMatch(t, "merged", merged, map[string]any{"groups_merged": 1, "rows_removed": 1, "cells_filled": 1, "values_dropped": 1})
	mustMatch(t, "unknown column", e.fail(c, "find_duplicates", map[string]any{"table": "People", "columns": []string{"Email"}}), `Email`)
}

func TestDupKey(t *testing.T) {
	for in, want := range map[string]string{
		" Ada@Acme.example ":             "ada@acme.example",
		"https://www.acme.example/about": "acme.example",
		"www.acme.example":               "acme.example",
		"acme.example/about":             "acme.example",
		"ACME.example/":                  "acme.example",
		"Ada  Lovelace ":                 "ada lovelace",
		"+1 555 0100":                    "+1 555 0100",
		"1/2":                            "1/2",
		"4.5/5":                          "4.5/5",
		"4.5/10":                         "4.5/10",
		"v1.2/beta":                      "v1.2/beta",
		"sub.acme.co.uk/team":            "sub.acme.co.uk",
		"":                               "",
	} {
		if got := dupKey(in); got != want {
			t.Errorf("dupKey(%q) = %q, want %q", in, got, want)
		}
	}
	_, took := testutil.Fastest(5, func() string {
		k := ""
		for range 100_000 {
			k = dupKey("https://www.acme.example/about")
		}
		return k
	})
	testutil.Within(t, "100,000 keys", took, 150*time.Millisecond)
}
