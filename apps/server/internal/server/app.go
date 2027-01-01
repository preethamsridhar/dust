package server

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// AppDeps is what the HTTP server is built from.
type AppDeps struct {
	Store    *store.Store
	Settings *Settings
	Runner   *Runner
	Bus      *EventBus
	// Scheduler runs scheduled re-runs; without it, schedules are saved but never fire.
	Scheduler *Scheduler
	// Token, when set, is required as `Authorization: Bearer <token>` on every /api call.
	Token string
	// Now is the clock sessions and sign-in throttling read; time.Now when nil.
	Now func() time.Time
	// WebDir is the built web app to serve at /, if present.
	WebDir string
	// DisableMCP turns off the MCP server at /mcp (on by default).
	DisableMCP bool
	// AllowedHosts are extra host names /mcp answers without a token (besides localhost).
	AllowedHosts []string
	// Sender pushes rows to sending tools; nil makes one (main passes its own, to wait on at shutdown).
	Sender *SendPusher
	// Hooks takes rows POSTed to each table's webhook URL; nil turns webhooks off.
	Hooks *InboundHooks
	// CRM pushes rows to HubSpot, Salesforce, Pipedrive or Attio; nil turns CRM push off.
	CRM *CrmPusher
	// Automations fires each table's automations; nil makes one, started.
	Automations *Automations
	// CrmSync runs scheduled CRM syncs; nil makes one when CRM is set (main passes its own, started).
	CrmSync *CrmSyncer
	// Audiences keeps audience tables in step with their sources; nil makes one, started.
	Audiences *Audiences
	// Refresher refreshes warehouse imports; nil makes one that only refreshes when asked (main passes
	// its own, started, so schedules run).
	Refresher *WarehouseRefresher
	// AgentTasks runs scheduled agent tasks; nil makes one, started.
	AgentTasks *AgentTasks
	// MakeAgentModel builds the in-app agent's model from the Anthropic key; nil uses Claude.
	MakeAgentModel func(apiKey string) (AgentModel, error)
	// Mount adds more routes, outside or under /api.
	Mount func(mux *http.ServeMux, api func(pattern string, h Handler))
}

// Handler is an HTTP handler that may fail with an *HTTPError.
type Handler func(w http.ResponseWriter, r *http.Request) error

const importMaxBytes = 25 << 20

var errNotJSON = &HTTPError{400, "body must be JSON"}

// WriteJSON writes v as JSON with a status.
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, err := w.Write(bytes.TrimRight(b.Bytes(), "\n"))
	return err
}

func noContent(w http.ResponseWriter) error {
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// serve turns a Handler into an http.HandlerFunc that answers errors as {"error": "..."}.
func serve(h Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil {
			return
		}
		var he *HTTPError
		if errors.As(err, &he) {
			_ = WriteJSON(w, he.Status, map[string]string{"error": he.Message})
			return
		}
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			_ = WriteJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "body is too large"})
			return
		}
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		_ = WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal error"})
	}
}

// ReadJSON decodes the request body as a JSON object (an empty object for an empty body when
// allowEmpty), or fails with "body must be JSON".
func ReadJSON(r *http.Request, allowEmpty bool) (map[string]any, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, err
	}
	if allowEmpty && len(bytes.TrimSpace(raw)) == 0 {
		return map[string]any{}, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, errNotJSON
	}
	m, ok := v.(map[string]any)
	if !ok {
		// JavaScript would fail destructuring null; anything else reads as an empty object.
		if v == nil {
			return nil, errNotJSON
		}
		return map[string]any{}, nil
	}
	return m, nil
}

// optString reads a field that must be a string if present: (value, present, error).
func optString(m map[string]any, key string) (*string, error) {
	v, ok := m[key]
	if !ok {
		return nil, nil
	}
	s, isStr := v.(string)
	if !isStr {
		if v == nil {
			return nil, nil
		}
		return nil, httpErr(400, "%s must be text", key)
	}
	return &s, nil
}

func digest(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// SafeEqual compares in constant time, so a token can't be guessed byte by byte.
func SafeEqual(a, b string) bool { return subtle.ConstantTimeCompare(digest(a), digest(b)) == 1 }

type app struct {
	AppDeps
	ops   *Ops
	agent *agent
}

func (a *app) table(id string) (*core.Table, error) {
	t, err := a.Store.GetTable(id)
	if err != nil {
		return nil, err
	}
	if t == nil {
		return nil, httpErr(404, "table not found")
	}
	return t, nil
}

func (a *app) column(tableID, id string) (*core.Column, error) {
	c, err := a.Store.GetColumn(id)
	if err != nil {
		return nil, err
	}
	if c == nil || c.TableID != tableID {
		return nil, httpErr(404, "column not found")
	}
	return c, nil
}

func (a *app) reload(tableID, reason string) { a.Bus.Emit(tableID, Reload(reason)) }

// NewApp builds the HTTP server.
func NewApp(d AppDeps) http.Handler {
	if d.Sender == nil {
		d.Sender = &SendPusher{Store: d.Store, Settings: d.Settings, Bus: d.Bus, Runner: d.Runner}
	}
	if d.CrmSync == nil && d.CRM != nil {
		d.CrmSync = &CrmSyncer{Store: d.Store, CRM: d.CRM, Runner: d.Runner, Bus: d.Bus}
	}
	if d.Audiences == nil {
		d.Audiences = &Audiences{Ops: &Ops{Store: d.Store, Runner: d.Runner, Bus: d.Bus}}
		d.Audiences.Sync()
	}
	if d.Automations == nil {
		d.Automations = &Automations{Store: d.Store, Bus: d.Bus, Sender: d.Sender, CRM: d.CRM}
		if d.Runner != nil {
			d.Automations.Fetch, d.Automations.ResolveHost = d.Runner.o.Fetch, d.Runner.o.ResolveHost
		}
		d.Automations.Start()
	}
	if d.Refresher == nil {
		d.Refresher = &WarehouseRefresher{Store: d.Store, Settings: d.Settings, Runner: d.Runner, Bus: d.Bus}
	}
	a := &app{AppDeps: d, ops: &Ops{Store: d.Store, Runner: d.Runner, Bus: d.Bus, Scheduler: d.Scheduler, Sender: d.Sender, CrmSync: d.CrmSync, Audiences: d.Audiences, Refresher: d.Refresher, Automations: d.Automations}}
	if d.MakeAgentModel == nil {
		d.MakeAgentModel = modelPerKey(func(key string) (AgentModel, error) { return NewClaudeAgent(key) })
	}
	a.agent = newAgent(a.ops, d.Settings, d.MakeAgentModel)
	if a.AgentTasks == nil {
		a.AgentTasks = &AgentTasks{Store: d.Store, Settings: d.Settings, Now: d.Now}
		a.AgentTasks.Start()
	}
	a.AgentTasks.agent = a.agent
	mux := http.NewServeMux()
	api := func(pattern string, h Handler) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" /api"+path, a.auth(a.tableGate(pattern, a.audited(pattern, serve(h)))))
	}

	mux.HandleFunc("GET /api/health", serve(func(w http.ResponseWriter, r *http.Request) error {
		return WriteJSON(w, 200, map[string]bool{"ok": true})
	}))
	api("GET /meta", func(w http.ResponseWriter, r *http.Request) error {
		m := a.Settings.Describe()
		m["recipes"] = core.RecipeList
		m["auth"] = a.Token != "" || a.Store.CountUsers() > 0
		return WriteJSON(w, 200, m)
	})

	// ------------------------------------------------------------ settings

	api("GET /settings", func(w http.ResponseWriter, r *http.Request) error {
		return WriteJSON(w, 200, a.Settings.Describe())
	})
	api("PUT /settings", func(w http.ResponseWriter, r *http.Request) error {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			return err
		}
		var patch SettingsPatch
		if err := json.Unmarshal(raw, &patch); err != nil {
			var check any
			if json.Unmarshal(raw, &check) != nil {
				return errNotJSON
			}
			return httpErr(400, "%s", err.Error())
		}
		if err := a.Settings.Update(patch); err != nil {
			return httpErr(400, "%s", err.Error())
		}
		return WriteJSON(w, 200, a.Settings.Describe())
	})

	// ------------------------------------------------------------ signals

	api("GET /signals", func(w http.ResponseWriter, r *http.Request) error {
		limit := 100
		if q := r.URL.Query().Get("limit"); q != "" {
			if n, err := strconv.ParseFloat(q, 64); err == nil && !math.IsInf(n, 0) {
				limit = int(n)
				if limit == 0 {
					limit = 1
				}
			}
		}
		items, err := a.Store.ListSignals(store.SignalQuery{TableID: r.URL.Query().Get("tableId"), Limit: limit})
		if err != nil {
			return err
		}
		hidden, err := a.hiddenTables(principalOf(r))
		if err != nil {
			return err
		}
		kept := []core.SignalItem{}
		for _, s := range items {
			if !hidden[s.TableID] {
				kept = append(kept, s)
			}
		}
		items = kept
		return WriteJSON(w, 200, items)
	})

	// ------------------------------------------------------------ tables

	api("GET /tables", func(w http.ResponseWriter, r *http.Request) error {
		ts, err := a.Store.ListTables()
		if err != nil {
			return err
		}
		hidden, err := a.hiddenTables(principalOf(r))
		if err != nil {
			return err
		}
		if len(hidden) > 0 {
			kept := ts[:0]
			for _, t := range ts {
				if !hidden[t.ID] {
					kept = append(kept, t)
				}
			}
			ts = kept
		}
		return WriteJSON(w, 200, ts)
	})

	api("POST /tables", func(w http.ResponseWriter, r *http.Request) error {
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		name, _ := body["name"].(string)
		if name = strings.TrimSpace(name); name == "" {
			name = "Untitled table"
		} else if core.NameTooLong(name) {
			return httpErr(400, "%s", core.ErrNameTooLong)
		}
		t, err := a.Store.CreateTable(name)
		if err != nil {
			return err
		}
		for _, n := range []string{"First name", "Last name", "Company domain"} {
			if _, err := a.Store.AddColumn(t.ID, n, core.ColumnConfig{Type: "text"}); err != nil {
				return err
			}
		}
		if _, err := a.Store.AddRows(t.ID, []map[string]core.Cell{{}}); err != nil {
			return err
		}
		return WriteJSON(w, 201, t)
	})

	api("POST /tables/import", func(w http.ResponseWriter, r *http.Request) error {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, importMaxBytes))
		if err != nil {
			return err
		}
		text := string(raw)
		rows := core.ParseCSV(text, core.SniffDelimiter(text))
		if len(rows) < 1 {
			return httpErr(400, "the file is empty")
		}
		header, data := rows[0], rows[1:]
		if len(data) > MaxRows {
			return httpErr(400, "too many rows (max %d)", MaxRows)
		}
		name := strings.TrimSpace(r.URL.Query().Get("name"))
		if name == "" {
			name = "Imported table"
		}
		t, err := a.ops.TableFromRows(name, header, data)
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, t)
	})

	// A table's columns without its rows (the column dialog reads another table's for a lookup).
	api("GET /tables/{id}/columns", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		columns, err := a.Store.ListColumns(t.ID)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, columns)
	})

	api("GET /tables/{id}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		columns, err := a.Store.ListColumns(t.ID)
		if err != nil {
			return err
		}
		rows, err := a.Store.ListRows(t.ID)
		if err != nil {
			return err
		}
		runs := map[string]RunStatus{}
		for _, c := range columns {
			runs[c.ID] = a.Runner.Status(c.ID)
		}
		refresh := map[string]RefreshInfo{}
		if a.Scheduler != nil {
			refresh = a.Scheduler.Info(t.ID)
		}
		views, err := a.Store.ListViews(t.ID)
		if err != nil {
			return err
		}
		var audience *Audience
		if au := a.Audiences.Get(t.ID); au != nil {
			d := a.Audiences.Describe(*au)
			audience = &d
		}
		return WriteJSON(w, 200, map[string]any{"table": t, "columns": columns, "rows": rows, "runs": runs, "refresh": refresh, "views": views, "audience": audience})
	})

	// Provider credits the table's columns have spent: totals per column and provider, and the
	// last runs (?limit=, default 50, at most store.ColumnRunsKept).
	api("GET /tables/{id}/credits", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		limit := 50
		if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 {
			limit = min(n, store.ColumnRunsKept)
		}
		columns, err := a.Store.CreditTotals(t.ID)
		if err != nil {
			return err
		}
		all, _ := a.Store.ListColumns(t.ID)
		for _, c := range all {
			if c.Config.Budget != nil {
				ct, ok := columns[c.ID]
				if !ok {
					ct.ByProvider = map[string]float64{}
				}
				ct.Budget = c.Config.Budget
				columns[c.ID] = ct
			}
		}
		runs, err := a.Store.ListColumnRuns(t.ID, limit)
		if err != nil {
			return err
		}
		total, by := 0.0, map[string]float64{}
		for _, c := range columns {
			total += c.Credits
			for p, n := range c.ByProvider {
				by[p] += n
			}
		}
		return WriteJSON(w, 200, map[string]any{"total": total, "byProvider": by, "columns": columns, "runs": runs})
	})

	api("PATCH /tables/{id}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		name, _ := body["name"].(string)
		if name = strings.TrimSpace(name); name == "" {
			return httpErr(400, "name is empty")
		} else if core.NameTooLong(name) {
			return httpErr(400, "%s", core.ErrNameTooLong)
		}
		if err := a.Store.RenameTable(t.ID, name); err != nil {
			return err
		}
		a.reload(t.ID, "table renamed")
		t.Name = name
		return WriteJSON(w, 200, t)
	})

	api("DELETE /tables/{id}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		users, err := lookupUsers(a.Store, t.ID, "")
		if err != nil {
			return err
		}
		if len(users) > 0 {
			var parts []string
			for _, n := range slices.Sorted(maps.Keys(users)) {
				parts = append(parts, fmt.Sprintf("%s looks up rows in this table (%s)", n, strings.Join(users[n], ", ")))
			}
			return httpErr(409, "%s: change or delete those columns first", strings.Join(parts, "; "))
		}
		var wasAudience bool
		if aud := a.ops.Audiences; aud != nil {
			names, err := aud.Dependents(t.ID)
			if err != nil {
				return err
			}
			if len(names) > 0 {
				verb := "takes its"
				if len(names) > 1 {
					verb = "take their"
				}
				return httpErr(409, "%s %s rows from this table: edit or stop that audience first", strings.Join(names, ", "), verb)
			}
			wasAudience = aud.Get(t.ID) != nil
		}
		columns, _ := a.Store.ListColumns(t.ID)
		for _, c := range columns {
			a.Runner.Stop(c.ID)
		}
		if err := a.Store.DeleteTable(t.ID); err != nil {
			return err
		}
		if wasAudience {
			a.ops.Audiences.Sync() // stop following its sources
		}
		return noContent(w)
	})

	api("GET /tables/{id}/export.csv", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		columns, _ := a.Store.ListColumns(t.ID)
		rows, _ := a.Store.ListRows(t.ID)
		out := make([][]*string, 0, len(rows)+1)
		head := make([]*string, len(columns))
		for i := range columns {
			head[i] = &columns[i].Name
		}
		out = append(out, head)
		for _, row := range rows {
			line := make([]*string, len(columns))
			for i, c := range columns {
				v := ""
				if cell, ok := row.Cells[c.ID]; ok && cell.Value != nil {
					v = *cell.Value
				}
				line[i] = &v
			}
			out = append(out, line)
		}
		file := []rune(fileUnsafe.ReplaceAllString(t.Name, "_"))
		if len(file) > 80 {
			file = file[:80]
		}
		if len(file) == 0 {
			file = []rune("table")
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+string(file)+`.csv"`)
		w.WriteHeader(200)
		_, err = io.WriteString(w, core.ToCSV(out))
		return err
	})

	api("GET /tables/{id}/events", a.events)

	// ------------------------------------------------------------ rows

	api("POST /tables/{id}/rows", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		n := 1
		if c, ok := body["count"].(float64); ok {
			n = int(math.Max(1, math.Min(1000, math.Floor(c))))
		}
		// Keys may be column ids or names (any case), so scripts and webhooks can post readable JSON.
		columns, _ := a.Store.ListColumns(t.ID)
		byKey := map[string]core.Column{}
		for _, c := range columns {
			byKey[strings.ToLower(c.Name)] = c
		}
		for _, c := range columns {
			byKey[c.ID] = c
		}
		cells := map[string]core.Cell{}
		values, _ := body["values"].(map[string]any)
		for key, raw := range values {
			col, ok := byKey[key]
			if !ok {
				col, ok = byKey[strings.ToLower(key)]
			}
			if !ok {
				return httpErr(400, "unknown column: %s", key)
			}
			if col.Config.Type == "formula" {
				return httpErr(400, "%s is a formula and is computed", col.Name)
			}
			if v := jsValueString(raw); strings.TrimSpace(v) != "" {
				cells[col.ID] = core.Text(v)
			}
		}
		list := make([]map[string]core.Cell, n)
		for i := range list {
			list[i] = map[string]core.Cell{}
			for k, v := range cells {
				list[i][k] = v
			}
		}
		rows, err := a.Store.AddRows(t.ID, list)
		if err != nil {
			return err
		}
		ids := make([]string, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		a.Runner.RecomputeFormulas(t.ID, ids)
		a.Runner.AutoRun(t.ID, ids, nil, 0)
		a.reload(t.ID, "rows added")
		out := make([]*core.Row, len(ids))
		for i, id := range ids {
			out[i], _ = a.Store.GetRow(id)
		}
		return WriteJSON(w, 201, out)
	})

	api("DELETE /tables/{id}/rows", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		list, _ := body["ids"].([]any)
		if len(list) == 0 {
			return httpErr(400, "ids is required")
		}
		ids := make([]string, 0, len(list))
		for _, v := range list {
			if s, ok := v.(string); ok {
				ids = append(ids, s)
			}
		}
		if err := a.Store.DeleteRows(t.ID, ids); err != nil {
			return err
		}
		a.reload(t.ID, "rows deleted")
		return noContent(w)
	})

	api("GET /tables/{id}/rows/{rowId}/history", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		row, err := a.Store.GetRow(r.PathValue("rowId"))
		if err != nil {
			return err
		}
		if row == nil || row.TableID != t.ID {
			return httpErr(404, "row not found")
		}
		col, err := a.column(t.ID, r.URL.Query().Get("column"))
		if err != nil {
			return err
		}
		runs, err := a.Store.ListCellRuns(row.ID, col.ID)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]any{"runs": runs})
	})

	api("PATCH /tables/{id}/rows/{rowId}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		var value *string
		if v, ok := body["value"]; ok && v != nil {
			s, isStr := v.(string)
			if !isStr {
				return httpErr(400, "value must be text or null")
			}
			value = &s
		}
		columnID, _ := body["columnId"].(string)
		row, err := a.ops.SetCellValue(t.ID, r.PathValue("rowId"), columnID, value, "manual")
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, row)
	})

	// ------------------------------------------------------------ columns

	api("POST /tables/{id}/columns", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		if a.looksUpHidden(r, body["config"]) {
			return errPickLookup
		}
		name, _ := body["name"].(string)
		col, err := a.ops.CreateColumn(t.ID, name, body["config"])
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, col)
	})

	api("PATCH /tables/{id}/columns/{colId}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		col, err := a.column(t.ID, r.PathValue("colId"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		all, _ := a.Store.ListColumns(t.ID)
		var others []core.Column
		for _, x := range all {
			if x.ID != col.ID {
				others = append(others, x)
			}
		}
		name, err := optString(body, "name")
		if err != nil {
			return err
		}
		if name != nil {
			trimmed := strings.TrimSpace(*name)
			if trimmed == "" {
				return httpErr(400, "name is empty")
			} else if core.NameTooLong(trimmed) {
				return httpErr(400, "%s", core.ErrNameTooLong)
			}
			for _, x := range others {
				if strings.EqualFold(x.Name, trimmed) {
					return httpErr(409, "a column with that name already exists")
				}
			}
			name = &trimmed
		}
		var cfg *core.ColumnConfig
		if raw, ok := body["config"]; ok {
			if a.looksUpHidden(r, raw) {
				return errPickLookup
			}
			c, err := ValidateColumnConfig(raw, others, col.ID)
			if err != nil {
				return httpErr(400, "%s", err.Error())
			}
			if err := checkLookup(a.Store, t.ID, c); err != nil {
				return httpErr(400, "%s", err.Error())
			}
			cfg = &c
		}
		if err := a.Store.UpdateColumn(col.ID, name, cfg); err != nil {
			return err
		}
		// A schedule turned on or changed counts from now, so it doesn't fire straight away.
		if cfg != nil && cfg.Refresh != "" && cfg.Refresh != col.Config.Refresh && a.Scheduler != nil {
			a.Scheduler.Reset(col.ID)
		}
		a.reload(t.ID, "column changed")
		if (cfg != nil && cfg.Type == "formula") || name != nil {
			a.Runner.RecomputeFormulas(t.ID, nil)
		}
		updated, err := a.Store.GetColumn(col.ID)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, updated)
	})

	// Find people and companies: search a provider into a new table.
	api("POST /tables/find", a.findProspects)
	api("GET /find/providers", a.findProviders)

	// Google Sheets: import a tab as a table, write a table into a tab.
	api("POST /tables/import/sheets", a.importSheet)
	api("POST /tables/import/postgres", a.importQuery(a.ops.ImportPostgres))
	api("POST /tables/import/bigquery", a.importQuery(a.ops.ImportBigQuery))
	api("POST /tables/import/snowflake", a.importQuery(a.ops.ImportSnowflake))
	api("POST /tables/import/databricks", a.importQuery(a.ops.ImportDatabricks))
	api("POST /agent", a.serveAgent)
	a.mountAgentTasks(api)
	a.refreshRoutes(api)
	api("GET /tables/{id}/sheets", a.sheetsInfo)
	api("POST /tables/{id}/sheets/export", a.exportSheet)

	// The AI formula helper: a formula described in words, written by Claude and checked.
	api("POST /tables/{id}/formula/suggest", a.suggestFormula)

	// Duplicates: preview them by some columns, and merge them.
	api("POST /tables/{id}/duplicates", a.listDuplicates)
	api("POST /tables/{id}/duplicates/merge", a.mergeDuplicates)

	// Export to Postgres: where it would go, and the export itself.
	api("GET /tables/{id}/export/postgres", a.pgExportInfo)
	api("POST /tables/{id}/export/postgres", a.pgExport)
	api("GET /tables/{id}/export/bigquery", a.bqExportInfo)
	api("POST /tables/{id}/export/bigquery", a.bqExport)
	api("GET /tables/{id}/export/fivetran", a.fivetranInfo)
	api("POST /tables/{id}/export/fivetran", a.fivetranExport)
	api("GET /tables/{id}/export/snowflake", a.sfExportInfo)
	api("POST /tables/{id}/export/snowflake", a.sfExport)
	api("GET /tables/{id}/export/databricks", a.dbxExportInfo)
	api("POST /tables/{id}/export/databricks", a.dbxExport)

	// Saved views: named search, filter, sort and hidden-column sets, shared by link.
	api("GET /tables/{id}/views", a.listViews)
	api("POST /tables/{id}/views", a.createView)
	api("PATCH /tables/{id}/views/{viewId}", a.updateView)
	api("DELETE /tables/{id}/views/{viewId}", a.deleteView)

	// An AI column's prompt versions, newest first, with how many cells each one filled.
	api("GET /tables/{id}/columns/{colId}/prompts", a.promptVersions)
	// Bring a prompt version back: it becomes the newest version; the column's other settings stay.
	api("POST /tables/{id}/columns/{colId}/prompts/{version}/restore", a.restorePrompt)

	api("DELETE /tables/{id}/columns/{colId}", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		col, err := a.column(t.ID, r.PathValue("colId"))
		if err != nil {
			return err
		}
		all, _ := a.Store.ListColumns(t.ID)
		var users []string
		for _, x := range all {
			cfg, _ := json.Marshal(x.Config)
			if x.ID != col.ID && strings.Contains(string(cfg), `"`+col.ID+`"`) {
				users = append(users, x.Name)
			}
		}
		elsewhere, err := lookupUsers(a.Store, t.ID, col.ID)
		if err != nil {
			return err
		}
		users = append(users, describeUsers(elsewhere)...)
		if len(users) > 0 {
			return httpErr(409, "used by: %s", strings.Join(users, ", "))
		}
		a.Runner.Stop(col.ID)
		if err := a.Store.DeleteColumn(t.ID, col.ID); err != nil {
			return err
		}
		a.reload(t.ID, "column deleted")
		return noContent(w)
	})

	// Try an HTTP column's request on one row before saving it. Never stores anything.
	api("POST /tables/{id}/http-preview", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		columns, _ := a.Store.ListColumns(t.ID)
		cfg, err := ValidateColumnConfig(body["config"], columns)
		if err != nil {
			return httpErr(400, "%s", err.Error())
		}
		if cfg.Type != "http" {
			return httpErr(400, "not an HTTP request config")
		}
		return WriteJSON(w, 200, a.Runner.PreviewHTTP(r.Context(), t.ID, cfg))
	})

	api("POST /tables/{id}/columns/{colId}/run", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		body, err := ReadJSON(r, true)
		if err != nil {
			return err
		}
		mode := "empty"
		if m, _ := body["mode"].(string); m == "all" || m == "errors" || m == "empty" {
			mode = m
		}
		var rowIDs []string
		if list, ok := body["rowIds"].([]any); ok {
			rowIDs = []string{}
			for _, v := range list {
				if s, ok := v.(string); ok {
					rowIDs = append(rowIDs, s)
				}
			}
		}
		started, err := a.Runner.Start(t.ID, r.PathValue("colId"), RunOptions{Mode: mode, RowIDs: rowIDs})
		if err != nil {
			status := 400
			if errors.Is(err, ErrColumnBusy) || errors.As(err, new(*BudgetError)) {
				status = 409
			} else if strings.Contains(err.Error(), "not found") {
				status = 404
			}
			return httpErr(status, "%s", err.Error())
		}
		return WriteJSON(w, 202, started)
	})

	// A column's run: whether it is running and how far it got, its latest run (with what it spent), and
	// how many of its cells are filled, empty or failed. The CLI polls it to wait for a run.
	api("GET /tables/{id}/columns/{colId}/run", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		col, err := a.column(t.ID, r.PathValue("colId"))
		if err != nil {
			return err
		}
		last, err := a.Store.LastColumnRun(col.ID)
		if err != nil {
			return err
		}
		rows, err := a.Store.ListRows(t.ID)
		if err != nil {
			return err
		}
		s := a.Runner.Status(col.ID)
		out := map[string]any{"column": col.Name, "running": s.Running, "done": s.Done, "total": s.Total, "credits": s.Credits, "last": last}
		for k, v := range cellCounts(col, rows) {
			out[k] = v
		}
		return WriteJSON(w, 200, out)
	})

	api("POST /tables/{id}/columns/{colId}/refresh", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		col, err := a.column(t.ID, r.PathValue("colId"))
		if err != nil {
			return err
		}
		if a.Scheduler == nil {
			return httpErr(400, "scheduled re-runs are off on this server")
		}
		if a.Runner.Status(col.ID).Running {
			return httpErr(409, "this column is already running")
		}
		n, err := a.Scheduler.RunNow(col.ID)
		if err != nil {
			if errors.As(err, new(*BudgetError)) {
				return httpErr(409, "%s", err.Error())
			}
			return httpErr(400, "%s", err.Error())
		}
		return WriteJSON(w, 202, map[string]int{"queued": n})
	})

	api("POST /tables/{id}/columns/{colId}/stop", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := a.table(r.PathValue("id")); err != nil {
			return err
		}
		a.Runner.Stop(r.PathValue("colId"))
		return WriteJSON(w, 200, map[string]bool{"stopped": true})
	})

	api("POST /tables/{id}/run-all", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		go a.Runner.RunAll(t.ID)
		return WriteJSON(w, 202, map[string]bool{"started": true})
	})

	a.crmRoutes(api)
	if a.ops.CrmSync != nil {
		a.crmSyncRoutes(api)
	}
	a.sendRoutes(api)
	a.automationRoutes(api)
	a.savedColumnRoutes(api)
	a.audienceRoutes(api)
	a.proposalRoutes(api)
	a.userRoutes(mux, api)
	a.scimRoutes(mux)
	a.auditRoutes(api)
	a.backupRoutes(api)
	a.sharingRoutes(api)
	// Outreach's redirect back after sign-in: no API token (see outreachCallback).
	mux.HandleFunc("GET /api/oauth/outreach/callback", a.outreachCallback)
	if !d.DisableMCP {
		// Same token as /api; see mcp.go for the no-token rules.
		mux.Handle("/mcp", MCPHandler(a.ops, d.Settings, d.Token, d.AllowedHosts))
	}
	a.hookRoutes(mux, api)
	if d.Mount != nil {
		d.Mount(mux, api)
	}

	// ------------------------------------------------------------ web app

	index := ""
	if d.WebDir != "" {
		if b, err := os.ReadFile(filepath.Join(d.WebDir, "index.html")); err == nil {
			index = string(b)
		}
	}
	files := http.FileServer(http.Dir(d.WebDir))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") || index == "" {
			_ = WriteJSON(w, 404, map[string]string{"error": "not found"})
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			clean := filepath.Clean(filepath.FromSlash(r.URL.Path))
			if fi, err := os.Stat(filepath.Join(d.WebDir, clean)); err == nil && !fi.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = io.WriteString(w, index)
			return
		}
		_ = WriteJSON(w, 404, map[string]string{"error": "not found"})
	})
	return limitBodies(mux)
}

// limitBodies caps every request body at the size of an import, signed in or not: without it an
// endless body is read into memory whole. Routes with a smaller limit (webhooks) keep theirs.
func limitBodies(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, importMaxBytes)
		}
		next.ServeHTTP(w, r)
	})
}

var fileUnsafe = regexp.MustCompile(`[^\w.-]+`)

// jsValueString is String(v) for a JSON value, as JavaScript writes it.
func jsValueString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case map[string]any:
		return "[object Object]"
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			if e != nil {
				parts[i] = jsValueString(e)
			}
		}
		return strings.Join(parts, ",")
	case float64:
		return core.JSNumber(strconv.FormatFloat(x, 'g', -1, 64))
	}
	return jsString(v)
}

// events streams a table's live events as server-sent events: "ready" first, then batches of
// events, and a "ping" every 20 seconds of quiet.
func (a *app) events(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	flusher, _ := w.(http.Flusher)
	var mu = make(chan struct{}, 1)
	var pending []Event
	wake := make(chan struct{}, 1)
	unsubscribe := a.Bus.Subscribe(t.ID, func(e Event) {
		mu <- struct{}{}
		pending = append(pending, e)
		<-mu
		select {
		case wake <- struct{}{}:
		default:
		}
	})
	defer unsubscribe()
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	w.WriteHeader(200)
	send := func(event, data string) error {
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		return nil
	}
	if err := send("ready", "{}"); err != nil {
		return nil
	}
	ping := time.NewTimer(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return nil
		case <-ping.C:
			if send("ping", "{}") != nil {
				return nil
			}
			ping.Reset(20 * time.Second)
		case <-wake:
			mu <- struct{}{}
			batch := pending
			pending = nil
			<-mu
			if len(batch) == 0 {
				continue
			}
			// Batch everything that piled up into one message.
			b, _ := json.Marshal(batch)
			if send("events", string(b)) != nil {
				return nil
			}
			ping.Reset(20 * time.Second)
		}
	}
}
