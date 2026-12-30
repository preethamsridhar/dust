package server

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// checkLookup checks the other table's side of a lookup column in table tableID: the table exists
// and isn't this one, and its match and return columns are its own.
func checkLookup(st *store.Store, tableID string, cfg core.ColumnConfig) error {
	if cfg.Type != "lookup" {
		return nil
	}
	if cfg.LookupTable == tableID {
		return errors.New("a lookup reads another table: to compare rows in this one, use Find duplicates")
	}
	other, err := st.GetTable(cfg.LookupTable)
	if err != nil {
		return err
	}
	if other == nil {
		return errors.New("pick a table to look up in")
	}
	cols, err := st.ListColumns(other.ID)
	if err != nil {
		return err
	}
	has := map[string]bool{}
	for _, c := range cols {
		has[c.ID] = true
	}
	if !has[cfg.LookupMatch] {
		return fmt.Errorf("match: pick a column of %s", other.Name)
	}
	if cfg.Output != "count" && !has[cfg.LookupReturn] {
		return fmt.Errorf("return: pick the column of %s to show", other.Name)
	}
	return nil
}

// lookupUsers are the lookup columns in other tables that read table tableID, by table name: all
// of them, or only those reading column columnID when it isn't "".
func lookupUsers(st *store.Store, tableID, columnID string) (map[string][]string, error) {
	tables, err := st.ListTables()
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, t := range tables {
		if t.ID == tableID {
			continue
		}
		cols, err := st.ListColumns(t.ID)
		if err != nil {
			return nil, err
		}
		for _, c := range cols {
			cfg := c.Config
			if cfg.Type != "lookup" || cfg.LookupTable != tableID {
				continue
			}
			if columnID == "" || cfg.LookupMatch == columnID || cfg.LookupReturn == columnID {
				out[t.Name] = append(out[t.Name], c.Name)
			}
		}
	}
	return out, nil
}

// lookupIndex is the other table of a lookup run, read once: its rows' return values by match key.
type lookupIndex struct {
	table, matchName, returnName string
	rows                         map[string][]string
	err                          error
}

// lookupKey is a value as lookups compare it: case and extra spaces, inside too, set aside.
func lookupKey(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

func (r *Runner) buildLookup(cfg core.ColumnConfig) *lookupIndex {
	t, err := r.o.Store.GetTable(cfg.LookupTable)
	if err != nil {
		return &lookupIndex{err: err}
	}
	if t == nil {
		return &lookupIndex{err: errors.New("the table this column looks up in was deleted: edit the column")}
	}
	cols, err := r.o.Store.ListColumns(t.ID)
	if err != nil {
		return &lookupIndex{err: err}
	}
	idx := &lookupIndex{table: t.Name, rows: map[string][]string{}}
	for _, c := range cols {
		switch c.ID {
		case cfg.LookupMatch:
			idx.matchName = c.Name
		case cfg.LookupReturn:
			idx.returnName = c.Name
		}
	}
	if idx.matchName == "" || (cfg.Output != "count" && idx.returnName == "") {
		return &lookupIndex{err: fmt.Errorf("a column this lookup reads in %s was deleted: edit the column", t.Name)}
	}
	rows, err := r.o.Store.ListRows(t.ID)
	if err != nil {
		return &lookupIndex{err: err}
	}
	for _, row := range rows {
		m := row.Cells[cfg.LookupMatch]
		k := lookupKey(m.Str())
		if k == "" {
			continue
		}
		v := row.Cells[cfg.LookupReturn]
		idx.rows[k] = append(idx.rows[k], strings.TrimSpace(v.Str()))
	}
	return idx
}

// lookupCell is the cell a lookup gives for a key.
func lookupCell(cfg core.ColumnConfig, idx *lookupIndex, key, updatedAt string, started time.Time) core.Cell {
	matches := idx.rows[lookupKey(key)]
	n := len(matches)
	attempt := core.Attempt{Provider: "lookup", Outcome: "hit"}
	meta := &core.CellMeta{Provider: "lookup", UpdatedAt: updatedAt, Attempts: []core.Attempt{}}
	done := func(value, note string) core.Cell {
		attempt.Note, attempt.Ms = note, msSince(started)
		meta.Attempts = append(meta.Attempts, attempt)
		return core.Cell{Value: &value, Status: "done", Meta: meta}
	}
	empty := func(why string) core.Cell {
		attempt.Outcome, attempt.Note, attempt.Ms = "miss", why, msSince(started)
		meta.Attempts = append(meta.Attempts, attempt)
		meta.Error = why
		return core.Cell{Status: "empty", Meta: meta}
	}
	plural := func(n int) string {
		if n == 1 {
			return "1 row"
		}
		return strconv.Itoa(n) + " rows"
	}
	if cfg.Output == "count" {
		return done(strconv.Itoa(n), fmt.Sprintf("%s of %s match", plural(n), idx.table))
	}
	if n == 0 {
		return empty(fmt.Sprintf("no row of %s has %s %s", idx.table, idx.matchName, strings.TrimSpace(key)))
	}
	var values []string
	seen := map[string]bool{}
	for _, v := range matches {
		if v != "" && !seen[strings.ToLower(v)] {
			seen[strings.ToLower(v)] = true
			values = append(values, v)
		}
	}
	if len(values) == 0 {
		if n == 1 {
			return empty(fmt.Sprintf("the matching row of %s has no %s", idx.table, idx.returnName))
		}
		return empty(fmt.Sprintf("none of the %d matching rows of %s has a %s", n, idx.table, idx.returnName))
	}
	if cfg.Output == "all" {
		note := fmt.Sprintf("%s of %s match", plural(n), idx.table)
		return done(strings.Join(values, ", "), note)
	}
	note := ""
	if n > 1 {
		note = fmt.Sprintf("%d rows of %s match: showing the first", n, idx.table)
	}
	return done(values[0], note)
}

// describeUsers is "Leads › Employees, Leads › Matches", tables in name order.
func describeUsers(users map[string][]string) []string {
	names := make([]string, 0, len(users))
	for n := range users {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		for _, c := range users[n] {
			out = append(out, n+" › "+c)
		}
	}
	return out
}

// settle is the cell to keep once a row has run: on a scheduled re-run, merged with the value
// already there, with the signal to send when the column's rule fires on the change.
func settle(tableID string, column core.Column, rowID string, old *core.Cell, cell core.Cell, refresh bool, updatedAt string) (core.Cell, *SignalInput) {
	if !refresh {
		return cell, nil
	}
	merged := core.MergeRefresh(old, cell, updatedAt)
	rule := column.Config.Signal
	if rule != nil && merged.Meta != nil && merged.Meta.ChangedAt == updatedAt && merged.Str() != "" &&
		core.SignalFires(*rule, merged.Meta.Previous, merged.Str()) {
		meta := *merged.Meta
		meta.SignalAt = updatedAt
		merged.Meta = &meta
		return merged, &SignalInput{TableID: tableID, ColumnID: column.ID, RowID: rowID, Previous: meta.Previous, Value: merged.Str(), At: updatedAt}
	}
	return merged, nil
}

// processLookup runs a lookup column: it reads the other table once, works out every row in
// memory and saves them in one transaction, since nothing leaves the server.
func (r *Runner) processLookup(tableID string, column core.Column, j *job) {
	idx := r.buildLookup(column.Config)
	rows := r.rows(tableID, j.rowIDs)
	updatedAt := store.NowISO()
	type result struct {
		rowID string
		cell  core.Cell
		run   core.CellRun
		sig   *SignalInput
	}
	results := make([]result, 0, len(rows))
	for _, row := range rows {
		started := time.Now()
		var old *core.Cell
		if c, ok := row.Cells[column.ID]; ok {
			old = &c
		}
		var cell core.Cell
		key := row.Cells[column.Config.LookupKey]
		switch {
		case idx.err != nil:
			cell = core.Cell{Status: "error", Meta: &core.CellMeta{Error: idx.err.Error(), UpdatedAt: updatedAt}}
		case strings.TrimSpace(key.Str()) == "":
			cell = core.Cell{Status: "empty", Meta: &core.CellMeta{Error: "missing input", UpdatedAt: updatedAt}}
		default:
			cell = lookupCell(column.Config, idx, key.Str(), updatedAt, started)
		}
		run := cellRun(cell, j.refresh, msSince(started))
		final, sig := settle(tableID, column, row.ID, old, cell, j.refresh, updatedAt)
		results = append(results, result{row.ID, final, run, sig})
	}
	if j.ctx.Err() != nil {
		for _, row := range rows {
			var old *core.Cell
			if c, ok := row.Cells[column.ID]; ok {
				old = &c
			}
			r.restore(tableID, row.ID, column.ID, old)
		}
		return
	}
	err := r.o.Store.Tx(func(tx *store.Store) error {
		for _, res := range results {
			if err := tx.SetCell(res.rowID, column.ID, res.cell); err != nil {
				return err
			}
			if err := tx.LogCellRun(res.rowID, column.ID, res.run); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		panic(fmt.Errorf("saving lookup results: %w", err)) // finish() puts the queued cells back to idle
	}
	for _, res := range results {
		c := res.cell
		r.emit(tableID, Event{Type: "cell", RowID: res.rowID, ColumnID: column.ID, Cell: &c})
		if res.sig != nil && r.o.OnSignal != nil {
			r.o.OnSignal(*res.sig)
		}
	}
	j.mu.Lock()
	j.done = len(j.rowIDs)
	j.mu.Unlock()
	r.emit(tableID, j.event(column.ID, true))
}
