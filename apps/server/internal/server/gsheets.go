package server

// Google Sheets: import a tab as a new table, and write a table into a tab (replacing what's
// there), remembering where so the next write goes to the same place. The work is in Ops, shared
// by the API, MCP and (through the API) the command line.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/gsheets"
)

const maxTabTitle = 100

type lastSheetExport struct {
	URL  string `json:"url"`
	Tab  string `json:"tab"`
	Rows int    `json:"rows"`
	At   string `json:"at"`
}

// SheetExport is what writing a table into a tab did, and the address the sheet is shared with.
type SheetExport struct {
	gsheets.WriteResult
	SharedWith string `json:"sharedWith"`
}

func (d *Ops) lastSheetExport(tableID string) *lastSheetExport {
	var l lastSheetExport
	raw := d.Store.GetSetting("sheets_export:" + tableID)
	if raw == "" || json.Unmarshal([]byte(raw), &l) != nil {
		return nil
	}
	return &l
}

func sheetsClient(settings *Settings) (*gsheets.Client, error) {
	c, err := settings.GoogleSheets()
	if err != nil {
		return nil, httpErr(400, "%s", err.Error())
	}
	return c, nil
}

// ImportSheet makes a table from a Google Sheet's tab: the one named, else the link's, else the
// first. The table is named name, else after the tab (known with a service account), else
// "Google Sheet".
func (d *Ops) ImportSheet(ctx context.Context, settings *Settings, link, tab, name string) (core.Table, error) {
	ref, err := gsheets.ParseSheetURL(link)
	if err != nil {
		return core.Table{}, httpErr(400, "%s", err.Error())
	}
	c, err := sheetsClient(settings)
	if err != nil {
		return core.Table{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	rows, title, err := c.Read(ctx, ref, tab)
	if err != nil {
		return core.Table{}, httpErr(502, "%s", err.Error())
	}
	if len(rows) == 0 {
		return core.Table{}, httpErr(400, "that tab is empty: its first row should be the column names")
	}
	if len(rows)-1 > MaxRows {
		return core.Table{}, httpErr(400, "too many rows (max %d)", MaxRows)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = title
	}
	if name == "" {
		name = "Google Sheet"
	}
	return d.TableFromRows(name, rows[0], rows[1:])
}

// ExportSheet writes the table into a tab: link and tab default to the last export's, the tab to
// the table's name.
func (d *Ops) ExportSheet(ctx context.Context, settings *Settings, t *core.Table, link, tab string) (SheetExport, error) {
	last := d.lastSheetExport(t.ID)
	if strings.TrimSpace(link) == "" && last != nil {
		link = last.URL
	}
	if strings.TrimSpace(tab) == "" {
		tab = defaultTab(t.Name)
		if last != nil && last.URL == link {
			tab = last.Tab
		}
	}
	if len([]rune(strings.TrimSpace(tab))) > maxTabTitle {
		return SheetExport{}, httpErr(400, "a tab name has 100 characters at most")
	}
	ref, err := gsheets.ParseSheetURL(link)
	if err != nil {
		return SheetExport{}, httpErr(400, "%s", err.Error())
	}
	c, err := sheetsClient(settings)
	if err != nil {
		return SheetExport{}, err
	}
	if c.Key == nil {
		return SheetExport{}, httpErr(400, "writing to Google Sheets needs a Google service account: add its JSON key in Settings, then share the sheet with its address")
	}
	columns, err := d.Store.ListColumns(t.ID)
	if err != nil {
		return SheetExport{}, err
	}
	rows, err := d.Store.ListRows(t.ID)
	if err != nil {
		return SheetExport{}, err
	}
	header := make([]string, len(columns))
	for i, col := range columns {
		header[i] = col.Name
	}
	values := make([][]string, len(rows))
	for i, row := range rows {
		values[i] = make([]string, len(columns))
		for j, col := range columns {
			if cell, ok := row.Cells[col.ID]; ok && cell.Value != nil {
				values[i][j] = *cell.Value
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res, err := c.Write(ctx, ref, tab, header, values)
	if err != nil {
		var input *gsheets.InputError
		if errors.As(err, &input) {
			return SheetExport{}, httpErr(400, "%s", err.Error())
		}
		return SheetExport{}, httpErr(502, "%s", err.Error())
	}
	saved, _ := json.Marshal(lastSheetExport{URL: strings.TrimSpace(link), Tab: res.Tab, Rows: res.Rows, At: time.Now().UTC().Format(time.RFC3339)})
	if err := d.Store.SetSetting("sheets_export:"+t.ID, string(saved)); err != nil {
		return SheetExport{}, err
	}
	return SheetExport{WriteResult: res, SharedWith: c.Key.Email}, nil
}

func defaultTab(name string) string {
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > maxTabTitle {
		name = string(r[:maxTabTitle])
	}
	if name == "" {
		return "Dust export"
	}
	return name
}

// importSheet makes a table from a Google Sheet's tab: {url, tab?, name?}.
func (a *app) importSheet(w http.ResponseWriter, r *http.Request) error {
	body, err := ReadJSON(r, true)
	if err != nil {
		return err
	}
	link, _ := body["url"].(string)
	tab, _ := body["tab"].(string)
	name, _ := body["name"].(string)
	t, err := a.ops.ImportSheet(r.Context(), a.Settings, link, tab, name)
	if err != nil {
		return err
	}
	return WriteJSON(w, 201, t)
}

// sheetsInfo says whether Dust can write to Google Sheets, the address to share sheets with, the
// default tab and the table's last export.
func (a *app) sheetsInfo(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	email := a.Settings.GoogleEmail()
	return WriteJSON(w, 200, map[string]any{
		"configured": email != "",
		"email":      orNil(email),
		"defaultTab": defaultTab(t.Name),
		"last":       a.ops.lastSheetExport(t.ID),
	})
}

// exportSheet writes the table into a tab: {url?, tab?}, defaulting to the last export's.
func (a *app) exportSheet(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, true)
	if err != nil {
		return err
	}
	link, _ := body["url"].(string)
	tab, _ := body["tab"].(string)
	res, err := a.ops.ExportSheet(r.Context(), a.Settings, t, link, tab)
	if err != nil {
		return err
	}
	return WriteJSON(w, 200, res)
}
