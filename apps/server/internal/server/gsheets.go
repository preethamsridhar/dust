package server

// Google Sheets: import a tab as a new table, and write a table into a tab (replacing what's
// there), remembering where so the next write goes to the same place.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets"
)

const maxTabTitle = 100

type lastSheetExport struct {
	URL  string `json:"url"`
	Tab  string `json:"tab"`
	Rows int    `json:"rows"`
	At   string `json:"at"`
}

func (a *app) lastSheetExport(tableID string) *lastSheetExport {
	var l lastSheetExport
	raw := a.Store.GetSetting("sheets_export:" + tableID)
	if raw == "" || json.Unmarshal([]byte(raw), &l) != nil {
		return nil
	}
	return &l
}

func sheetsClient(a *app) (*gsheets.Client, error) {
	c, err := a.Settings.GoogleSheets()
	if err != nil {
		return nil, httpErr(400, "%s", err.Error())
	}
	return c, nil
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
	ref, err := gsheets.ParseSheetURL(link)
	if err != nil {
		return httpErr(400, "%s", err.Error())
	}
	c, err := sheetsClient(a)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	rows, title, err := c.Read(ctx, ref, tab)
	if err != nil {
		return httpErr(502, "%s", err.Error())
	}
	if len(rows) == 0 {
		return httpErr(400, "that tab is empty: its first row should be the column names")
	}
	if len(rows)-1 > MaxRows {
		return httpErr(400, "too many rows (max %d)", MaxRows)
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = title
	}
	if name == "" {
		name = "Google Sheet"
	}
	t, err := a.tableFromRows(name, rows[0], rows[1:])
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
		"last":       a.lastSheetExport(t.ID),
	})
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
	last := a.lastSheetExport(t.ID)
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
		return httpErr(400, "a tab name has 100 characters at most")
	}
	ref, err := gsheets.ParseSheetURL(link)
	if err != nil {
		return httpErr(400, "%s", err.Error())
	}
	c, err := sheetsClient(a)
	if err != nil {
		return err
	}
	if c.Key == nil {
		return httpErr(400, "writing to Google Sheets needs a Google service account: add its JSON key in Settings, then share the sheet with its address")
	}
	columns, err := a.Store.ListColumns(t.ID)
	if err != nil {
		return err
	}
	rows, err := a.Store.ListRows(t.ID)
	if err != nil {
		return err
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
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	res, err := c.Write(ctx, ref, tab, header, values)
	if err != nil {
		var input *gsheets.InputError
		if errors.As(err, &input) {
			return httpErr(400, "%s", err.Error())
		}
		return httpErr(502, "%s", err.Error())
	}
	saved, _ := json.Marshal(lastSheetExport{URL: strings.TrimSpace(link), Tab: res.Tab, Rows: res.Rows, At: time.Now().UTC().Format(time.RFC3339)})
	if err := a.Store.SetSetting("sheets_export:"+t.ID, string(saved)); err != nil {
		return err
	}
	return WriteJSON(w, 200, res)
}
