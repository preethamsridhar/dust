package server

// Account agents, part two: with "Ask before changing" on, an AI column's new answers wait as proposals
// beside the value until someone approves or rejects them, so nothing reaches formulas, auto-run
// columns or a CRM push unapproved.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestProposals(t *testing.T) {
	e := newHistoryEnv(t)
	ai := &memoryResearcher{answer: "Raised a Series A in March."}
	e.runner.o.MakeResearcher = func(string) (Researcher, error) { return ai, nil }
	tbl := must(e.store.CreateTable("Accounts"))
	company := must(e.store.AddColumn(tbl.ID, "Company", core.ColumnConfig{Type: "text"}))
	news := must(e.store.AddColumn(tbl.ID, "News", core.ColumnConfig{Type: "ai", Prompt: "Latest news about {{Company}}", Memory: true, Approve: true}))
	echo := must(e.store.AddColumn(tbl.ID, "Echo", core.ColumnConfig{Type: "formula", Op: "template", Template: "{{News}}"}))
	rows := must(e.store.AddRows(tbl.ID, []map[string]core.Cell{{company.ID: core.Text("Acme")}, {company.ID: core.Text("Globex")}}))
	cell := func(row int, col string) core.Cell {
		r, _ := e.store.GetRow(rows[row].ID)
		return r.Cells[col]
	}
	list := func() []any {
		t.Helper()
		start := time.Now()
		res := e.call("GET", "/tables/"+tbl.ID+"/proposals", nil)
		testutil.Within(t, "listing proposed changes", time.Since(start), testutil.ColdCall)
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		p, _ := res.obj()["proposals"].([]any)
		return p
	}

	// The first answers wait: the cells stay empty, and so does the formula reading them.
	e.run(tbl.ID, news.ID, false)
	if c := cell(0, news.ID); c.Str() != "" || c.Meta == nil || c.Meta.Proposal == nil || c.Meta.Proposal.Value != "Raised a Series A in March." || len(c.Meta.Proposal.Sources) != 1 {
		t.Fatalf("%+v", c)
	}
	if c := cell(0, echo.ID); c.Str() != "" {
		t.Fatal("a formula read an unapproved answer")
	}
	p := list()
	if len(p) != 2 {
		t.Fatal(p)
	}
	expectMatch(t, "proposal", p[0], map[string]any{"rowId": rows[0].ID, "columnId": news.ID, "column": "News", "row": "Acme", "current": nil, "proposed": "Raised a Series A in March."})

	// Approving one writes it, as its own history entry, and formulas follow.
	start := time.Now()
	res := e.call("POST", "/tables/"+tbl.ID+"/proposals", map[string]any{"action": "approve", "cells": []any{map[string]any{"rowId": rows[0].ID, "columnId": news.ID}}})
	testutil.Within(t, "approving a change", time.Since(start), testutil.ColdCall)
	expectMatch(t, "approved", res.obj(), map[string]any{"approved": 1.0})
	if c := cell(0, news.ID); c.Str() != "Raised a Series A in March." || c.Meta.Proposal != nil || len(c.Meta.Sources) != 1 || c.Status != "done" {
		t.Fatalf("%+v %+v", c, c.Meta)
	}
	if c := cell(0, echo.ID); c.Str() != "Raised a Series A in March." {
		t.Fatal("the formula didn't follow the approved value")
	}
	hist := e.call("GET", "/tables/"+tbl.ID+"/rows/"+rows[0].ID+"/history?column="+news.ID, nil)
	if k := path(hist.obj(), "runs", 0, "kind"); k != "approved" {
		t.Fatal(hist.text)
	}
	if len(list()) != 1 {
		t.Fatal("approved proposal still listed")
	}

	// A re-run with news proposes it beside the approved value; rejecting drops it.
	ai.say("New: hired a VP Sales in December.")
	e.run(tbl.ID, news.ID, true)
	if c := cell(0, news.ID); c.Str() != "Raised a Series A in March." || c.Meta.Proposal == nil || !strings.HasPrefix(c.Meta.Proposal.Value, "New: hired") {
		t.Fatalf("%+v", c.Meta)
	}
	res = e.call("POST", "/tables/"+tbl.ID+"/proposals", map[string]any{"action": "reject", "cells": []any{map[string]any{"rowId": rows[0].ID, "columnId": news.ID}}})
	expectMatch(t, "rejected", res.obj(), map[string]any{"rejected": 1.0})
	if c := cell(0, news.ID); c.Str() != "Raised a Series A in March." || c.Meta.Proposal != nil {
		t.Fatalf("%+v", c.Meta)
	}

	// Nothing new: nothing to review.
	ai.say("NO CHANGE")
	e.run(tbl.ID, news.ID, true)
	if c := cell(0, news.ID); c.Meta.Proposal != nil {
		t.Fatalf("%+v", c.Meta.Proposal)
	}

	// All of a column at once.
	res = e.call("POST", "/tables/"+tbl.ID+"/proposals", map[string]any{"action": "approve", "columnId": news.ID})
	expectMatch(t, "all", res.obj(), map[string]any{"approved": 1.0})
	if c := cell(1, news.ID); c.Str() == "" || c.Meta.Proposal != nil {
		t.Fatalf("%+v", c)
	}
	if len(list()) != 0 {
		t.Fatal("left proposals")
	}

	for body, want := range map[string]string{
		`{"action":"maybe"}`: "action is approve or reject",
		`{"action":"approve","cells":[{"rowId":"row_x","columnId":"col_x"}]}`: "no proposed change",
	} {
		var b any
		_ = jsonUnmarshal([]byte(body), &b)
		if res := e.call("POST", "/tables/"+tbl.ID+"/proposals", b); res.status != 400 || !strings.Contains(res.text, want) {
			t.Fatal(body, res.status, res.text)
		}
	}
}

func TestProposalsScale(t *testing.T) {
	e := newHistoryEnv(t)
	tbl := must(e.store.CreateTable("Accounts"))
	news := must(e.store.AddColumn(tbl.ID, "News", core.ColumnConfig{Type: "ai", Prompt: "p", Approve: true}))
	cells := make([]map[string]core.Cell, 2000)
	for i := range cells {
		cells[i] = map[string]core.Cell{news.ID: {Status: "empty", Meta: &core.CellMeta{Proposal: &core.Proposal{Value: fmt.Sprintf("answer %d", i), At: "2026-12-30T00:00:00Z"}}}}
	}
	must(e.store.AddRows(tbl.ID, cells))
	start := time.Now()
	res := e.call("POST", "/tables/"+tbl.ID+"/proposals", map[string]any{"action": "approve"})
	testutil.Within(t, "approving 2,000 changes at once", time.Since(start), 2*time.Second)
	expectMatch(t, "approved all", res.obj(), map[string]any{"approved": 2000.0})
}

func TestProposeKeepsWhatWasApprovedMeanwhile(t *testing.T) {
	v := "Approved meanwhile"
	now := core.Cell{Value: &v, Status: "running", Meta: &core.CellMeta{Sources: []string{"https://a.example"}}}
	start := time.Now()
	got := propose(&now, core.Cell{Status: "done", Value: strPtr("Newer"), Meta: &core.CellMeta{}}, "2026-12-30T00:00:00Z")
	testutil.Within(t, "building a proposal", time.Since(start), time.Millisecond)
	if got.Str() != v || got.Status != "done" || got.Meta.Proposal == nil || got.Meta.Proposal.Value != "Newer" {
		t.Fatalf("%+v %+v", got, got.Meta)
	}
}

func strPtr(s string) *string { return &s }

func TestProposalsKeepTheApprovedValue(t *testing.T) {
	e := newHistoryEnv(t)
	ai := &memoryResearcher{answer: "Series A"}
	e.runner.o.MakeResearcher = func(string) (Researcher, error) { return ai, nil }
	tbl := must(e.store.CreateTable("Accounts"))
	company := must(e.store.AddColumn(tbl.ID, "Company", core.ColumnConfig{Type: "text"}))
	news := must(e.store.AddColumn(tbl.ID, "News", core.ColumnConfig{Type: "ai", Prompt: "News about {{Company}}", Approve: true}))
	rows := must(e.store.AddRows(tbl.ID, []map[string]core.Cell{{company.ID: core.Text("Acme")}}))
	cell := func() core.Cell { r, _ := e.store.GetRow(rows[0].ID); return r.Cells[news.ID] }
	decide := func(action string) {
		res := e.call("POST", "/tables/"+tbl.ID+"/proposals", map[string]any{"action": action})
		if res.status != 200 {
			t.Fatal(res.text)
		}
	}
	e.run(tbl.ID, news.ID, false)
	decide("approve")

	// A by-hand re-run that finds nothing, or fails, doesn't blank the approved answer.
	start := time.Now()
	ai.say("")
	e.run(tbl.ID, news.ID, false)
	testutil.Within(t, "a re-run that finds nothing", time.Since(start), testutil.ColdCall)
	if c := cell(); c.Str() != "Series A" || c.Status != "done" || c.Meta.RefreshError == "" || c.Meta.Proposal != nil {
		t.Fatalf("%+v %+v", c, c.Meta)
	}

	// A rejected answer isn't proposed again; a different one is.
	ai.say("Series B")
	e.run(tbl.ID, news.ID, false)
	decide("reject")
	e.run(tbl.ID, news.ID, false)
	if c := cell(); c.Meta.Proposal != nil || c.Str() != "Series A" {
		t.Fatalf("rejected answer came back: %+v", c.Meta.Proposal)
	}
	ai.say("Series C")
	e.run(tbl.ID, news.ID, false)
	if c := cell(); c.Meta.Proposal == nil || c.Meta.Proposal.Value != "Series C" {
		t.Fatalf("%+v", c.Meta)
	}
}
