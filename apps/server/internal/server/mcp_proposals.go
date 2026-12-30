package server

import (
	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

func (m *mcpTools) listProposals(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	list, err := m.ops.Proposals(t.ID)
	if err != nil {
		return nil, mcpErr(err)
	}
	out := make([]map[string]any, len(list))
	for i, p := range list {
		o := map[string]any{"row_id": p.RowID, "row": p.Row, "column": p.Column, "current": p.Current, "proposed": p.Proposed, "found_at": p.At, "sources": p.Sources}
		if p.Reasoning != "" {
			o["reasoning"] = p.Reasoning
		}
		out[i] = o
	}
	return map[string]any{"table": t.Name, "proposals": out}, nil
}

func (m *mcpTools) reviewProposals(a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	action := a.str("action")
	if action != "approve" && action != "reject" {
		return nil, toolErr("action is approve or reject")
	}
	columnID := ""
	if a.has("column") {
		col, _, err := m.column(t, a.str("column"))
		if err != nil {
			return nil, err
		}
		columnID = col.ID
	}
	var picks []CellRef
	if ids, _ := a["rows"].([]any); len(ids) > 0 {
		if columnID == "" {
			return nil, toolErr("rows needs a column: the cells to decide are those rows' cells in that column")
		}
		for _, id := range ids {
			s, _ := id.(string)
			picks = append(picks, CellRef{RowID: s, ColumnID: columnID})
		}
	}
	n, err := m.ops.DecideProposals(t.ID, picks, columnID, action == "approve")
	if err != nil {
		return nil, mcpErr(err)
	}
	key := "rejected"
	if action == "approve" {
		key = "approved"
	}
	return map[string]any{"table": t.Name, key: n}, nil
}
