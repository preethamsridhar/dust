package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// NoPostgresMessage tells someone how to give Dust a Postgres connection.
const NoPostgresMessage = "No Postgres connection: add one in Settings or set DUST_POSTGRES_URL"

// exportRows is a table's columns and rows, as a warehouse export takes them.
func (a *app) exportRows(tableID string) ([]pgexport.Column, []pgexport.Row, error) {
	columns, err := a.Store.ListColumns(tableID)
	if err != nil {
		return nil, nil, err
	}
	rows, err := a.Store.ListRows(tableID)
	if err != nil {
		return nil, nil, err
	}
	header := make([]pgexport.Column, len(columns))
	for i, c := range columns {
		header[i] = pgexport.Column{Key: c.ID, Name: c.Name}
	}
	out := make([]pgexport.Row, len(rows))
	for i, row := range rows {
		values := make([]*string, len(columns))
		for j, c := range columns {
			if cell, ok := row.Cells[c.ID]; ok && cell.Value != nil {
				values[j] = cell.Value
			}
		}
		out[i] = pgexport.Row{ID: row.ID, Values: values}
	}
	return header, out, nil
}

// lastExport is where a table was last exported to, kept so the next export can go there too.
type lastExport struct {
	Schema string `json:"schema"`
	Table  string `json:"table"`
	Rows   int    `json:"rows"`
	At     string `json:"at"`
}

func (a *app) lastPgExport(tableID string) *lastExport {
	raw := a.Store.GetSetting("pg_export:" + tableID)
	if raw == "" {
		return nil
	}
	var l lastExport
	if json.Unmarshal([]byte(raw), &l) != nil {
		return nil
	}
	return &l
}

// pgExportInfo says whether a connection is set, where it points (no password), the table's last
// export and the default target name.
func (a *app) pgExportInfo(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	return WriteJSON(w, 200, map[string]any{
		"configured":   a.Settings.PostgresURL() != "",
		"target":       orNil(a.Settings.PostgresTarget()),
		"defaultTable": pgexport.TableName(t.Name),
		"last":         a.lastPgExport(t.ID),
	})
}

// pgExport mirrors the table into Postgres: {schema?, table?}, defaulting to the last export's
// target, else public.<table name>.
func (a *app) pgExport(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, true)
	if err != nil {
		return err
	}
	target := pgexport.Target{Table: pgexport.TableName(t.Name)}
	if last := a.lastPgExport(t.ID); last != nil {
		target = pgexport.Target{Schema: last.Schema, Table: last.Table}
	}
	if v, ok := body["table"].(string); ok && v != "" {
		target.Table = v
	}
	if v, ok := body["schema"].(string); ok && v != "" {
		target.Schema = v
	}
	if target.Schema == "" {
		target.Schema = "public"
	}
	if err := pgexport.CheckName("schema", target.Schema); err != nil {
		return httpErr(400, "%s", err.Error())
	}
	if err := pgexport.CheckName("table", target.Table); err != nil {
		return httpErr(400, "%s", err.Error())
	}
	url := a.Settings.PostgresURL()
	if url == "" {
		return httpErr(400, "%s", NoPostgresMessage)
	}
	header, out, err := a.exportRows(t.ID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	res, err := pgexport.Export(ctx, url, target, header, out)
	if err != nil {
		return httpErr(502, "%s", err.Error())
	}
	last, _ := json.Marshal(lastExport{Schema: target.Schema, Table: target.Table, Rows: res.Rows, At: time.Now().UTC().Format(time.RFC3339)})
	if err := a.Store.SetSetting("pg_export:"+t.ID, string(last)); err != nil {
		return err
	}
	return WriteJSON(w, 200, res)
}
