package server

import (
	"encoding/json"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type championEnv struct {
	caller
	ops      *Ops
	tracker  *ChampionTracker
	table    string
	cols     map[string]string
	rows     []string
	jobCol   string
	settings *Settings
}

// newChampionEnv makes a table of customers with a job-change column; champions sets where
// movers are added ("" for the same table, nil for nowhere).
func newChampionEnv(t *testing.T, champions map[string]any) championEnv {
	t.Helper()
	s := memStore(t)
	settings := NewSettings(s, map[string]string{})
	bus := NewEventBus()
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus})
	ops := &Ops{Store: s, Runner: runner, Bus: bus}
	table, err := ops.TableFromRows("Customers", []string{"First name", "Last name", "LinkedIn URL", "Company", "Company domain", "Title", "Email"}, [][]string{
		{"Ada", "Lovelace", "https://www.linkedin.com/in/ada", "Acme", "acme.example", "VP Sales", "ada@acme.example"},
		{"Alan", "Turing", "", "Acme", "acme.example", "CTO", "alan@acme.example"},
	})
	if err != nil {
		t.Fatal(err)
	}
	columns, _ := s.ListColumns(table.ID)
	cols := map[string]string{}
	for _, c := range columns {
		cols[c.Name] = c.ID
	}
	c := caller{t, NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus})}
	signal := map[string]any{"when": "changed"}
	if champions != nil {
		signal["champions"] = champions
	}
	res := c.call("POST", "/tables/"+table.ID+"/columns", map[string]any{"name": "Current company", "config": map[string]any{
		"type": "enrich", "recipe": "person_profile", "output": "company_name", "providers": []string{"apollo"}, "refresh": "weekly", "signal": signal,
		"inputs": map[string]any{"first_name": cols["First name"], "last_name": cols["Last name"], "domain": cols["Company domain"], "linkedin_url": cols["LinkedIn URL"]},
	}})
	if res.status != 201 {
		t.Fatal(res.status, res.text)
	}
	rows, _ := s.ListRows(table.ID)
	ids := []string{rows[0].ID, rows[1].ID}
	return championEnv{caller: c, ops: ops, tracker: &ChampionTracker{Ops: ops}, table: table.ID, cols: cols, rows: ids, jobCol: path(res.json, "id").(string), settings: settings}
}

// move records that the person in row i went from Acme to company, as a weekly re-check would.
func (e championEnv) move(i int, company string, fields map[string]string) SignalInput {
	e.t.(*testing.T).Helper()
	v := company
	cell := core.Cell{Value: &v, Status: "done", Meta: &core.CellMeta{Provider: "apollo", Previous: "Acme", Fields: fields}}
	if err := e.ops.Store.SetCell(e.rows[i], e.jobCol, cell); err != nil {
		e.t.Fatal(err)
	}
	return SignalInput{TableID: e.table, ColumnID: e.jobCol, RowID: e.rows[i], Previous: "Acme", Value: company, At: "2026-12-30T09:00:00Z"}
}

func (e championEnv) rowsOf(table string) []map[string]string {
	cols, _ := e.ops.Store.ListColumns(table)
	rows, _ := e.ops.Store.ListRows(table)
	var out []map[string]string
	for _, r := range rows {
		m := map[string]string{}
		for _, c := range cols {
			cell := r.Cells[c.ID]
			if v := cell.Str(); v != "" {
				m[c.Name] = v
			}
		}
		out = append(out, m)
	}
	return out
}

func TestChampionTracking(t *testing.T) {
	t.Run("a champion who moves is added at the new company, in the same table", func(t *testing.T) {
		e := newChampionEnv(t, map[string]any{})
		in := e.move(0, "Initech", map[string]string{"company_domain": "initech.example", "title": "Head of Sales", "linkedin_url": "https://www.linkedin.com/in/ada"})
		start := time.Now()
		added, err := e.tracker.Track(in)
		testutil.Within(t, "adding a champion row", time.Since(start), testutil.ColdCall)
		if err != nil || !added {
			t.Fatal(added, err)
		}
		rows := e.rowsOf(e.table)
		if len(rows) != 3 {
			t.Fatal(rows)
		}
		// Who they are carries over; the old work email doesn't; the new company is filled in, and
		// the job-change column already reads Initech so next week's check doesn't fire again.
		sameJSON(t, "champion", rows[2], map[string]string{
			"First name": "Ada", "Last name": "Lovelace", "LinkedIn URL": "https://www.linkedin.com/in/ada",
			"Company": "Initech", "Company domain": "initech.example", "Title": "Head of Sales", "Current company": "Initech",
			"Previous company": "Acme",
		})
		// The same move again adds nothing.
		if again, _ := e.tracker.Track(in); again {
			t.Fatal("added twice")
		}
		if len(e.rowsOf(e.table)) != 3 {
			t.Fatal("a duplicate row")
		}
	})

	t.Run("into another table, made to fit", func(t *testing.T) {
		e := newChampionEnv(t, nil)
		target, err := e.ops.TableFromRows("Champions", []string{"First name", "Last name", "Company"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		e2 := newChampionEnvOn(t, e, map[string]any{"table": target.ID})
		in := e2.move(1, "Globex", map[string]string{"company_domain": "globex.example"})
		if added, err := e2.tracker.Track(in); err != nil || !added {
			t.Fatal(added, err)
		}
		// Without a LinkedIn URL the person is matched by name and company. Their old title stays behind:
		// it is no guide to the new job.
		sameJSON(t, "champions", e2.rowsOf(target.ID), []map[string]string{{
			"First name": "Alan", "Last name": "Turing", "Company": "Globex", "Company domain": "globex.example", "Previous company": "Acme",
		}})
	})

	t.Run("columns without champion tracking add nothing", func(t *testing.T) {
		e := newChampionEnv(t, nil)
		if added, err := e.tracker.Track(e.move(0, "Initech", nil)); err != nil || added {
			t.Fatal(added, err)
		}
		if len(e.rowsOf(e.table)) != 2 {
			t.Fatal("added a row")
		}
	})

	t.Run("only a job-change column can track champions", func(t *testing.T) {
		e := newChampionEnv(t, nil)
		res := e.call("POST", "/tables/"+e.table+"/columns", map[string]any{"name": "Current title", "config": map[string]any{
			"type": "enrich", "recipe": "person_profile", "output": "title", "providers": []string{"apollo"}, "refresh": "weekly",
			"signal": map[string]any{"when": "changed", "champions": map[string]any{}},
			"inputs": map[string]any{"first_name": e.cols["First name"], "last_name": e.cols["Last name"], "domain": e.cols["Company domain"]},
		}})
		if res.status != 400 || path(res.json, "error") != "signal: champion tracking needs a job-change column (Enrich person, company name)" {
			t.Fatal(res.status, res.text)
		}
		bad := e.call("POST", "/tables/"+e.table+"/columns", map[string]any{"name": "Moves", "config": map[string]any{
			"type": "enrich", "recipe": "person_profile", "output": "company_name", "providers": []string{"apollo"}, "refresh": "weekly",
			"signal": map[string]any{"when": "changed", "champions": map[string]any{"table": 7}},
			"inputs": map[string]any{"first_name": e.cols["First name"], "last_name": e.cols["Last name"], "domain": e.cols["Company domain"]},
		}})
		if bad.status != 400 || path(bad.json, "error") != "signal: champions.table must be a table id" {
			t.Fatal(bad.status, bad.text)
		}
	})
}

// newChampionEnvOn adds a second job-change column with the given champion rule to e's table.
func newChampionEnvOn(t *testing.T, e championEnv, champions map[string]any) championEnv {
	t.Helper()
	res := e.call("PATCH", "/tables/"+e.table+"/columns/"+e.jobCol, map[string]any{"config": map[string]any{
		"type": "enrich", "recipe": "person_profile", "output": "company_name", "providers": []string{"apollo"}, "refresh": "weekly",
		"signal": map[string]any{"when": "changed", "champions": champions},
		"inputs": map[string]any{"first_name": e.cols["First name"], "last_name": e.cols["Last name"], "domain": e.cols["Company domain"], "linkedin_url": e.cols["LinkedIn URL"]},
	}})
	if res.status != 200 {
		t.Fatal(res.status, res.text)
	}
	return e
}

func sameJSON(t *testing.T, what string, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Fatalf("%s: got %s, want %s", what, g, w)
	}
}

func TestChampionTrackingReviewed(t *testing.T) {
	t.Run("moving back to the company the row already shows adds nothing", func(t *testing.T) {
		e := newChampionEnv(t, map[string]any{})
		if added, err := e.tracker.Track(e.move(0, "Initech", map[string]string{"company_domain": "initech.example"})); err != nil || !added {
			t.Fatal(added, err)
		}
		// Back to Acme, which her own row still lists as her company.
		back := e.move(0, "Acme", nil)
		back.Previous = "Initech"
		if added, err := e.tracker.Track(back); err != nil || added {
			t.Fatal("added at her old company again", added, err)
		}
		if n := len(e.rowsOf(e.table)); n != 3 {
			t.Fatal(n)
		}
	})

	t.Run("the same move signalled at once is added once", func(t *testing.T) {
		e := newChampionEnv(t, map[string]any{})
		in := e.move(0, "Initech", nil)
		var wg sync.WaitGroup
		var added atomic.Int32
		start := time.Now()
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if ok, err := e.tracker.Track(in); err == nil && ok {
					added.Add(1)
				}
			}()
		}
		wg.Wait()
		testutil.Within(t, "8 simultaneous champion checks", time.Since(start), 2*testutil.ColdCall)
		if added.Load() != 1 || len(e.rowsOf(e.table)) != 3 {
			t.Fatal(added.Load(), len(e.rowsOf(e.table)))
		}
	})

	t.Run("the signal hub adds champions in the background", func(t *testing.T) {
		e := newChampionEnv(t, map[string]any{})
		hub := &SignalHub{Store: e.ops.Store, Bus: e.ops.Bus, Settings: e.settings, Champions: e.tracker}
		start := time.Now()
		hub.Record(e.move(0, "Initech", nil))
		testutil.Within(t, "recording a signal", time.Since(start), testutil.ColdCall)
		hub.Flush()
		if n := len(e.rowsOf(e.table)); n != 3 {
			t.Fatal(n)
		}
	})

	t.Run("only job-change columns keep the provider's other fields", func(t *testing.T) {
		got, took := testutil.Fastest(3, func() []bool {
			return []bool{
				keepsProviderFields(core.ColumnConfig{Type: "enrich", Recipe: "person_profile", Output: "company_name"}),
				keepsProviderFields(core.ColumnConfig{Type: "enrich", Recipe: "company_profile", Output: "description"}),
				keepsProviderFields(core.ColumnConfig{Type: "enrich", Recipe: "person_profile", Output: "title"}),
			}
		})
		testutil.Within(t, "keepsProviderFields", took, time.Millisecond)
		sameJSON(t, "keeps", got, []bool{true, false, false})
	})
}

func TestChampionTrackingJobColumnIsTheCompany(t *testing.T) {
	// No other company column: the job-change column ("Company name") is the row's company.
	e := newChampionEnv(t, map[string]any{})
	for id, name := range map[string]string{e.cols["Company"]: "Employer when added", e.jobCol: "Company name"} {
		if res := e.call("PATCH", "/tables/"+e.table+"/columns/"+id, map[string]any{"name": name}); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
	}
	start := time.Now()
	added, err := e.tracker.Track(e.move(0, "Initech", nil))
	testutil.Within(t, "tracking a move", time.Since(start), testutil.ColdCall)
	if err != nil || !added {
		t.Fatal("her own row, which now shows Initech, counted as already there", added, err)
	}
	if n := len(e.rowsOf(e.table)); n != 3 {
		t.Fatal(n)
	}
}
