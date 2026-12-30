package server

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// propose turns a run's result into a proposal when it would change the cell's value: the cell
// keeps what it had (and is no longer queued or running), with the new answer beside it. A cell
// with a value keeps it when a run fails or finds nothing (that would change it too), and an
// answer someone rejected isn't proposed again. Anything else passes through.
func propose(old *core.Cell, next core.Cell, at string) core.Cell {
	if old.Str() != "" && (next.Status != "done" || next.Str() == "") {
		m := core.CellMeta{}
		if old.Meta != nil {
			m = *old.Meta
		}
		m.RefreshError = "no result"
		if next.Meta != nil && next.Meta.Error != "" {
			m.RefreshError = next.Meta.Error
		}
		m.CheckedAt = at
		return core.Cell{Value: old.Value, Status: "done", Meta: &m}
	}
	if next.Str() != "" && old != nil && old.Meta != nil && next.Str() == old.Meta.Rejected {
		m := *old.Meta
		m.CheckedAt = at
		kept := core.Cell{Value: old.Value, Status: "empty", Meta: &m}
		if kept.Value != nil {
			kept.Status = "done"
		}
		return kept
	}
	if next.Status != "done" || next.Str() == "" || next.Str() == old.Str() {
		if next.Str() == old.Str() && next.Meta != nil && old != nil && old.Meta != nil && old.Meta.Proposal != nil {
			// Unchanged: a proposal from an earlier run still waits.
			m := *next.Meta
			m.Proposal = old.Meta.Proposal
			next.Meta = &m
		}
		return next
	}
	kept := core.Cell{Status: "empty"}
	m := core.CellMeta{}
	if old != nil {
		kept.Value = old.Value
		if old.Meta != nil {
			m = *old.Meta
		}
	}
	if kept.Value != nil {
		kept.Status = "done"
	}
	p := &core.Proposal{Value: next.Str(), At: at}
	if next.Meta != nil {
		p.Sources, p.Reasoning = next.Meta.Sources, next.Meta.Reasoning
	}
	m.Proposal = p
	kept.Meta = &m
	return kept
}

// CellRef is one cell: a row and a column.
type CellRef struct {
	RowID    string `json:"rowId"`
	ColumnID string `json:"columnId"`
}

// DecideProposals approves or rejects proposed changes: picks, else every one in column, else
// every one in the table. Approving writes the value (keeping the old one as the previous) and
// lets formulas and auto-run columns follow.
func (d *Ops) DecideProposals(tableID string, picks []CellRef, column string, approve bool) (int, error) {
	columns, err := d.Store.ListColumns(tableID)
	if err != nil {
		return 0, err
	}
	rows, err := d.Store.ListRows(tableID)
	if err != nil {
		return 0, err
	}
	want := map[CellRef]bool{}
	for _, p := range picks {
		want[p] = true
	}
	type change struct {
		row  string
		col  string
		cell core.Cell
		run  core.CellRun
	}
	var changes []change
	now := isoAt(d.now())
	for _, row := range rows {
		for _, col := range columns {
			c, ok := row.Cells[col.ID]
			if !ok || c.Meta == nil || c.Meta.Proposal == nil {
				continue
			}
			ref := CellRef{row.ID, col.ID}
			if len(picks) > 0 && !want[ref] || len(picks) == 0 && column != "" && col.ID != column {
				continue
			}
			delete(want, ref)
			p, m := c.Meta.Proposal, *c.Meta
			m.Proposal = nil
			v := p.Value
			kind := "rejected"
			m.Rejected = v
			if approve {
				m.Rejected = ""
				kind = "approved"
				if c.Str() != "" {
					m.Previous, m.ChangedAt = c.Str(), now
				}
				m.Sources, m.Reasoning, m.UpdatedAt, m.Provider = p.Sources, p.Reasoning, now, "claude"
				c = core.Cell{Value: &v, Status: "done"}
			}
			c.Meta = &m
			changes = append(changes, change{row.ID, col.ID, c, core.CellRun{At: now, Kind: kind, Status: "done", Value: &v, Provider: "manual"}})
		}
	}
	if len(want) > 0 {
		return 0, httpErr(400, "there's no proposed change in some of those cells: they may have been decided already")
	}
	err = d.Store.Tx(func(tx *store.Store) error {
		for _, ch := range changes {
			if err := tx.SetCell(ch.row, ch.col, ch.cell); err != nil {
				return err
			}
			if err := tx.LogCellRun(ch.row, ch.col, ch.run); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(changes) == 0 {
		return 0, nil
	}
	if approve && d.Runner != nil {
		var ids []string
		changed := map[string]bool{}
		for _, ch := range changes {
			if !slices.Contains(ids, ch.row) {
				ids = append(ids, ch.row)
			}
			changed[ch.col] = true
		}
		for k := range d.Runner.RecomputeFormulas(tableID, ids) {
			changed[k] = true
		}
		d.Runner.AutoRun(tableID, ids, changed, 0)
	}
	d.Bus.Emit(tableID, Reload("changes reviewed"))
	return len(changes), nil
}

// proposalOut is a proposed change as the review list shows it.
type proposalOut struct {
	RowID     string   `json:"rowId"`
	ColumnID  string   `json:"columnId"`
	Column    string   `json:"column"`
	Row       string   `json:"row"`
	Current   *string  `json:"current"`
	Proposed  string   `json:"proposed"`
	At        string   `json:"at"`
	Sources   []string `json:"sources"`
	Reasoning string   `json:"reasoning,omitempty"`
}

// Proposals lists a table's proposed changes, by row then column, each row named by its first
// filled text column.
func (d *Ops) Proposals(tableID string) ([]proposalOut, error) {
	columns, err := d.Store.ListColumns(tableID)
	if err != nil {
		return nil, err
	}
	rows, err := d.Store.ListRows(tableID)
	if err != nil {
		return nil, err
	}
	out := []proposalOut{}
	for _, row := range rows {
		label := ""
		for _, col := range columns {
			if c := row.Cells[col.ID]; col.Config.Type == "text" && c.Str() != "" {
				label = c.Str()
				break
			}
		}
		for _, col := range columns {
			c, ok := row.Cells[col.ID]
			if !ok || c.Meta == nil || c.Meta.Proposal == nil {
				continue
			}
			p := c.Meta.Proposal
			sources := p.Sources
			if sources == nil {
				sources = []string{}
			}
			out = append(out, proposalOut{RowID: row.ID, ColumnID: col.ID, Column: col.Name, Row: label, Current: c.Value, Proposed: p.Value, At: p.At, Sources: sources, Reasoning: p.Reasoning})
		}
	}
	return out, nil
}

func (a *app) proposalRoutes(api func(string, Handler)) {
	api("GET /tables/{id}/proposals", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		list, err := a.ops.Proposals(t.ID)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]any{"proposals": list})
	})
	api("POST /tables/{id}/proposals", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		var body struct {
			Action   string    `json:"action"`
			Cells    []CellRef `json:"cells"`
			ColumnID string    `json:"columnId"`
		}
		raw, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		b, _ := json.Marshal(raw)
		if err := json.Unmarshal(b, &body); err != nil {
			return httpErr(400, "cells is a list of {rowId, columnId}")
		}
		if body.Action != "approve" && body.Action != "reject" {
			return httpErr(400, "action is approve or reject")
		}
		n, err := a.ops.DecideProposals(t.ID, body.Cells, body.ColumnID, body.Action == "approve")
		if err != nil {
			return err
		}
		key := "rejected"
		if body.Action == "approve" {
			key = "approved"
		}
		return WriteJSON(w, 200, map[string]any{key: n})
	})
}
