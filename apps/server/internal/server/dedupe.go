package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// MaxDuplicateGroups is how many groups a preview lists; merging without groups takes them all.
const MaxDuplicateGroups = 500

// dupKey is a value as duplicates compare it: lowercase, spaces collapsed, an email as is, a URL
// or www. address as its host without www. and a bare domain without a trailing slash.
func dupKey(v string) string {
	s := strings.Join(strings.Fields(strings.ToLower(v)), " ")
	if s == "" || strings.Contains(s, " ") {
		return s
	}
	if strings.Contains(s, "@") {
		return s
	}
	// A bare domain with a path, like acme.io/about, is that domain.
	host, _, hasPath := strings.Cut(s, "/")
	bareDomain := hasPath && looksLikeDomain(host)
	if strings.Contains(s, "://") || strings.HasPrefix(s, "www.") || bareDomain {
		raw := s
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		if u, err := url.Parse(raw); err == nil && u.Host != "" {
			return strings.TrimPrefix(u.Hostname(), "www.")
		}
	}
	return strings.TrimRight(s, "/")
}

// DupConflict is a value merging would drop: the kept row has another one in that column.
type DupConflict struct {
	RowID    string `json:"rowId"`
	ColumnID string `json:"columnId"`
	Kept     string `json:"kept"`
	Dropped  string `json:"dropped"`
}

// DupGroup is rows that are duplicates of each other: Keep is the first, which a merge keeps.
type DupGroup struct {
	Rows      []string      `json:"rows"`
	Keep      string        `json:"keep"`
	Fills     int           `json:"fills"`
	Conflicts []DupConflict `json:"conflicts"`
}

// findDuplicates groups rows whose key columns all hold matching values, in table order.
func findDuplicates(rows []core.Row, keyCols, allCols []string) []DupGroup {
	byKey := map[string][]int{}
	var order []string
	for i, row := range rows {
		parts := make([]string, len(keyCols))
		ok := true
		for j, c := range keyCols {
			cell := row.Cells[c]
			if parts[j] = dupKey(cell.Str()); parts[j] == "" {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		k := strings.Join(parts, "\x00")
		if _, seen := byKey[k]; !seen {
			order = append(order, k)
		}
		byKey[k] = append(byKey[k], i)
	}
	var groups []DupGroup
	for _, k := range order {
		idx := byKey[k]
		if len(idx) < 2 {
			continue
		}
		g := DupGroup{Keep: rows[idx[0]].ID, Conflicts: []DupConflict{}}
		for _, i := range idx {
			g.Rows = append(g.Rows, rows[i].ID)
		}
		// What the kept row would hold after the merge, column by column.
		merged := map[string]string{}
		for _, c := range allCols {
			cell := rows[idx[0]].Cells[c]
			merged[c] = strings.TrimSpace(cell.Str())
		}
		for _, i := range idx[1:] {
			for _, c := range allCols {
				cell := rows[i].Cells[c]
				v := strings.TrimSpace(cell.Str())
				switch {
				case v == "":
				case merged[c] == "":
					merged[c] = v
					g.Fills++
				case dupKey(merged[c]) != dupKey(v):
					g.Conflicts = append(g.Conflicts, DupConflict{RowID: rows[i].ID, ColumnID: c, Kept: merged[c], Dropped: v})
				}
			}
		}
		groups = append(groups, g)
	}
	return groups
}

// dupColumns reads {columns: [ids]} against the table's columns.
func dupColumns(body map[string]any, t *core.Table, columns []core.Column) ([]string, error) {
	raw, present := body["columns"]
	list, ok := raw.([]any)
	if present && raw != nil && !ok {
		return nil, errors.New("columns must be a list of column ids")
	}
	if len(list) == 0 {
		return nil, errors.New("pick the columns that identify a duplicate")
	}
	has := map[string]bool{}
	for _, c := range columns {
		has[c.ID] = true
	}
	var out []string
	for _, v := range list {
		id, _ := v.(string)
		if !has[id] {
			return nil, fmt.Errorf("no column %v in %s", v, t.Name)
		}
		out = append(out, id)
	}
	return out, nil
}

func (a *app) duplicatesFor(r *http.Request) (*core.Table, []core.Column, []core.Row, []string, map[string]any, error) {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	body, err := ReadJSON(r, true)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	columns, err := a.Store.ListColumns(t.ID)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	keys, err := dupColumns(body, t, columns)
	if err != nil {
		return nil, nil, nil, nil, nil, httpErr(400, "%s", err.Error())
	}
	rows, err := a.Store.ListRows(t.ID)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	return t, columns, rows, keys, body, nil
}

func columnIDs(columns []core.Column) []string {
	out := make([]string, len(columns))
	for i, c := range columns {
		out[i] = c.ID
	}
	return out
}

// listDuplicates previews duplicates by {columns}: the groups (500 at most, "more" says how many
// others), and how many rows a merge would remove.
func (a *app) listDuplicates(w http.ResponseWriter, r *http.Request) error {
	_, columns, rows, keys, _, err := a.duplicatesFor(r)
	if err != nil {
		return err
	}
	groups := findDuplicates(rows, keys, columnIDs(columns))
	dupes := 0
	for _, g := range groups {
		dupes += len(g.Rows) - 1
	}
	out := map[string]any{"groups": groups, "duplicates": dupes}
	if groups == nil {
		out["groups"] = []DupGroup{}
	}
	if len(groups) > MaxDuplicateGroups {
		out["groups"], out["more"] = groups[:MaxDuplicateGroups], len(groups)-MaxDuplicateGroups
	}
	return WriteJSON(w, 200, out)
}

// MergeResult is what a merge did.
type MergeResult struct {
	Groups    int `json:"groups"`
	Removed   int `json:"removed"`
	Filled    int `json:"filled"`
	Conflicts int `json:"conflicts"`
}

var errNotDuplicates = httpErr(409, "those rows are no longer duplicates: look again")

// MergeDuplicates merges the table's duplicates by the key columns: every group, or only the
// groups given (each must still be a group exactly). The first row of each group is kept, its
// empty cells are filled from the others in order, and the others are deleted, in one
// transaction. Nothing merges while a column of the table runs.
func (d *Ops) MergeDuplicates(t *core.Table, keys []string, picked [][]string) (MergeResult, error) {
	columns, err := d.Store.ListColumns(t.ID)
	if err != nil {
		return MergeResult{}, err
	}
	for _, c := range columns {
		if d.Runner.Status(c.ID).Running {
			return MergeResult{}, httpErr(409, "%s is running: merge when it has finished", c.Name)
		}
	}
	rows, err := d.Store.ListRows(t.ID)
	if err != nil {
		return MergeResult{}, err
	}
	groups := findDuplicates(rows, keys, columnIDs(columns))
	if picked != nil {
		current := map[string]DupGroup{}
		for _, g := range groups {
			for _, id := range g.Rows {
				current[id] = g
			}
		}
		var chosen []DupGroup
		taken := map[string]bool{}
		for _, ids := range picked {
			if len(ids) < 2 {
				return MergeResult{}, errNotDuplicates
			}
			g, ok := current[ids[0]]
			if !ok || len(ids) != len(g.Rows) || taken[g.Keep] {
				return MergeResult{}, errNotDuplicates
			}
			for _, id := range ids {
				if c, ok := current[id]; !ok || c.Keep != g.Keep {
					return MergeResult{}, errNotDuplicates
				}
			}
			taken[g.Keep] = true
			chosen = append(chosen, g)
		}
		groups = chosen
	}

	byID := make(map[string]core.Row, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	var res MergeResult
	var kept, gone []string
	err = d.Store.Tx(func(tx *store.Store) error {
		for _, g := range groups {
			keep := byID[g.Keep]
			for _, id := range g.Rows[1:] {
				other := byID[id]
				for _, c := range columns {
					have := keep.Cells[c.ID]
					from, ok := other.Cells[c.ID]
					if !ok || strings.TrimSpace(from.Str()) == "" || strings.TrimSpace(have.Str()) != "" {
						continue
					}
					// The cell moves with where it came from; formulas are worked out again below.
					keep.Cells[c.ID] = from
					if err := tx.SetCell(keep.ID, c.ID, from); err != nil {
						return err
					}
					res.Filled++
				}
				gone = append(gone, id)
			}
			res.Conflicts += len(g.Conflicts)
			res.Removed += len(g.Rows) - 1
			kept = append(kept, g.Keep)
		}
		return tx.DeleteRows(t.ID, gone)
	})
	if err != nil {
		return MergeResult{}, err
	}
	res.Groups = len(groups)
	if len(groups) > 0 {
		d.Runner.RecomputeFormulas(t.ID, kept)
		d.Bus.Emit(t.ID, Reload("duplicates merged"))
	}
	return res, nil
}

// mergeDuplicates merges {columns, groups?}; see Ops.MergeDuplicates.
func (a *app) mergeDuplicates(w http.ResponseWriter, r *http.Request) error {
	t, _, _, keys, body, err := a.duplicatesFor(r)
	if err != nil {
		return err
	}
	var picked [][]string
	if v, present := body["groups"]; present && v != nil {
		bad := httpErr(400, "groups must be a list of groups, each a list of row ids")
		raw, ok := v.([]any)
		if !ok {
			return bad
		}
		picked = [][]string{}
		for _, item := range raw {
			list, ok := item.([]any)
			if !ok {
				return bad
			}
			ids := []string{}
			for _, v := range list {
				id, ok := v.(string)
				if !ok {
					return bad
				}
				ids = append(ids, id)
			}
			picked = append(picked, ids)
		}
	}
	res, err := a.ops.MergeDuplicates(t, keys, picked)
	if err != nil {
		return err
	}
	return WriteJSON(w, 200, res)
}

// looksLikeDomain is true for acme.io or sub.acme.co.uk: dotted labels ending in a letters-only
// TLD. 4.5 and v1.2 are not.
func looksLikeDomain(host string) bool {
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
			return false
		}
	}
	tld := labels[len(labels)-1]
	return len(tld) >= 2 && strings.Trim(tld, "abcdefghijklmnopqrstuvwxyz") == ""
}
