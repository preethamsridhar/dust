package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/fivetran"
)

// lastFivetran is where a table was last sent in Fivetran, kept so the next send can go there too.
// The secret is kept apart, and never sent to the browser.
type lastFivetran struct {
	URL       string `json:"url"`
	Header    string `json:"header"`
	HasSecret bool   `json:"hasSecret"`
	Rows      int    `json:"rows"`
	At        string `json:"at"`
}

func (a *app) lastFivetran(tableID string) *lastFivetran {
	raw := a.Store.GetSetting("fivetran_export:" + tableID)
	if raw == "" {
		return nil
	}
	var l lastFivetran
	if json.Unmarshal([]byte(raw), &l) != nil {
		return nil
	}
	return &l
}

// fivetranInfo is the table's last send to Fivetran, if any.
func (a *app) fivetranInfo(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	return WriteJSON(w, 200, map[string]any{"last": a.lastFivetran(t.ID)})
}

// fivetranExport sends every row to a Fivetran webhook connection: {url?, header?, secret?},
// defaulting to the last send's (secret included). A new header without a secret clears it.
func (a *app) fivetranExport(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, true)
	if err != nil {
		return err
	}
	var target fivetran.Target
	if last := a.lastFivetran(t.ID); last != nil {
		target = fivetran.Target{URL: last.URL, Header: last.Header, Secret: a.Store.GetSetting("fivetran_secret:" + t.ID)}
	}
	if v, ok := body["url"].(string); ok && v != "" {
		// A secret belongs to its connection: another URL doesn't get it.
		if strings.TrimSpace(v) != target.URL {
			target.Secret = ""
		}
		target.URL = v
	}
	if v, ok := body["header"].(string); ok {
		if v != target.Header {
			target.Secret = ""
		}
		target.Header = v
	}
	if v, ok := body["secret"].(string); ok && v != "" {
		target.Secret = v
	}
	if target.URL == "" {
		return httpErr(400, "paste the webhook URL of a Fivetran Webhooks connection")
	}
	target, err = target.Check()
	if err != nil {
		return httpErr(400, "%s", err.Error())
	}
	header, rows, err := a.exportRows(t.ID)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	pc := a.Runner.providerContext()
	res, err := fivetran.Send(ctx, &pc, target, t.Name, header, rows, time.Now())
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		return httpErr(502, "%s", err.Error())
	}
	last, _ := json.Marshal(lastFivetran{URL: target.URL, Header: target.Header, HasSecret: target.Secret != "", Rows: res.Rows, At: time.Now().UTC().Format(time.RFC3339)})
	if err := a.Store.SetSetting("fivetran_export:"+t.ID, string(last)); err != nil {
		return err
	}
	if err := a.Store.SetSetting("fivetran_secret:"+t.ID, target.Secret); err != nil {
		return err
	}
	return WriteJSON(w, 200, res)
}
