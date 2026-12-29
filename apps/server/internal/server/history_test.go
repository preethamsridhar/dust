package server

// Per-cell run history: every run, scheduled re-run and hand edit of a column that runs is kept
// (the last 20 per cell), so you can see what a cell said before and what each run cost.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type scriptedResearcher struct {
	mu     sync.Mutex
	answer string
}

func (s *scriptedResearcher) Research(ctx context.Context, req ResearchRequest) (ResearchResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.answer == "boom" {
		return ResearchResult{}, errors.New("model overloaded")
	}
	return ResearchResult{Text: s.answer}, nil
}

func (s *scriptedResearcher) say(a string) {
	s.mu.Lock()
	s.answer = a
	s.mu.Unlock()
}

type historyEnv struct {
	caller
	store  *store.Store
	runner *Runner
	ai     *scriptedResearcher
}

func newHistoryEnv(t *testing.T) *historyEnv {
	s := memStore(t)
	settings := NewSettings(s, map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"})
	bus := NewEventBus()
	ai := &scriptedResearcher{answer: "Series A"}
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, MakeResearcher: func(string) (Researcher, error) { return ai, nil }})
	app := NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus})
	return &historyEnv{caller{t, app}, s, runner, ai}
}

type madeTable struct {
	t           core.Table
	company, ai core.Column
	row         core.Row
}

func (e *historyEnv) make() madeTable {
	t := must(e.store.CreateTable("Accounts"))
	company := must(e.store.AddColumn(t.ID, "Company", core.ColumnConfig{Type: "text"}))
	ai := must(e.store.AddColumn(t.ID, "Funding", core.ColumnConfig{Type: "ai", Prompt: "Funding of {{Company}}"}))
	rows := must(e.store.AddRows(t.ID, []map[string]core.Cell{{company.ID: core.Text("Acme")}}))
	return madeTable{t, company, ai, rows[0]}
}

func (e *historyEnv) run(tableID, colID string, refresh bool) {
	if _, err := e.runner.Run(tableID, colID, RunOptions{Mode: "all", Refresh: refresh}); err != nil {
		panic(err)
	}
	e.runner.Wait(colID)
}

func TestHistory(t *testing.T) {
	t.Run("cell run history > keeps each run, re-run and hand edit, newest first, with how long it took", func(t *testing.T) {
		e := newHistoryEnv(t)
		m := e.make()
		e.run(m.t.ID, m.ai.ID, false)
		e.ai.say("boom")
		e.run(m.t.ID, m.ai.ID, false)
		e.ai.say("Series B")
		e.run(m.t.ID, m.ai.ID, true)
		e.call("PATCH", "/tables/"+m.t.ID+"/rows/"+m.row.ID, map[string]any{"columnId": m.ai.ID, "value": "Series C (checked)"})
		// Typing in a text column isn't a run: nothing to keep.
		e.call("PATCH", "/tables/"+m.t.ID+"/rows/"+m.row.ID, map[string]any{"columnId": m.company.ID, "value": "Acme Inc"})

		start := time.Now()
		res := e.call("GET", "/tables/"+m.t.ID+"/rows/"+m.row.ID+"/history?column="+m.ai.ID, nil)
		testutil.Within(t, "history request", time.Since(start), testutil.ColdCall)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		runs, _ := res.obj()["runs"].([]any)
		var got []string
		for _, r := range runs {
			got = append(got, fmt.Sprint(path(r, "kind"), " ", path(r, "status"), " ", path(r, "value")))
		}
		want := []string{"edit done Series C (checked)", "refresh done Series B", "run error <nil>", "run done Series A"}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Fatalf("runs %q", got)
		}
		if path(runs, 0, "provider") != "manual" || path(runs, 1, "provider") != "claude" {
			t.Fatal(res.text)
		}
		if e, _ := path(runs, 2, "error").(string); !strings.Contains(e, "overloaded") {
			t.Fatal(res.text)
		}
		for _, r := range runs[1:] {
			if _, ok := path(r, "ms").(float64); !ok {
				t.Fatalf("no ms in %v", r)
			}
		}
		other := e.call("GET", "/tables/"+m.t.ID+"/rows/"+m.row.ID+"/history?column="+m.company.ID, nil)
		if l, ok := other.obj()["runs"].([]any); !ok || len(l) != 0 {
			t.Fatal(other.text)
		}
	})

	t.Run("cell run history > keeps the last 20 runs per cell", func(t *testing.T) {
		e := newHistoryEnv(t)
		m := e.make()
		for i := range 25 {
			at := time.Date(2026, 1, 1, 0, i, 0, 0, time.UTC).Format("2006-01-02T15:04:05.000Z")
			if err := e.store.LogCellRun(m.row.ID, m.ai.ID, core.CellRun{At: at, Kind: "run", Status: "done", Value: sp(fmt.Sprintf("v%d", i))}); err != nil {
				t.Fatal(err)
			}
		}
		runs := must(e.store.ListCellRuns(m.row.ID, m.ai.ID))
		if len(runs) != 20 || *runs[0].Value != "v24" || *runs[19].Value != "v5" {
			t.Fatalf("%d runs", len(runs))
		}
	})

	t.Run("cell run history > goes away with its row or column", func(t *testing.T) {
		e := newHistoryEnv(t)
		m := e.make()
		e.run(m.t.ID, m.ai.ID, false)
		if n := len(must(e.store.ListCellRuns(m.row.ID, m.ai.ID))); n != 1 {
			t.Fatal(n)
		}
		e.call("DELETE", "/tables/"+m.t.ID+"/columns/"+m.ai.ID, nil)
		if n := len(must(e.store.ListCellRuns(m.row.ID, m.ai.ID))); n != 0 {
			t.Fatal(n)
		}
		other := must(e.store.AddColumn(m.t.ID, "Other", core.ColumnConfig{Type: "ai", Prompt: "{{Company}}"}))
		e.run(m.t.ID, other.ID, false)
		e.call("DELETE", "/tables/"+m.t.ID+"/rows", map[string]any{"ids": []string{m.row.ID}})
		if n := len(must(e.store.ListCellRuns(m.row.ID, other.ID))); n != 0 {
			t.Fatal(n)
		}
	})

	t.Run("cell run history > refuses a row or column from another table", func(t *testing.T) {
		e := newHistoryEnv(t)
		a, b := e.make(), e.make()
		if s := e.call("GET", "/tables/"+a.t.ID+"/rows/"+b.row.ID+"/history?column="+a.ai.ID, nil).status; s != 404 {
			t.Fatal(s)
		}
		if s := e.call("GET", "/tables/"+a.t.ID+"/rows/"+a.row.ID+"/history?column="+b.ai.ID, nil).status; s != 404 {
			t.Fatal(s)
		}
	})

	t.Run("cell run history > records a run in well under a millisecond, and reads a cell's history in under 5 ms", func(t *testing.T) {
		e := newHistoryEnv(t)
		m := e.make()
		i := 0
		ms := 3.0
		_, write := testutil.Fastest(3, func() error {
			for range 500 {
				i++
				if err := e.store.LogCellRun(m.row.ID, m.ai.ID, core.CellRun{At: store.NowISO(), Kind: "run", Status: "done", Value: sp(fmt.Sprintf("v%d", i)), Ms: &ms}); err != nil {
					return err
				}
			}
			return nil
		})
		testutil.Within(t, "per recorded run", write/500, 500*time.Microsecond)
		runs, read := testutil.Fastest(5, func() []core.CellRun { return must(e.store.ListCellRuns(m.row.ID, m.ai.ID)) })
		if len(runs) != 20 {
			t.Fatal(len(runs))
		}
		testutil.Within(t, "read a cell's history", read, 5*time.Millisecond)
	})
}
