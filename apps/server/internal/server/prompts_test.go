package server

// AI columns show their reasoning, and keep earlier versions of their prompt.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// thinkingResearcher answers from the prompt and explains itself when asked to.
type thinkingResearcher struct {
	mu   sync.Mutex
	reqs []ResearchRequest
}

func (r *thinkingResearcher) Research(ctx context.Context, req ResearchRequest) (ResearchResult, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	r.mu.Unlock()
	out := ResearchResult{Text: "Answer to: " + req.Prompt}
	if req.Reasoning {
		out.Reasoning = "Looked up " + req.Prompt
	}
	return out, nil
}

func (r *thinkingResearcher) last() ResearchRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reqs[len(r.reqs)-1]
}

type promptEnv struct {
	caller
	store  *store.Store
	runner *Runner
	ai     *thinkingResearcher
	table  string
	col    string
}

// newPromptEnv makes a table of one company with an AI column made over the API.
func newPromptEnv(t *testing.T, config map[string]any) *promptEnv {
	s := memStore(t)
	settings := NewSettings(s, map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"})
	bus := NewEventBus()
	ai := &thinkingResearcher{}
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, MakeResearcher: func(string) (Researcher, error) { return ai, nil }})
	app := NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus})
	e := &promptEnv{caller: caller{t, app}, store: s, runner: runner, ai: ai}
	tb := must(s.CreateTable("Accounts"))
	company := must(s.AddColumn(tb.ID, "Company", core.ColumnConfig{Type: "text"}))
	must(s.AddRows(tb.ID, []map[string]core.Cell{{company.ID: core.Text("Acme")}}))
	res := e.call("POST", "/tables/"+tb.ID+"/columns", map[string]any{"name": "Funding", "config": config})
	if res.status != 201 {
		t.Fatal(res.status, res.text)
	}
	e.table, e.col = tb.ID, res.obj()["id"].(string)
	return e
}

func (e *promptEnv) runAll() core.Cell {
	e.t.Helper()
	if _, err := e.runner.Run(e.table, e.col, RunOptions{Mode: "all"}); err != nil {
		e.t.Fatal(err)
	}
	e.runner.Wait(e.col)
	rows := must(e.store.ListRows(e.table))
	return rows[0].Cells[e.col]
}

func (e *promptEnv) versions() response {
	e.t.Helper()
	res := e.call("GET", "/tables/"+e.table+"/columns/"+e.col+"/prompts", nil)
	if res.status != 200 {
		e.t.Fatal(res.status, res.text)
	}
	return res
}

func (e *promptEnv) patch(config map[string]any) {
	e.t.Helper()
	if res := e.call("PATCH", "/tables/"+e.table+"/columns/"+e.col, map[string]any{"config": config}); res.status != 200 {
		e.t.Fatal(res.status, res.text)
	}
}

func TestAIReasoning(t *testing.T) {
	t.Run("an AI cell keeps the model's reasoning and the prompt version that filled it", func(t *testing.T) {
		e := newPromptEnv(t, map[string]any{"type": "ai", "prompt": "Funding of {{Company}}"})
		start := time.Now()
		cell := e.runAll()
		testutil.Within(t, "one AI cell, reasoning kept", time.Since(start), 200*time.Millisecond)
		if !e.ai.last().Reasoning {
			t.Fatal("reasoning not asked for")
		}
		if cell.Str() != "Answer to: Funding of Acme" || cell.Meta.Reasoning != "Looked up Funding of Acme" || cell.Meta.PromptVersion != 1 {
			t.Fatalf("%+v %+v", cell, cell.Meta)
		}
	})

	t.Run("a column can turn reasoning off", func(t *testing.T) {
		e := newPromptEnv(t, map[string]any{"type": "ai", "prompt": "Funding of {{Company}}", "reasoning": false})
		col := e.call("GET", "/tables/"+e.table, nil)
		if path(col.obj(), "columns", 1, "config", "reasoning") != false {
			t.Fatal(path(col.obj(), "columns", 1, "config"))
		}
		cell := e.runAll()
		if e.ai.last().Reasoning || cell.Meta.Reasoning != "" {
			t.Fatalf("%+v %+v", e.ai.last(), cell.Meta)
		}
		// Back on: the config no longer says anything about it.
		e.patch(map[string]any{"type": "ai", "prompt": "Funding of {{Company}}"})
		col = e.call("GET", "/tables/"+e.table, nil)
		if _, set := path(col.obj(), "columns", 1, "config").(map[string]any)["reasoning"]; set {
			t.Fatal(path(col.obj(), "columns", 1, "config"))
		}
	})
}

func TestPromptVersions(t *testing.T) {
	t.Run("each change to the prompt, model, effort or web search is a version; other changes are not", func(t *testing.T) {
		e := newPromptEnv(t, map[string]any{"type": "ai", "prompt": "Funding of {{Company}}"})
		e.runAll()
		e.patch(map[string]any{"type": "ai", "prompt": "Funding of {{Company}}", "autoRun": true, "budget": 10})
		e.patch(map[string]any{"type": "ai", "prompt": "Latest round of {{Company}}", "autoRun": true, "budget": 10})
		e.patch(map[string]any{"type": "ai", "prompt": "Latest round of {{Company}}", "autoRun": true, "budget": 10, "webSearch": true, "effort": "low"})

		start := time.Now()
		res := e.versions()
		testutil.Within(t, "listing a column's prompt versions", time.Since(start), 50*time.Millisecond)
		expectMatch(t, "versions, newest first", res.obj(), map[string]any{
			"current": 3,
			"versions": []any{
				map[string]any{"version": 3, "prompt": "Latest round of {{Company}}", "webSearch": true, "effort": "low", "cells": 0, "createdAt": anyString},
				map[string]any{"version": 2, "prompt": "Latest round of {{Company}}", "webSearch": false, "cells": 0},
				map[string]any{"version": 1, "prompt": "Funding of {{Company}}", "webSearch": false, "cells": 1},
			},
		})
		if cell := e.runAll(); cell.Meta.PromptVersion != 3 || e.ai.last().Prompt != "Latest round of Acme" || !e.ai.last().WebSearch {
			t.Fatalf("%+v %+v", cell.Meta, e.ai.last())
		}
		if v := e.versions(); path(v.obj(), "versions", 0, "cells") != 1.0 || path(v.obj(), "versions", 2, "cells") != 0.0 {
			t.Fatal(v.text)
		}
	})

	t.Run("restoring a version makes it the newest one, and keeps the column's other settings", func(t *testing.T) {
		e := newPromptEnv(t, map[string]any{"type": "ai", "prompt": "Funding of {{Company}}", "model": "claude-sonnet-5-5"})
		e.patch(map[string]any{"type": "ai", "prompt": "Latest round of {{Company}}", "autoRun": true, "budget": 25})

		start := time.Now()
		res := e.call("POST", "/tables/"+e.table+"/columns/"+e.col+"/prompts/1/restore", nil)
		testutil.Within(t, "restoring a prompt version", time.Since(start), 50*time.Millisecond)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "the column after a restore", res.obj(), map[string]any{
			"id": e.col, "config": map[string]any{"type": "ai", "prompt": "Funding of {{Company}}", "model": "claude-sonnet-5-5", "autoRun": true, "budget": 25},
		})
		expectMatch(t, "a restore is a new version", e.versions().obj(), map[string]any{
			"current": 3,
			"versions": []any{
				map[string]any{"version": 3, "prompt": "Funding of {{Company}}", "model": "claude-sonnet-5-5", "restoredFrom": 1},
				map[string]any{"version": 2},
				map[string]any{"version": 1},
			},
		})
		if cell := e.runAll(); cell.Meta.PromptVersion != 3 || e.ai.last().Model != "claude-sonnet-5-5" {
			t.Fatalf("%+v %+v", cell.Meta, e.ai.last())
		}
		// Restoring the version in use changes nothing.
		if res := e.call("POST", "/tables/"+e.table+"/columns/"+e.col+"/prompts/3/restore", nil); res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		if v := e.versions(); path(v.obj(), "current") != 3.0 {
			t.Fatal(v.text)
		}
	})

	t.Run("an AI column from before versions were kept starts at version 1", func(t *testing.T) {
		e := newPromptEnv(t, map[string]any{"type": "ai", "prompt": "Funding of {{Company}}"})
		if _, err := e.store.DB.Exec("DELETE FROM prompt_versions"); err != nil {
			t.Fatal(err)
		}
		expectMatch(t, "a column with no saved versions", e.versions().obj(), map[string]any{
			"current": 1, "versions": []any{map[string]any{"version": 1, "prompt": "Funding of {{Company}}"}},
		})
		if cell := e.runAll(); cell.Meta.PromptVersion != 1 {
			t.Fatalf("%+v", cell.Meta)
		}
	})

	t.Run("refuses what isn't there", func(t *testing.T) {
		e := newPromptEnv(t, map[string]any{"type": "ai", "prompt": "Funding of {{Company}}"})
		for _, c := range []struct {
			method, path string
			status       int
			want         string
		}{
			{"POST", "/columns/" + e.col + "/prompts/9/restore", 404, "no prompt version 9"},
			{"POST", "/columns/" + e.col + "/prompts/x/restore", 404, "no prompt version x"},
			{"GET", "/columns/col_nope/prompts", 404, ""},
		} {
			res := e.call(c.method, "/tables/"+e.table+c.path, nil)
			if res.status != c.status || !strings.Contains(res.text, c.want) {
				t.Fatal(c.path, res.status, res.text)
			}
		}
		cols := must(e.store.ListColumns(e.table))
		if res := e.call("GET", "/tables/"+e.table+"/columns/"+cols[0].ID+"/prompts", nil); res.status != 400 || !strings.Contains(res.text, "only AI columns have prompt versions") {
			t.Fatal(res.status, res.text)
		}
	})
}
