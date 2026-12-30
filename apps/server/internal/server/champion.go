package server

// Champion tracking: when a job-change column's signal fires (a past buyer moved to a new
// company), the person is added at the new company as a new row, in the same table or a chosen
// one, so they can be reached where they went. Who they are (name, LinkedIn) carries over; their
// old work email and title don't. Auto-run columns then fill in the rest, such as a new email.

import (
	"strings"
	"sync"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// ChampionTracker adds people who changed jobs at their new company.
type ChampionTracker struct {
	Ops *Ops

	mu sync.Mutex
	// locks hold a target table while a move is checked and added, so the same move signalled
	// twice at once is added once.
	locks map[string]*sync.Mutex
}

func (c *ChampionTracker) lock(tableID string) func() {
	c.mu.Lock()
	if c.locks == nil {
		c.locks = map[string]*sync.Mutex{}
	}
	l := c.locks[tableID]
	if l == nil {
		l = &sync.Mutex{}
		c.locks[tableID] = l
	}
	c.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// columnNamed is the first column named one of names (any case), or nil.
func columnNamed(columns []core.Column, names []string) *core.Column {
	for _, want := range names {
		for i := range columns {
			if strings.EqualFold(strings.TrimSpace(columns[i].Name), want) {
				return &columns[i]
			}
		}
	}
	return nil
}

// fieldName is the name of the target's column for a lead field, or fallback for a new one.
func fieldName(columns []core.Column, field, fallback string) string {
	if c := columnNamed(columns, leadFieldNames[field]); c != nil {
		return c.Name
	}
	return fallback
}

// profileKey compares profile URLs: no scheme, www., query or trailing slash, any case.
func profileKey(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	u = strings.TrimPrefix(u, "www.")
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	return strings.TrimRight(u, "/")
}

func sameText(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// Track adds the person a signal is about at their new company, if the signal's column tracks
// champions. It reports whether a row was added: a move already recorded adds nothing.
func (c *ChampionTracker) Track(in SignalInput) (bool, error) {
	st := c.Ops.Store
	columns, err := st.ListColumns(in.TableID)
	if err != nil {
		return false, err
	}
	var col *core.Column
	for i := range columns {
		if columns[i].ID == in.ColumnID {
			col = &columns[i]
		}
	}
	if col == nil || col.Config.Signal == nil || col.Config.Signal.Champions == nil {
		return false, nil
	}
	// A first value isn't a move, and neither is the same company written differently.
	if strings.TrimSpace(in.Value) == "" || strings.TrimSpace(in.Previous) == "" || sameText(in.Value, in.Previous) {
		return false, nil
	}
	row, err := st.GetRow(in.RowID)
	if err != nil || row == nil {
		return false, err
	}
	source := func(field string) string {
		if c := columnNamed(columns, leadFieldNames[field]); c != nil {
			cell := row.Cells[c.ID]
			return strings.TrimSpace(cell.Str())
		}
		return ""
	}
	var found map[string]string
	if cell, ok := row.Cells[col.ID]; ok && cell.Meta != nil {
		found = cell.Meta.Fields
	}

	target := col.Config.Signal.Champions.Table
	if target == "" {
		target = in.TableID
	} else if t, err := st.GetTable(target); err != nil || t == nil {
		// The chosen table is gone: keep the champion rather than lose them.
		target = in.TableID
	}
	targetCols := columns
	if target != in.TableID {
		if targetCols, err = st.ListColumns(target); err != nil {
			return false, err
		}
	}

	first, last := source("firstName"), source("lastName")
	linkedIn := found["linkedin_url"]
	if linkedIn == "" {
		linkedIn = source("linkedin")
	}
	company := strings.TrimSpace(in.Value)
	if first == "" && last == "" && linkedIn == "" {
		return false, nil
	}

	// Already there: the same LinkedIn profile, or the same name, at the new company. That includes
	// the person's own row, when they move back to the company it lists.
	defer c.lock(target)()
	rows, err := st.ListRows(target)
	if err != nil {
		return false, err
	}
	value := func(r core.Row, field string) string {
		if c := columnNamed(targetCols, leadFieldNames[field]); c != nil {
			cell := r.Cells[c.ID]
			return strings.TrimSpace(cell.Str())
		}
		return ""
	}
	// When the row's company is the job-change column itself, the person's own row already shows the
	// new company: it says nothing about them being there before.
	companyCol := columnNamed(targetCols, leadFieldNames["company"])
	for _, r := range rows {
		if r.ID == in.RowID && companyCol != nil && companyCol.ID == in.ColumnID {
			continue
		}
		if !sameText(value(r, "company"), company) {
			continue
		}
		if linkedIn != "" && profileKey(value(r, "linkedin")) == profileKey(linkedIn) {
			return false, nil
		}
		if first != "" && sameText(value(r, "firstName"), first) && sameText(value(r, "lastName"), last) {
			return false, nil
		}
	}

	f := core.Fields{Values: map[string]string{}}
	add := func(name, v string) {
		if v = strings.TrimSpace(v); v == "" {
			return
		}
		if _, ok := f.Values[name]; !ok {
			f.Keys = append(f.Keys, name)
		}
		f.Values[name] = v
	}
	add(fieldName(targetCols, "firstName", "First name"), first)
	add(fieldName(targetCols, "lastName", "Last name"), last)
	add(fieldName(targetCols, "linkedin", "LinkedIn URL"), linkedIn)
	add(fieldName(targetCols, "company", "Company"), company)
	add(fieldName(targetCols, "website", "Company domain"), found["company_domain"])
	add(fieldName(targetCols, "title", "Title"), found["title"])
	add("Previous company", in.Previous)
	if target == in.TableID {
		// The job-change column already reads the new company, so its next check doesn't fire again.
		add(col.Name, company)
	}
	if _, err := c.Ops.UpsertRows(target, []core.Fields{f}, UpsertOptions{AddColumns: true, Provider: "champion", Reason: "champion"}); err != nil {
		return false, err
	}
	return true, nil
}

// keepsProviderFields says whether a column's cells keep the provider's other fields: only a
// job-change column (a person's current company), whose company domain champion tracking uses.
// Elsewhere they would only weigh down every cell.
func keepsProviderFields(c core.ColumnConfig) bool {
	return c.Type == "enrich" && c.Recipe == "person_profile" && c.Output == "company_name"
}

// keptFields is the rest of a provider answer a cell keeps: champion tracking reads it, and a
// hashed email lookup keeps who the hash belongs to, whatever field the column shows.
func keptFields(c core.ColumnConfig, fields map[string]string) map[string]string {
	if !keepsProviderFields(c) && !(c.Type == "enrich" && c.Recipe == "hashed_email") {
		return nil
	}
	return fields
}
