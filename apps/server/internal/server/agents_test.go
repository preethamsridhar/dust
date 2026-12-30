package server

// Account agents: an AI column that remembers what it found. A re-run sees the last answer and
// reports what changed, and "NO CHANGE" keeps the cell as it is.

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type memoryResearcher struct {
	mu      sync.Mutex
	prompts []string
	answer  string
}

func (m *memoryResearcher) Research(ctx context.Context, req ResearchRequest) (ResearchResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prompts = append(m.prompts, req.Prompt)
	return ResearchResult{Text: m.answer, Sources: []string{"https://news.example/acme"}}, nil
}

func (m *memoryResearcher) say(a string) { m.mu.Lock(); m.answer = a; m.mu.Unlock() }

func (m *memoryResearcher) last() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prompts[len(m.prompts)-1]
}

func TestAIMemory(t *testing.T) {
	e := newHistoryEnv(t)
	ai := &memoryResearcher{answer: "Raised a Series A in March."}
	e.runner.o.MakeResearcher = func(string) (Researcher, error) { return ai, nil }
	tbl := must(e.store.CreateTable("Accounts"))
	company := must(e.store.AddColumn(tbl.ID, "Company", core.ColumnConfig{Type: "text"}))
	news := must(e.store.AddColumn(tbl.ID, "News", core.ColumnConfig{Type: "ai", Prompt: "Latest news about {{Company}}", Memory: true}))
	plain := must(e.store.AddColumn(tbl.ID, "Plain", core.ColumnConfig{Type: "ai", Prompt: "Latest news about {{Company}}"}))
	rows := must(e.store.AddRows(tbl.ID, []map[string]core.Cell{{company.ID: core.Text("Acme")}}))
	cell := func(col string) core.Cell {
		r, _ := e.store.GetRow(rows[0].ID)
		return r.Cells[col]
	}

	// The first run has nothing to remember.
	start := time.Now()
	e.run(tbl.ID, news.ID, false)
	testutil.Within(t, "a first AI run with memory", time.Since(start), testutil.ColdCall)
	if ai.last() != "Latest news about Acme" {
		t.Fatalf("%q", ai.last())
	}

	// A re-run is told what it found, and NO CHANGE keeps the cell.
	ai.say("NO CHANGE")
	start = time.Now()
	e.run(tbl.ID, news.ID, true)
	testutil.Within(t, "a scheduled re-run with memory", time.Since(start), testutil.ColdCall)
	if p := ai.last(); !strings.Contains(p, "What you found when you last researched this (") || !strings.Contains(p, "Raised a Series A in March.") {
		t.Fatalf("%q", p)
	}
	c := cell(news.ID)
	if c.Str() != "Raised a Series A in March." || c.Status != "done" || c.Meta.CheckedAt == "" || c.Meta.Previous != "" || len(c.Meta.Sources) != 1 {
		t.Fatalf("%+v %+v", c, c.Meta)
	}

	// Something new replaces it, and the old answer is kept as the previous one.
	ai.say("New: hired a VP Sales in December. Earlier: Series A in March.")
	e.run(tbl.ID, news.ID, true)
	c = cell(news.ID)
	if !strings.HasPrefix(c.Str(), "New: hired a VP Sales") || c.Meta.Previous != "Raised a Series A in March." || c.Meta.ChangedAt == "" {
		t.Fatalf("%+v %+v", c, c.Meta)
	}

	// A column without memory asks the same thing every time.
	ai.say("Raised a Series A in March.")
	e.run(tbl.ID, plain.ID, false)
	e.run(tbl.ID, plain.ID, true)
	if ai.last() != "Latest news about Acme" {
		t.Fatalf("%q", ai.last())
	}

	// The option is kept with the column, in its JSON as "memory".
	col := e.call("GET", "/tables/"+tbl.ID, nil)
	if !strings.Contains(col.text, `"memory":true`) {
		t.Fatal(col.text)
	}
}

func TestAIMemoryOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	ops := &Ops{Store: e.store, Bus: NewEventBus()}
	if _, err := ops.TableFromRows("Accounts", []string{"Company"}, [][]string{{"Acme"}}); err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")
	start := time.Now()
	e.call(c, "add_column", map[string]any{"table": "Accounts", "name": "News", "type": "ai", "schedule": "weekly",
		"ai": map[string]any{"prompt": "Latest news about {{Company}}", "memory": true}})
	testutil.Within(t, "add_column with memory", time.Since(start), testutil.ColdCall)
	desc := e.call(c, "describe_table", map[string]any{"table": "Accounts"})
	expectMatch(t, "remembers", desc, map[string]any{"columns": []any{map[string]any{"name": "Company"}, map[string]any{"name": "News", "memory": true, "schedule": "weekly"}}})
}

func TestAIMemoryOverTheAPI(t *testing.T) {
	e := newHistoryEnv(t)
	tbl := must(e.store.CreateTable("Accounts"))
	must(e.store.AddColumn(tbl.ID, "Company", core.ColumnConfig{Type: "text"}))
	start := time.Now()
	res := e.call("POST", "/tables/"+tbl.ID+"/columns", map[string]any{"name": "News", "config": map[string]any{"type": "ai", "prompt": "News about {{Company}}", "webSearch": true, "memory": true, "refresh": "weekly"}})
	testutil.Within(t, "adding a remembering AI column", time.Since(start), testutil.ColdCall)
	if res.status != 201 || !strings.Contains(res.text, `"memory":true`) {
		t.Fatal(res.status, res.text)
	}
	if res := e.call("POST", "/tables/"+tbl.ID+"/columns", map[string]any{"name": "X", "config": map[string]any{"type": "ai", "prompt": "p", "memory": "yes"}}); res.status != 400 || !strings.Contains(res.text, "memory must be true or false") {
		t.Fatal(res.status, res.text)
	}
}

func TestProposalsOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{})
	ops := &Ops{Store: e.store, Bus: NewEventBus()}
	tbl, err := ops.TableFromRows("Accounts", []string{"Company"}, [][]string{{"Acme"}})
	if err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")
	e.call(c, "add_column", map[string]any{"table": "Accounts", "name": "News", "type": "ai", "ai": map[string]any{"prompt": "News about {{Company}}", "memory": true, "approve": true}})
	desc := e.call(c, "describe_table", map[string]any{"table": "Accounts"})
	expectMatch(t, "asks", desc, map[string]any{"columns": []any{map[string]any{"name": "Company"}, map[string]any{"name": "News", "approve": true}}})
	cols, _ := e.store.ListColumns(tbl.ID)
	rows, _ := e.store.ListRows(tbl.ID)
	if err := e.store.SetCell(rows[0].ID, cols[1].ID, core.Cell{Status: "empty", Meta: &core.CellMeta{Proposal: &core.Proposal{Value: "Hired a VP Sales", At: "2026-12-30T00:00:00Z"}}}); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	list := e.call(c, "list_proposals", map[string]any{"table": "Accounts"})
	testutil.Within(t, "list_proposals", time.Since(start), testutil.ColdCall)
	expectMatch(t, "listed", list, map[string]any{"proposals": []any{map[string]any{"row": "Acme", "column": "News", "proposed": "Hired a VP Sales", "row_id": rows[0].ID}}})

	start = time.Now()
	res := e.call(c, "review_proposals", map[string]any{"table": "Accounts", "action": "approve", "column": "News"})
	testutil.Within(t, "review_proposals", time.Since(start), testutil.ColdCall)
	expectMatch(t, "approved", res, map[string]any{"approved": 1.0})
	if r, _ := e.store.GetRow(rows[0].ID); r.Cells[cols[1].ID].Value == nil || *r.Cells[cols[1].ID].Value != "Hired a VP Sales" {
		t.Fatalf("%+v", r.Cells[cols[1].ID])
	}
	if msg := e.fail(c, "review_proposals", map[string]any{"table": "Accounts", "action": "maybe"}); !strings.Contains(msg, "approve") {
		t.Fatal(msg)
	}
}
