package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/bqexport"
	"github.com/preethamsridhar/dust/apps/server/internal/gsheets"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// NoGoogleKeyMessage tells someone how to let Dust reach BigQuery.
const NoGoogleKeyMessage = "No Google service account key: add one in Settings (the same key Google Sheets uses) or set DUST_GOOGLE_SERVICE_ACCOUNT"

// lastBQExport is where a table was last exported to in BigQuery.
type lastBQExport struct {
	Project string `json:"project,omitempty"`
	Dataset string `json:"dataset"`
	Table   string `json:"table"`
	Rows    int    `json:"rows"`
	At      string `json:"at"`
}

func (a *app) lastBigQueryExport(tableID string) *lastBQExport {
	raw := a.Store.GetSetting("bq_export:" + tableID)
	if raw == "" {
		return nil
	}
	var l lastBQExport
	if json.Unmarshal([]byte(raw), &l) != nil {
		return nil
	}
	return &l
}

// BigQuery is a BigQuery client on the Google service account key, or nil with no key. It is kept
// while the key is the same so its access token is reused. DUST_BIGQUERY_URL points it at a
// stand-in for tests.
func (s *Settings) BigQuery() (*bqexport.Client, error) {
	raw := s.googleKey()
	if raw == "" {
		return nil, nil
	}
	s.sheetsMu.Lock()
	defer s.sheetsMu.Unlock()
	if s.bq != nil && s.bqKey == raw {
		return s.bq, nil
	}
	key, err := gsheets.ParseKey(raw)
	if err != nil {
		return nil, fmt.Errorf("the Google service account key: %w", err)
	}
	s.bq, s.bqKey = &bqexport.Client{Key: key, BaseURL: s.env["DUST_BIGQUERY_URL"]}, raw
	return s.bq, nil
}

// bqExportInfo says whether a key is set, its address and project, the table's last export and the
// default target.
func (a *app) bqExportInfo(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	c, _ := a.Settings.BigQuery()
	out := map[string]any{
		"configured":     c != nil,
		"defaultDataset": "dust",
		"defaultTable":   pgexport.TableName(t.Name),
		"last":           a.lastBigQueryExport(t.ID),
	}
	if c != nil {
		out["email"], out["project"] = c.Key.Email, orNil(c.Key.ProjectID)
	}
	return WriteJSON(w, 200, out)
}

// bqExport mirrors the table into BigQuery: {project?, dataset?, table?}, defaulting to the last
// export's target, else dust.<table name> in the key's own project.
func (a *app) bqExport(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, true)
	if err != nil {
		return err
	}
	target := bqexport.Target{Dataset: "dust", Table: pgexport.TableName(t.Name)}
	if last := a.lastBigQueryExport(t.ID); last != nil {
		target = bqexport.Target{Project: last.Project, Dataset: last.Dataset, Table: last.Table}
	}
	for k, dst := range map[string]*string{"project": &target.Project, "dataset": &target.Dataset, "table": &target.Table} {
		if v, ok := body[k].(string); ok && v != "" {
			*dst = v
		}
	}
	if err := target.Check(); err != nil {
		return httpErr(400, "%s", err.Error())
	}
	c, err := a.Settings.BigQuery()
	if err != nil {
		return httpErr(400, "%s", err.Error())
	}
	if c == nil {
		return httpErr(400, "%s", NoGoogleKeyMessage)
	}
	if target.Project == "" {
		// Remembered as the project it went to, so a key from another project later doesn't move it.
		target.Project = c.Key.ProjectID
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
	last, _ := json.Marshal(lastBQExport{Project: target.Project, Dataset: target.Dataset, Table: target.Table, Rows: res.Rows, At: time.Now().UTC().Format(time.RFC3339)})
	if err := a.Store.SetSetting("bq_export:"+t.ID, string(last)); err != nil {
		return err
	}
	return WriteJSON(w, 200, res)
}
