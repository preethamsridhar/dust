package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// Saved columns are reusable building blocks: a column set up once (a waterfall, an AI prompt, an
// HTTP call, a score, a lookup) is saved and added to any table. Column ids in its config are kept
// as column names, and turned back into the target table's columns when it is added: by the same
// name, or the column picked for it.

// SavedColumn is a column saved for other tables.
type SavedColumn struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
	// Config is the column's config with column ids replaced by column names.
	Config map[string]any `json:"config"`
	// Needs are the columns it reads, by name, in the order they appear.
	Needs   []string `json:"needs"`
	SavedAt string   `json:"savedAt"`
}

const (
	savedColumnsKey = "saved_columns"
	maxSavedColumns = 200
)

var savedMu sync.Mutex

var placeholderRe = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

// columnRefs calls f on every config field that holds a column id of this table, and replaces it
// with what f returns.
func columnRefs(cfg map[string]any, f func(string) (string, error)) error {
	one := func(m map[string]any, k string) error {
		s, ok := m[k].(string)
		if !ok || s == "" {
			return nil
		}
		v, err := f(s)
		if err != nil {
			return err
		}
		m[k] = v
		return nil
	}
	rules := func(v any) error {
		list, _ := v.([]any)
		for _, r := range list {
			if m, ok := r.(map[string]any); ok {
				if err := one(m, "columnId"); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := one(cfg, "source"); err != nil {
		return err
	}
	if err := rules(cfg["rules"]); err != nil {
		return err
	}
	if in, ok := cfg["inputs"].(map[string]any); ok {
		keys := make([]string, 0, len(in))
		for k := range in {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := one(in, k); err != nil {
				return err
			}
		}
	}
	if when, ok := cfg["when"].(map[string]any); ok {
		if err := rules(when["rules"]); err != nil {
			return err
		}
	}
	if cfg["type"] == "lookup" {
		return one(cfg, "key")
	}
	return nil
}

// templateFields calls f on every text in the config that can hold {{Column}} placeholders.
func templateFields(cfg map[string]any, f func(string) string) {
	for _, k := range []string{"template", "prompt", "url", "body"} {
		if s, ok := cfg[k].(string); ok {
			cfg[k] = f(s)
		}
	}
	if hs, ok := cfg["headers"].([]any); ok {
		for _, h := range hs {
			if m, ok := h.(map[string]any); ok {
				if s, ok := m["value"].(string); ok {
					m["value"] = f(s)
				}
			}
		}
	}
}

func configMap(cfg core.ColumnConfig) (map[string]any, error) {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(raw, &m)
}

func (d *Ops) savedColumns() []SavedColumn {
	var list []SavedColumn
	if raw := d.Store.GetSetting(savedColumnsKey); raw != "" {
		_ = json.Unmarshal([]byte(raw), &list)
	}
	if list == nil {
		list = []SavedColumn{}
	}
	return list
}

func (d *Ops) writeSavedColumns(list []SavedColumn) error {
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return d.Store.SetSetting(savedColumnsKey, string(raw))
}

// SavedColumns lists the saved columns, oldest first.
func (d *Ops) SavedColumns() []SavedColumn {
	savedMu.Lock()
	defer savedMu.Unlock()
	return d.savedColumns()
}

// SaveColumn saves a column for other tables, under name (default: the column's); a saved column
// of the same name is replaced.
func (d *Ops) SaveColumn(tableID, columnID, name string) (*SavedColumn, error) {
	columns, err := d.Store.ListColumns(tableID)
	if err != nil {
		return nil, err
	}
	var col *core.Column
	byID := map[string]string{}
	byName := map[string]string{}
	for i, c := range columns {
		byID[c.ID] = c.Name
		byName[strings.ToLower(c.Name)] = c.Name
		if c.ID == columnID {
			col = &columns[i]
		}
	}
	if col == nil {
		return nil, httpErr(404, "column not found")
	}
	if col.Type == "text" {
		return nil, httpErr(400, "Only enrichment, AI, HTTP, formula and lookup columns can be saved: a text column has nothing to reuse.")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = col.Name
	}
	if len([]rune(name)) > 100 {
		return nil, httpErr(400, "the name is too long (100 characters at most)")
	}
	cfg, err := configMap(col.Config)
	if err != nil {
		return nil, err
	}
	needs := []string{}
	seen := map[string]bool{}
	need := func(n string) {
		if !seen[strings.ToLower(n)] {
			seen[strings.ToLower(n)] = true
			needs = append(needs, n)
		}
	}
	if err := columnRefs(cfg, func(id string) (string, error) {
		n, ok := byID[id]
		if !ok {
			return "", httpErr(400, "the column reads a column that no longer exists: edit it first")
		}
		need(n)
		return n, nil
	}); err != nil {
		return nil, err
	}
	// Placeholders count when they named a column (an HTTP column can also hold {{secret.X}}, say).
	templateFields(cfg, func(s string) string {
		for _, m := range placeholderRe.FindAllStringSubmatch(s, -1) {
			if n, ok := byName[strings.ToLower(m[1])]; ok {
				need(n)
			}
		}
		return s
	})
	// The schedule's champion table stays; everything else about the column comes along.
	saved := SavedColumn{ID: store.NewID("scol"), Name: name, Type: string(col.Type), Config: cfg, Needs: needs, SavedAt: store.NowISO()}

	savedMu.Lock()
	defer savedMu.Unlock()
	list := d.savedColumns()
	for i, s := range list {
		if strings.EqualFold(s.Name, name) {
			saved.ID = s.ID
			list[i] = saved
			return &saved, d.writeSavedColumns(list)
		}
	}
	if len(list) >= maxSavedColumns {
		return nil, httpErr(400, "There are %d saved columns already: delete some first.", maxSavedColumns)
	}
	list = append(list, saved)
	return &saved, d.writeSavedColumns(list)
}

// DeleteSavedColumn forgets a saved column.
func (d *Ops) DeleteSavedColumn(id string) error {
	savedMu.Lock()
	defer savedMu.Unlock()
	list := d.savedColumns()
	for i, s := range list {
		if s.ID == id {
			return d.writeSavedColumns(append(list[:i], list[i+1:]...))
		}
	}
	return httpErr(404, "saved column not found")
}

// findSaved finds a saved column by id, else by name (case-insensitive).
func (d *Ops) findSaved(ref string) (*SavedColumn, error) {
	for _, s := range d.SavedColumns() {
		if s.ID == ref || strings.EqualFold(s.Name, strings.TrimSpace(ref)) {
			return &s, nil
		}
	}
	return nil, httpErr(404, "saved column not found")
}

// AddSavedColumn adds a saved column to a table, as name (default: the saved name). inputs picks
// a column (by id or name) for a needed column the table doesn't have under the same name.
func (d *Ops) AddSavedColumn(tableID, ref, name string, inputs map[string]string) (*core.Column, error) {
	saved, err := d.findSaved(ref)
	if err != nil {
		return nil, err
	}
	columns, err := d.Store.ListColumns(tableID)
	if err != nil {
		return nil, err
	}
	find := func(v string) *core.Column {
		for i, c := range columns {
			if c.ID == v {
				return &columns[i]
			}
		}
		for i, c := range columns {
			if strings.EqualFold(c.Name, strings.TrimSpace(v)) {
				return &columns[i]
			}
		}
		return nil
	}
	picked := map[string]string{}
	for k, v := range inputs {
		picked[strings.ToLower(k)] = v
	}
	// Each needed name -> the target column.
	target := map[string]*core.Column{}
	for _, n := range saved.Needs {
		var c *core.Column
		if p, ok := picked[strings.ToLower(n)]; ok && strings.TrimSpace(p) != "" {
			if c = find(p); c == nil {
				return nil, httpErr(400, "%s: no column %q in this table", n, p)
			}
		} else if c = find(n); c == nil {
			return nil, httpErr(400, "Pick a column for %s: this table has no column of that name.", n)
		}
		target[strings.ToLower(n)] = c
	}
	// A deep copy, so the saved one is left as it is.
	raw, _ := json.Marshal(saved.Config)
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, err
	}
	if err := columnRefs(cfg, func(n string) (string, error) {
		c, ok := target[strings.ToLower(n)]
		if !ok {
			return "", fmt.Errorf("the saved column reads %s, which it doesn't list", n)
		}
		return c.ID, nil
	}); err != nil {
		return nil, err
	}
	templateFields(cfg, func(s string) string {
		return placeholderRe.ReplaceAllStringFunc(s, func(m string) string {
			if c, ok := target[strings.ToLower(placeholderRe.FindStringSubmatch(m)[1])]; ok {
				return "{{" + c.Name + "}}"
			}
			return m
		})
	})
	if strings.TrimSpace(name) == "" {
		name = saved.Name
	}
	return d.CreateColumn(tableID, name, cfg)
}

func (a *app) savedColumnRoutes(api func(string, Handler)) {
	api("GET /saved-columns", func(w http.ResponseWriter, r *http.Request) error {
		return WriteJSON(w, 200, a.ops.SavedColumns())
	})
	api("DELETE /saved-columns/{id}", func(w http.ResponseWriter, r *http.Request) error {
		if err := a.ops.DeleteSavedColumn(r.PathValue("id")); err != nil {
			return err
		}
		return noContent(w)
	})
	api("POST /tables/{id}/columns/{colId}/save", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, true)
		if err != nil {
			return err
		}
		name, _ := body["name"].(string)
		s, err := a.ops.SaveColumn(t.ID, r.PathValue("colId"), name)
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, s)
	})
	api("POST /tables/{id}/saved-columns/{savedId}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, true)
		if err != nil {
			return err
		}
		name, _ := body["name"].(string)
		inputs := map[string]string{}
		if m, ok := body["inputs"].(map[string]any); ok {
			for k, v := range m {
				s, ok := v.(string)
				if !ok {
					return httpErr(400, "inputs.%s must be a column id or name", k)
				}
				inputs[k] = s
			}
		} else if body["inputs"] != nil {
			return httpErr(400, "inputs must be an object: needed column -> column id or name")
		}
		col, err := a.ops.AddSavedColumn(t.ID, r.PathValue("savedId"), name, inputs)
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, col)
	})
}
