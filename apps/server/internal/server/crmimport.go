package server

// Imports a CRM's contacts, companies, leads or accounts into a new table. Each row remembers the
// CRM record it came from (the same link a push saves), so pushing the enriched rows back updates
// those records instead of creating new ones.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/crm"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// DefaultImportLimit is how many records an import reads when no limit is given.
const DefaultImportLimit = 1000

// ImportRequest is what an import is started with.
type ImportRequest struct {
	// Name is the new table's name ("HubSpot contacts" when empty).
	Name string
	// Fields are the CRM field names to read, in column order; nil means the defaults.
	Fields []string
	Limit  int
}

// ImportResult is the new table and how many rows it got.
type ImportResult struct {
	Table core.Table `json:"table"`
	Rows  int        `json:"rows"`
}

// Import reads records from the CRM into a new table.
func (p *CrmPusher) Import(ctx context.Context, id, object string, req ImportRequest) (ImportResult, error) {
	if err := p.Resolve(id, object); err != nil {
		return ImportResult{}, err
	}
	if req.Limit < 1 || req.Limit > crm.MaxImport {
		return ImportResult{}, httpErr(400, "limit must be from 1 to %s", "10,000")
	}
	if req.Fields != nil && len(req.Fields) == 0 {
		return ImportResult{}, httpErr(400, "pick at least one field to import")
	}
	k, err := p.kind(id)
	if err != nil {
		return ImportResult{}, err
	}
	known, err := p.fields(ctx, k, object)
	if err != nil {
		return ImportResult{}, upstream(err)
	}
	byName := map[string]crm.Property{}
	for _, f := range known {
		byName[f.Name] = f
	}
	var fields []crm.Property
	seen := map[string]bool{}
	if req.Fields == nil {
		// Defaults the account doesn't have (a deleted custom field, a different edition) are skipped.
		for _, name := range k.defaults[object] {
			if f, ok := byName[name]; ok {
				fields = append(fields, f)
			}
		}
	} else {
		for _, name := range req.Fields {
			f, ok := byName[name]
			if !ok {
				return ImportResult{}, httpErr(400, "%s has no %s field named %s", k.name, object, name)
			}
			if !seen[name] {
				seen[name] = true
				fields = append(fields, f)
			}
		}
	}
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.Name
	}
	pulled, err := k.list(ctx, object, names, req.Limit)
	if err != nil {
		return ImportResult{}, upstream(err)
	}
	if len(pulled) > MaxRows {
		pulled = pulled[:MaxRows]
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = k.name + " " + object
	}
	var t core.Table
	var rows []core.Row
	var colIDs []string
	err = p.Store.Tx(func(tx *store.Store) error {
		var err error
		if t, err = tx.CreateTable(name); err != nil {
			return err
		}
		taken := map[string]int{}
		unique := func(n string) string {
			key := strings.ToLower(n)
			taken[key]++
			if taken[key] > 1 {
				return fmt.Sprintf("%s (%d)", n, taken[key])
			}
			return n
		}
		cols := make([]core.Column, len(fields))
		for i, f := range fields {
			if cols[i], err = tx.AddColumn(t.ID, unique(f.Label), core.ColumnConfig{Type: "text"}); err != nil {
				return err
			}
		}
		for _, c := range cols {
			colIDs = append(colIDs, c.ID)
		}
		idCol, err := tx.AddColumn(t.ID, unique(k.idColumn[object]), core.ColumnConfig{Type: "text"})
		if err != nil {
			return err
		}
		cells := make([]map[string]core.Cell, len(pulled))
		for i, rec := range pulled {
			cells[i] = map[string]core.Cell{idCol.ID: core.Text(rec.ID)}
			for j, f := range fields {
				if v := strings.TrimSpace(rec.Values[f.Name]); v != "" {
					cells[i][cols[j].ID] = core.Text(v)
				}
			}
		}
		rows, err = tx.AddRows(t.ID, cells)
		return err
	})
	if err != nil {
		return ImportResult{}, err
	}
	links := make([]store.CrmLink, len(rows))
	for i, row := range rows {
		links[i] = store.CrmLink{RowID: row.ID, RemoteID: pulled[i].ID}
	}
	if err := p.Store.SetCrmLinks(id, object, links); err != nil {
		return ImportResult{}, err
	}
	// Which field went into which column, for a scheduled pull (labels can repeat).
	byField := map[string]string{}
	for i, f := range fields {
		byField[f.Name] = colIDs[i]
	}
	if raw, err := json.Marshal(byField); err == nil {
		if err := p.Store.SetSetting(importFieldsKey(t.ID), string(raw)); err != nil {
			return ImportResult{}, err
		}
	}
	n := len(rows)
	t.RowCount = &n
	return ImportResult{Table: t, Rows: n}, nil
}

// readImportRequest reads {name, fields, limit} from the body.
func readImportRequest(r *http.Request) (ImportRequest, error) {
	req := ImportRequest{Limit: DefaultImportLimit}
	body, err := ReadJSON(r, false)
	if err != nil {
		return req, err
	}
	if v, ok := body["name"]; ok && v != nil {
		s, ok := v.(string)
		if !ok || len([]rune(s)) > 200 {
			return req, httpErr(400, "name must be text, up to 200 characters")
		}
		req.Name = s
	}
	if v, ok := body["fields"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok {
			return req, httpErr(400, "fields must be a list of field names")
		}
		req.Fields = []string{}
		for _, item := range list {
			s, ok := item.(string)
			if !ok {
				return req, httpErr(400, "fields must be a list of field names")
			}
			req.Fields = append(req.Fields, s)
		}
	}
	if v, ok := body["limit"]; ok && v != nil {
		n, ok := v.(float64)
		if !ok || n != float64(int(n)) {
			return req, httpErr(400, "limit must be a whole number")
		}
		req.Limit = int(n)
	}
	return req, nil
}
