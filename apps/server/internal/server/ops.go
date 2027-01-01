package server

// Table operations shared by the REST API, the inbound webhook and the MCP server, so each way in
// behaves the same: same validation, same formulas recomputed, same auto-run columns started,
// same live updates for open tabs.

import (
	"fmt"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// MaxRows is the most rows a table may hold.
const MaxRows = 50_000

// MaxNewColumns is the most columns one delivery may add.
const MaxNewColumns = 50

// HTTPError is an error with the HTTP status the API answers with.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string { return e.Message }

func httpErr(status int, format string, a ...any) *HTTPError {
	return &HTTPError{Status: status, Message: fmt.Sprintf(format, a...)}
}

// Ops is what the table operations need.
type Ops struct {
	Store     *store.Store
	Runner    *Runner
	Bus       *EventBus
	Scheduler *Scheduler
	// Sender pushes rows to sending tools.
	Sender *SendPusher
	// CrmSync keeps tables and CRMs in step on a schedule (nil without CRM support).
	CrmSync *CrmSyncer
	// Audiences keeps audience tables in step with their sources.
	Audiences *Audiences
	// Refresher refreshes tables imported from a warehouse.
	Refresher *WarehouseRefresher
	// Automations fires each table's automations.
	Automations *Automations
	Now         func() time.Time
}

func (d *Ops) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func isoAt(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func norm(v string) string { return strings.ToLower(strings.TrimSpace(v)) }

// UpsertResult says what an upsert did.
type UpsertResult struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	// ColumnsAdded are columns created for fields the table didn't have.
	ColumnsAdded []string `json:"columnsAdded"`
	// Ignored are fields left out: formula columns, or unknown ones when adding columns is off.
	Ignored []string `json:"ignored"`
	// RowIDs are the rows touched: updated first, then added.
	RowIDs []string `json:"rowIds"`
}

// UpsertOptions are how an upsert treats its rows.
type UpsertOptions struct {
	MatchColumnID string
	AddColumns    bool
	Provider      string
	Reason        string
}

type planned struct {
	col  *core.Column
	name string // a column to create
}

// UpsertRows adds rows, or updates the row whose MatchColumnID value matches (case and spaces
// ignored). Fields are column names (any case) or ids. A blank value never clears a cell.
// Provider is recorded on non-text cells, so the cell panel can say where a value came from.
func (d *Ops) UpsertRows(tableID string, rows []core.Fields, o UpsertOptions) (UpsertResult, error) {
	columns, err := d.Store.ListColumns(tableID)
	if err != nil {
		return UpsertResult{}, err
	}
	byKey := map[string]*core.Column{}
	for i := range columns {
		byKey[norm(columns[i].Name)] = &columns[i]
	}
	for i := range columns {
		byKey[columns[i].ID] = &columns[i]
	}

	// Which column each field goes to; new ones are only planned until the input is known good.
	plan := map[string]*planned{}
	res := UpsertResult{ColumnsAdded: []string{}, Ignored: []string{}, RowIDs: []string{}}
	for _, row := range rows {
		for _, field := range row.Keys {
			if _, ok := plan[field]; ok {
				continue
			}
			col := byKey[field]
			if col == nil {
				col = byKey[norm(field)]
			}
			switch {
			case col != nil && col.Config.Type != "formula":
				plan[field] = &planned{col: col}
			case col != nil || !o.AddColumns || strings.TrimSpace(field) == "":
				plan[field] = nil
				res.Ignored = append(res.Ignored, field)
			default:
				// "Plan" and "plan" in one batch share one new column.
				name := strings.TrimSpace(field)
				found := false
				for _, n := range res.ColumnsAdded {
					if norm(n) == norm(field) {
						name, found = n, true
						break
					}
				}
				if !found {
					res.ColumnsAdded = append(res.ColumnsAdded, name)
				}
				plan[field] = &planned{name: name}
			}
		}
	}
	if len(res.ColumnsAdded) > MaxNewColumns {
		return UpsertResult{}, httpErr(400, `this delivery would add %d new columns (max %d); turn off "add columns" or send fewer fields`, len(res.ColumnsAdded), MaxNewColumns)
	}

	var match *core.Column
	for i := range columns {
		if o.MatchColumnID != "" && columns[i].ID == o.MatchColumnID {
			match = &columns[i]
		}
	}
	existing := map[string]string{}
	if match != nil {
		all, err := d.Store.ListRows(tableID)
		if err != nil {
			return UpsertResult{}, err
		}
		for _, r := range all {
			c := r.Cells[match.ID]
			if v := c.Str(); strings.TrimSpace(v) != "" {
				if _, ok := existing[norm(v)]; !ok {
					existing[norm(v)] = r.ID
				}
			}
		}
	}

	type update struct {
		rowID string
		cells map[string]core.Cell
		order []string
	}
	var updates []*update
	byRow := map[string]*update{}
	var added []string
	err = d.Store.Tx(func(tx *store.Store) error {
		made := map[string]core.Column{}
		for _, name := range res.ColumnsAdded {
			c, err := tx.AddColumn(tableID, name, core.ColumnConfig{Type: "text"})
			if err != nil {
				return err
			}
			made[name] = c
		}
		target := func(field string) *core.Column {
			p := plan[field]
			if p == nil {
				return nil
			}
			if p.col != nil {
				return p.col
			}
			c := made[p.name]
			return &c
		}

		var fresh []map[string]core.Cell
		pending := map[string]map[string]core.Cell{}
		at := isoAt(d.now())
		for _, row := range rows {
			cells := map[string]core.Cell{}
			key := ""
			for _, field := range row.Keys {
				col := target(field)
				if col == nil {
					continue
				}
				v := strings.TrimSpace(row.Values[field])
				if match != nil && col.ID == match.ID {
					key = ""
					if v != "" {
						key = norm(v)
					}
				}
				if v == "" {
					continue // never clear with a blank
				}
				cell := core.Cell{Value: &v, Status: "done"}
				if col.Config.Type != "text" {
					cell.Meta = &core.CellMeta{Provider: o.Provider, UpdatedAt: at}
				}
				cells[col.ID] = cell
			}
			rowID := ""
			if key != "" {
				rowID = existing[key]
			}
			switch {
			case rowID != "":
				res.Updated++
				u := byRow[rowID]
				if u == nil {
					u = &update{rowID: rowID, cells: map[string]core.Cell{}}
					byRow[rowID] = u
					updates = append(updates, u)
				}
				for _, field := range row.Keys {
					col := target(field)
					if col == nil || col.ID == match.ID {
						continue
					}
					if cell, ok := cells[col.ID]; ok {
						if _, seen := u.cells[col.ID]; !seen {
							u.order = append(u.order, col.ID)
						}
						u.cells[col.ID] = cell
					}
				}
			case key != "" && pending[key] != nil:
				res.Updated++
				for id, c := range cells {
					pending[key][id] = c
				}
			default:
				if len(cells) == 0 {
					continue
				}
				fresh = append(fresh, cells)
				if key != "" {
					pending[key] = cells
				}
			}
		}

		have := tx.Count("SELECT COUNT(*) FROM rows WHERE table_id = ?", tableID)
		if have+len(fresh) > MaxRows {
			return httpErr(400, "the table would pass 50,000 rows")
		}
		edit := func(rowID, colID string, cell core.Cell) error {
			if cell.Meta == nil {
				return nil
			}
			return tx.LogCellRun(rowID, colID, core.CellRun{At: cell.Meta.UpdatedAt, Kind: "edit", Status: cell.Status, Value: cell.Value, Provider: o.Provider})
		}
		for _, u := range updates {
			for _, colID := range u.order {
				if err := tx.SetCell(u.rowID, colID, u.cells[colID]); err != nil {
					return err
				}
				if err := edit(u.rowID, colID, u.cells[colID]); err != nil {
					return err
				}
			}
		}
		addedRows, err := tx.AddRows(tableID, fresh)
		if err != nil {
			return err
		}
		for _, r := range addedRows {
			for colID, cell := range r.Cells {
				if err := edit(r.ID, colID, cell); err != nil {
					return err
				}
			}
			added = append(added, r.ID)
		}
		return nil
	})
	if err != nil {
		return UpsertResult{}, err
	}

	if len(updates) > 0 {
		ids := make([]string, 0, len(updates))
		for _, u := range updates {
			ids = append(ids, u.rowID)
		}
		changed := d.Runner.RecomputeFormulas(tableID, ids)
		for _, u := range updates {
			for id := range u.cells {
				changed[id] = true
			}
		}
		d.Runner.AutoRun(tableID, ids, changed, 0)
	}
	if len(added) > 0 {
		d.Runner.RecomputeFormulas(tableID, added)
		d.Runner.AutoRun(tableID, added, nil, 0)
	}
	d.Bus.Emit(tableID, Reload(o.Reason))
	res.Added = len(added)
	for _, u := range updates {
		res.RowIDs = append(res.RowIDs, u.rowID)
	}
	res.RowIDs = append(res.RowIDs, added...)
	return res, nil
}

// SetCellValue sets one cell by hand; an empty value clears it. Editing an enriched cell
// overrides it, with a note that it was set by hand (provider).
func (d *Ops) SetCellValue(tableID, rowID, columnID string, value *string, provider string) (*core.Row, error) {
	if provider == "" {
		provider = "manual"
	}
	row, err := d.Store.GetRow(rowID)
	if err != nil {
		return nil, err
	}
	if row == nil || row.TableID != tableID {
		return nil, httpErr(404, "row not found")
	}
	col, err := d.Store.GetColumn(columnID)
	if err != nil {
		return nil, err
	}
	if col == nil || col.TableID != tableID {
		return nil, httpErr(404, "column not found")
	}
	if col.Config.Type == "formula" {
		return nil, httpErr(400, "formula cells are computed")
	}
	var v *string
	if value != nil && strings.TrimSpace(*value) != "" {
		v = value
	}
	cell := core.Cell{Value: v}
	switch {
	case v != nil:
		cell.Status = "done"
	case col.Config.Type == "text":
		cell.Status = "empty"
	default:
		cell.Status = "idle"
	}
	if col.Config.Type != "text" {
		cell.Meta = &core.CellMeta{Provider: provider, UpdatedAt: isoAt(d.now())}
	}
	if err := d.Store.SetCell(row.ID, col.ID, cell); err != nil {
		return nil, err
	}
	if col.Config.Type != "text" {
		if err := d.Store.LogCellRun(row.ID, col.ID, core.CellRun{At: cell.Meta.UpdatedAt, Kind: "edit", Status: cell.Status, Value: cell.Value, Provider: provider}); err != nil {
			return nil, err
		}
	}
	d.Bus.Emit(tableID, Event{Type: "cell", RowID: row.ID, ColumnID: col.ID, Cell: &cell})
	changed := d.Runner.RecomputeFormulas(tableID, []string{row.ID})
	changed[col.ID] = true
	d.Runner.AutoRun(tableID, []string{row.ID}, changed, 0)
	return d.Store.GetRow(row.ID)
}

// CreateColumn adds a column after validating its config against the table's other columns.
// A nil config makes a text column.
func (d *Ops) CreateColumn(tableID string, name string, config any) (*core.Column, error) {
	if strings.TrimSpace(name) == "" {
		return nil, httpErr(400, "name is empty")
	} else if core.NameTooLong(strings.TrimSpace(name)) {
		return nil, httpErr(400, "%s", core.ErrNameTooLong)
	}
	columns, err := d.Store.ListColumns(tableID)
	if err != nil {
		return nil, err
	}
	for _, c := range columns {
		if norm(c.Name) == norm(name) {
			return nil, httpErr(409, "a column with that name already exists")
		}
	}
	if config == nil {
		config = map[string]any{"type": "text"}
	}
	cfg, err := ValidateColumnConfig(config, columns)
	if err != nil {
		return nil, httpErr(400, "%s", err.Error())
	}
	if err := checkLookup(d.Store, tableID, cfg); err != nil {
		return nil, httpErr(400, "%s", err.Error())
	}
	col, err := d.Store.AddColumn(tableID, strings.TrimSpace(name), cfg)
	if err != nil {
		return nil, err
	}
	if cfg.Refresh != "" && d.Scheduler != nil {
		d.Scheduler.Reset(col.ID)
	}
	if cfg.Type == "formula" {
		d.Runner.RecomputeFormulas(tableID, nil)
	}
	d.Bus.Emit(tableID, Reload("column added"))
	return &col, nil
}
