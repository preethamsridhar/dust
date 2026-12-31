package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/dbxexport"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// NoDatabricksMessage tells someone how to let Dust reach Databricks.
const NoDatabricksMessage = "No Databricks connection: add one in Settings (the SQL warehouse and an access token) or set DUST_DATABRICKS_URL and DUST_DATABRICKS_TOKEN"

// lastDBXExport is where a table was last exported to in Databricks.
type lastDBXExport struct {
	Catalog string `json:"catalog"`
	Schema  string `json:"schema"`
	Table   string `json:"table"`
	Rows    int    `json:"rows"`
	At      string `json:"at"`
}

func (a *app) lastDatabricksExport(tableID string) *lastDBXExport {
	raw := a.Store.GetSetting("dbx_export:" + tableID)
	if raw == "" {
		return nil
	}
	var l lastDBXExport
	if json.Unmarshal([]byte(raw), &l) != nil {
		return nil
	}
	return &l
}

// databricksURL is the connection: Settings first, then DUST_DATABRICKS_URL.
func (s *Settings) databricksURL() string {
	return first(s.store.GetSetting("key:databricks"), strings.TrimSpace(s.env["DUST_DATABRICKS_URL"]))
}

// databricksToken is the access token: Settings first, then DUST_DATABRICKS_TOKEN.
func (s *Settings) databricksToken() string {
	return first(s.store.GetSetting("key:databricks_token"), strings.TrimSpace(s.env["DUST_DATABRICKS_TOKEN"]))
}

// Databricks is a client for the connection and token, or nil without both. DUST_DATABRICKS_API_URL
// points it at a stand-in for tests.
func (s *Settings) Databricks() (*dbxexport.Client, error) {
	rawURL, token := s.databricksURL(), s.databricksToken()
	if rawURL == "" || token == "" {
		return nil, nil
	}
	conn, err := dbxexport.ParseURL(rawURL)
	if err != nil {
		return nil, err
	}
	return &dbxexport.Client{Conn: conn, Token: token, BaseURL: s.env["DUST_DATABRICKS_API_URL"]}, nil
}

// describeDatabricks is what Settings may show: where the connection and token come from, and the
// connection (which has nothing secret in it).
func (s *Settings) describeDatabricks() map[string]any {
	out := map[string]any{"source": s.source("databricks", "DUST_DATABRICKS_URL"), "tokenSource": s.source("databricks_token", "DUST_DATABRICKS_TOKEN")}
	if conn, err := dbxexport.ParseURL(s.databricksURL()); err == nil {
		out["target"] = conn.String()
	}
	return out
}

func checkDatabricksSetting(id, v string) error {
	if id == "databricks" {
		_, err := dbxexport.ParseURL(v)
		return err
	}
	return nil
}

// dbxExportInfo says whether Databricks is set up, where, the table's last export and the default
// target.
func (a *app) dbxExportInfo(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	c, cerr := a.Settings.Databricks()
	out := map[string]any{
		"configured":    c != nil,
		"defaultSchema": "dust",
		"defaultTable":  pgexport.TableName(t.Name),
		"last":          a.lastDatabricksExport(t.ID),
	}
	if cerr != nil {
		out["problem"] = cerr.Error()
	}
	if c != nil {
		out["catalog"], out["host"] = c.Conn.Catalog, c.Conn.Host
	}
	return WriteJSON(w, 200, out)
}

// dbxExport mirrors the table into Databricks: {catalog?, schema?, table?}, defaulting to the last
// export's target, else dust.<table name> in the connection's catalog.
func (a *app) dbxExport(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, true)
	if err != nil {
		return err
	}
	target := dbxexport.Target{Schema: "dust", Table: pgexport.TableName(t.Name)}
	if last := a.lastDatabricksExport(t.ID); last != nil {
		target = dbxexport.Target{Catalog: last.Catalog, Schema: last.Schema, Table: last.Table}
	}
	for k, dst := range map[string]*string{"catalog": &target.Catalog, "schema": &target.Schema, "table": &target.Table} {
		if v, ok := body[k].(string); ok && strings.TrimSpace(v) != "" {
			*dst = strings.TrimSpace(v)
		}
	}
	if err := target.Check(); err != nil {
		return httpErr(400, "%s", err.Error())
	}
	c, err := a.Settings.Databricks()
	if err != nil {
		return httpErr(400, "the Databricks settings: %v", err)
	}
	if c == nil {
		return httpErr(400, "%s", NoDatabricksMessage)
	}
	if target.Catalog == "" {
		// Remembered as the catalog it went to, so changing the connection later doesn't move it.
		target.Catalog = c.Conn.Catalog
	}
	header, rows, err := a.exportRows(t.ID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	res, err := c.Export(ctx, target, header, rows)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		return httpErr(502, "%s", err.Error())
	}
	last, _ := json.Marshal(lastDBXExport{Catalog: strings.ToLower(target.Catalog), Schema: strings.ToLower(target.Schema), Table: strings.ToLower(target.Table), Rows: res.Rows, At: time.Now().UTC().Format(time.RFC3339)})
	if err := a.Store.SetSetting("dbx_export:"+t.ID, string(last)); err != nil {
		return err
	}
	return WriteJSON(w, 200, res)
}
