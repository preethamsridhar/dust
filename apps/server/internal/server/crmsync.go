package server

// CRM sync keeps a table and a HubSpot, Salesforce, Pipedrive or Attio object in step on a schedule. Pull reads the
// CRM's records into the table (matched by the CRM's record ID column, which an import adds): new
// records become rows, so auto-run columns enrich them, and changed values are updated. Push
// sends the table to the CRM with the mapping saved by the last push, like Push does by hand.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/crm"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// CrmSyncTimeout bounds one sync run.
const CrmSyncTimeout = 15 * time.Minute

// CrmSync is a table's sync settings and its last run.
type CrmSync struct {
	CRM       string `json:"crm"`
	Object    string `json:"object"`
	Every     string `json:"every"`
	Pull      bool   `json:"pull"`
	Push      bool   `json:"push"`
	NextRunAt string `json:"nextRunAt"`
	// Running is set while a run is in progress.
	Running bool        `json:"running,omitempty"`
	Last    *CrmSyncRun `json:"last,omitempty"`
}

// CrmSyncRun is what one run did.
type CrmSyncRun struct {
	At      string `json:"at"`
	Status  string `json:"status"` // done or failed
	Added   int    `json:"added"`
	Updated int    `json:"updated"`
	// PushID is the push this run started (it carries on in the background).
	PushID  string `json:"pushId,omitempty"`
	Pushing int    `json:"pushing,omitempty"`
	Error   string `json:"error,omitempty"`
	// Capped is how many records a pull read when the CRM had more than the table can hold.
	Capped int `json:"capped,omitempty"`
	// Trigger is what started the run: "now" (Sync now) or "schedule".
	Trigger string `json:"trigger"`
	Summary string `json:"summary"`
}

// CrmSyncer runs syncs when they're due.
type CrmSyncer struct {
	Store  *store.Store
	CRM    *CrmPusher
	Runner *Runner
	Bus    *EventBus
	// Now is the clock (tests set it).
	Now func() time.Time
	// Interval is how often to look for due syncs (default a minute).
	Interval time.Duration
	// MaxRecords caps the records a pull reads and the rows it lets a table reach (default MaxRows).
	MaxRecords int

	mu      sync.Mutex
	running map[string]bool
	wg      sync.WaitGroup
	base    context.Context
	cancel  context.CancelFunc
	stop    chan struct{}
	stopped bool
}

func syncKey(tableID string) string { return "crm_sync:" + tableID }

func (s *CrmSyncer) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *CrmSyncer) baseContext() context.Context {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.base == nil {
		s.base, s.cancel = context.WithCancel(context.Background())
	}
	return s.base
}

func (s *CrmSyncer) ops() *Ops { return &Ops{Store: s.Store, Runner: s.Runner, Bus: s.Bus} }

// Get is a table's sync, or nil.
func (s *CrmSyncer) Get(tableID string) *CrmSync {
	raw := s.Store.GetSetting(syncKey(tableID))
	if raw == "" {
		return nil
	}
	var c CrmSync
	if json.Unmarshal([]byte(raw), &c) != nil {
		return nil
	}
	s.mu.Lock()
	c.Running = s.running[tableID]
	s.mu.Unlock()
	return &c
}

func (s *CrmSyncer) save(tableID string, c CrmSync) error {
	c.Running = false
	raw, _ := json.Marshal(c)
	return s.Store.SetSetting(syncKey(tableID), string(raw))
}

// Set turns a table's sync on, or changes it, after checking it can run. The first run is one
// interval from now.
func (s *CrmSyncer) Set(tableID string, c CrmSync) (CrmSync, error) {
	if t, err := s.Store.GetTable(tableID); err != nil || t == nil {
		return CrmSync{}, httpErr(404, "table not found")
	}
	if !slices.Contains(CrmIDs, c.CRM) {
		return CrmSync{}, httpErr(400, "unknown CRM %s (hubspot, salesforce, pipedrive or attio)", c.CRM)
	}
	if err := s.CRM.Resolve(c.CRM, c.Object); err != nil {
		return CrmSync{}, err
	}
	if core.RefreshMs(c.Every) == core.RefreshMs("") {
		return CrmSync{}, httpErr(400, "every must be hourly, daily or weekly")
	}
	if !c.Pull && !c.Push {
		return CrmSync{}, httpErr(400, "Pick pull, push or both.")
	}
	k, err := s.CRM.kind(c.CRM)
	if err != nil {
		return CrmSync{}, err
	}
	if c.Pull {
		cols, err := s.Store.ListColumns(tableID)
		if err != nil {
			return CrmSync{}, err
		}
		if columnNamed(cols, []string{k.idColumn[c.Object]}) == nil {
			return CrmSync{}, httpErr(400, "Pull needs a %s column: import the table from %s, or turn pull off.", k.idColumn[c.Object], k.name)
		}
	}
	if c.Push {
		if m, _ := s.mapping(tableID, c); len(m.Mapping) == 0 {
			return CrmSync{}, httpErr(400, "Push needs a saved column mapping: push to %s %s once first.", k.name, c.Object)
		}
	}
	out := CrmSync{CRM: c.CRM, Object: c.Object, Every: c.Every, Pull: c.Pull, Push: c.Push,
		NextRunAt: s.now().Add(time.Duration(core.RefreshMs(c.Every)) * time.Millisecond).Format(time.RFC3339)}
	if old := s.Get(tableID); old != nil {
		out.Last = old.Last
	}
	return out, s.save(tableID, out)
}

// Clear turns a table's sync off.
func (s *CrmSyncer) Clear(tableID string) error { return s.Store.SetSetting(syncKey(tableID), "") }

func (s *CrmSyncer) mapping(tableID string, c CrmSync) (savedMapping, error) {
	cfg, err := s.CRM.Config(tableID, c.CRM, c.Object)
	if err != nil {
		return savedMapping{}, err
	}
	m, _ := cfg["mapping"].(crm.Props)
	wb, _ := cfg["writeBack"].(bool)
	return savedMapping{Mapping: m, WriteBack: wb}, nil
}

// Tick starts the syncs that are due and returns their tables.
func (s *CrmSyncer) Tick() []string {
	tables, err := s.Store.ListTables()
	if err != nil {
		log.Printf("crm sync: %v", err)
		return nil
	}
	now := s.now()
	var started []string
	for _, t := range tables {
		c := s.Get(t.ID)
		if c == nil || c.Running {
			continue
		}
		next, err := time.Parse(time.RFC3339, c.NextRunAt)
		if err == nil && now.Before(next) {
			continue
		}
		if s.start(t.ID, false, "schedule") {
			started = append(started, t.ID)
		}
	}
	return started
}

// RunNow runs a table's sync and waits for it (a push it starts carries on in the background).
func (s *CrmSyncer) RunNow(tableID string) (*CrmSync, error) { return s.RunFrom(tableID, "now") }

// RunFrom runs a table's sync now, recording what started it ("dialog" for the web app's dialog,
// which shows the result itself; "now" for anything else).
func (s *CrmSyncer) RunFrom(tableID, trigger string) (*CrmSync, error) {
	if s.Get(tableID) == nil {
		return nil, httpErr(404, "This table has no CRM sync.")
	}
	if !s.start(tableID, true, trigger) {
		return nil, httpErr(409, "A sync is already running for this table.")
	}
	return s.Get(tableID), nil
}

// start runs a sync unless one is running for the table; wait runs it before returning.
func (s *CrmSyncer) start(tableID string, wait bool, trigger string) bool {
	base := s.baseContext()
	s.mu.Lock()
	if s.running == nil {
		s.running = map[string]bool{}
	}
	if s.running[tableID] || s.stopped {
		s.mu.Unlock()
		return false
	}
	s.running[tableID] = true
	s.wg.Add(1)
	s.mu.Unlock()
	run := func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			delete(s.running, tableID)
			s.mu.Unlock()
		}()
		s.run(base, tableID, trigger)
	}
	if wait {
		run()
	} else {
		go run()
	}
	return true
}

func (s *CrmSyncer) maxRecords() int {
	if s.MaxRecords > 0 {
		return s.MaxRecords
	}
	return MaxRows
}

func (s *CrmSyncer) run(base context.Context, tableID, trigger string) {
	c := s.Get(tableID)
	if c == nil {
		return
	}
	ctx, cancel := context.WithTimeout(base, CrmSyncTimeout)
	defer cancel()
	last := &CrmSyncRun{At: s.now().Format(time.RFC3339), Status: "done", Trigger: trigger}
	err := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("%v", p)
			}
		}()
		if c.Pull {
			if last.Added, last.Updated, last.Capped, err = s.pull(ctx, tableID, *c); err != nil {
				return err
			}
		}
		if c.Push {
			if last.PushID, last.Pushing, err = s.push(ctx, tableID, *c); err != nil {
				return err
			}
		}
		return nil
	}()
	if err != nil {
		last.Status, last.Error = "failed", err.Error()
	}
	last.Summary = syncSummary(s.CRM, *c, *last)
	// Turned off or changed while running: keep what the user set, record the run.
	if now := s.Get(tableID); now != nil {
		c = now
	} else {
		return
	}
	c.Last = last
	c.NextRunAt = s.now().Add(time.Duration(core.RefreshMs(c.Every)) * time.Millisecond).Format(time.RFC3339)
	if err := s.save(tableID, *c); err != nil {
		log.Printf("crm sync: %v", err)
	}
	if s.Bus != nil {
		snap := *c
		s.Bus.Emit(tableID, Event{Type: "crm_sync", CrmSync: &snap})
	}
}

// pull upserts the CRM's new and changed records into the table, matched by record ID.
// It reads as many records as the table can hold, not the import's first 10,000, so new records
// (which list last) still come in on a large account; capped says when there were more.
func (s *CrmSyncer) pull(ctx context.Context, tableID string, c CrmSync) (added, updated, capped int, err error) {
	k, err := s.CRM.kind(c.CRM)
	if err != nil {
		return 0, 0, 0, err
	}
	cols, err := s.Store.ListColumns(tableID)
	if err != nil {
		return 0, 0, 0, err
	}
	idCol := columnNamed(cols, []string{k.idColumn[c.Object]})
	if idCol == nil {
		return 0, 0, 0, fmt.Errorf("the %s column is gone: pull needs it to match records", k.idColumn[c.Object])
	}
	props, err := s.CRM.fields(ctx, k, c.Object)
	if err != nil {
		return 0, 0, 0, upstreamText(k.name, err)
	}
	var saved map[string]string
	if raw := s.Store.GetSetting(importFieldsKey(tableID)); raw != "" {
		_ = json.Unmarshal([]byte(raw), &saved)
	}
	byField := syncPairsFrom(saved, props, cols, idCol.ID)
	colByID := map[string]*core.Column{}
	for i := range cols {
		colByID[cols[i].ID] = &cols[i]
	}
	type pair struct {
		field string
		col   *core.Column
	}
	var pairs []pair
	var names []string
	for _, p := range props {
		if id, ok := byField[p.Name]; ok {
			pairs = append(pairs, pair{p.Name, colByID[id]})
			names = append(names, p.Name)
		}
	}
	limit := s.maxRecords()
	pulled, err := k.list(ctx, c.Object, names, limit+1)
	if err != nil {
		return 0, 0, 0, upstreamText(k.name, err)
	}
	if len(pulled) > limit {
		pulled, capped = pulled[:limit], limit
	}
	rows, err := s.Store.ListRows(tableID)
	if err != nil {
		return 0, 0, 0, err
	}
	byRemote := map[string]core.Row{}
	for _, r := range rows {
		cell := r.Cells[idCol.ID]
		if id := strings.TrimSpace(cell.Str()); id != "" {
			byRemote[id] = r
		}
	}
	// Records made before the table was imported, that it doesn't have, were left out of the import
	// (it reads 1,000 by default): they aren't new, and adding them would start paid enrichment on
	// the whole CRM. A record whose creation time the CRM doesn't give counts as new.
	var since time.Time
	if t, err := s.Store.GetTable(tableID); err == nil {
		since, _ = time.Parse(time.RFC3339, t.CreatedAt)
	}
	var changes []core.Fields
	adding := 0
	for _, rec := range pulled {
		row, known := byRemote[rec.ID]
		if !known && olderThan(rec.CreatedAt, since) {
			continue
		}
		f := core.Fields{Keys: []string{idCol.ID}, Values: map[string]string{idCol.ID: rec.ID}}
		changed := false
		for _, p := range pairs {
			v := strings.TrimSpace(rec.Values[p.field])
			if v == "" {
				continue // a blank never clears a cell
			}
			cur := row.Cells[p.col.ID]
			if known && strings.TrimSpace(cur.Str()) == v {
				continue
			}
			f.Keys = append(f.Keys, p.col.ID)
			f.Values[p.col.ID] = v
			changed = true
		}
		if !known {
			adding++
		}
		if !known || changed {
			changes = append(changes, f)
		}
	}
	if len(changes) == 0 {
		return 0, 0, capped, nil
	}
	if len(rows)+adding > limit {
		return 0, 0, capped, fmt.Errorf("the table would pass %d rows", limit)
	}
	res, err := s.ops().UpsertRows(tableID, changes, UpsertOptions{MatchColumnID: idCol.ID, Provider: c.CRM, Reason: "crm sync"})
	if err != nil {
		return 0, 0, capped, err
	}
	return res.Added, res.Updated, capped, nil
}

// importMargin is how long before a table was made a record still counts as possibly new: the
// import read its records first (paging can take a while), and the CRM's clock isn't this server's.
const importMargin = 15 * time.Minute

// olderThan says whether a CRM creation time is well before a table was made (t); "" or unreadable
// is not. HubSpot and Pipedrive give RFC 3339; Salesforce "2026-01-01T00:00:00.000+0000".
func olderThan(createdAt string, t time.Time) bool {
	if t.IsZero() {
		return false
	}
	at, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		if at, err = time.Parse("2006-01-02T15:04:05.000-0700", createdAt); err != nil {
			if at, err = time.Parse(time.DateTime, createdAt); err != nil { // Pipedrive's older format, in UTC
				return false
			}
		}
	}
	return at.Before(t.Add(-importMargin))
}

// syncPairsFrom maps the CRM fields a pull fills to their text columns. The import saved which
// field went into which column (saved); other columns (added later, or every column of a table
// without that record) pair by name, as an import names them, leaving out a label two fields
// share: which one the column holds can't be told.
func syncPairsFrom(saved map[string]string, props []crm.Property, cols []core.Column, idColID string) map[string]string {
	text := map[string]bool{}
	for _, c := range cols {
		if c.ID != idColID && c.Config.Type == "text" {
			text[c.ID] = true
		}
	}
	out := map[string]string{}
	claimed := map[string]bool{}
	for _, p := range props {
		if id, ok := saved[p.Name]; ok && text[id] {
			out[p.Name] = id
			claimed[id] = true
		}
	}
	// Columns the import didn't make (or a table without its record): by name.
	labels := map[string]int{}
	for _, p := range props {
		labels[strings.ToLower(strings.TrimSpace(p.Label))]++
	}
	for _, p := range props {
		if _, done := out[p.Name]; done || labels[strings.ToLower(strings.TrimSpace(p.Label))] > 1 {
			continue
		}
		if col := columnNamed(cols, []string{p.Label}); col != nil && text[col.ID] && !claimed[col.ID] {
			out[p.Name] = col.ID
			claimed[col.ID] = true
		}
	}
	return out
}

// importFieldsKey is the setting where an import records which CRM field went into which column.
func importFieldsKey(tableID string) string { return "crm_fields:" + tableID }

// push starts a push of the whole table with the saved mapping.
func (s *CrmSyncer) push(ctx context.Context, tableID string, c CrmSync) (string, int, error) {
	m, err := s.mapping(tableID, c)
	if err != nil {
		return "", 0, err
	}
	if len(m.Mapping) == 0 {
		return "", 0, fmt.Errorf("no saved column mapping: push to the CRM once by hand first")
	}
	p, err := s.CRM.Start(ctx, tableID, c.CRM, c.Object, PushRequest{Mapping: m.Mapping, WriteBack: m.WriteBack})
	if err != nil {
		return "", 0, err
	}
	return p.ID, p.Total, nil
}

func upstreamText(name string, err error) error {
	if strings.HasPrefix(err.Error(), name) {
		return err
	}
	return fmt.Errorf("%s: %w", name, err)
}

// syncSummary says what a run did, in a sentence.
func syncSummary(p *CrmPusher, c CrmSync, r CrmSyncRun) string {
	name := map[string]string{"hubspot": "HubSpot", "salesforce": "Salesforce", "pipedrive": "Pipedrive", "attio": "Attio"}[c.CRM]
	what := name + " " + c.Object
	if r.Status == "failed" {
		return fmt.Sprintf("The sync with %s failed: %s.", what, strings.TrimSuffix(r.Error, "."))
	}
	var parts []string
	if c.Pull {
		one := strings.TrimSuffix(c.Object, "s")
		switch c.Object {
		case "companies":
			one = "company"
		case "people":
			one = "person"
		}
		noun := func(n int) string {
			if n == 1 {
				return one
			}
			return c.Object
		}
		switch {
		case r.Added > 0 && r.Updated > 0:
			parts = append(parts, fmt.Sprintf("Pulled %d new and %d changed %s %s.", r.Added, r.Updated, name, noun(r.Added+r.Updated-1)))
		case r.Added > 0:
			parts = append(parts, fmt.Sprintf("Pulled %d new %s %s.", r.Added, name, noun(r.Added)))
		case r.Updated > 0:
			parts = append(parts, fmt.Sprintf("Pulled %d changed %s %s.", r.Updated, name, noun(r.Updated)))
		default:
			parts = append(parts, what+": nothing new or changed.")
		}
		if r.Capped > 0 {
			parts = append(parts, fmt.Sprintf("Only the first %d %s %s were read: the table can't hold more rows.", r.Capped, name, c.Object))
		}
	}
	if c.Push && r.PushID != "" {
		rows := "rows"
		if r.Pushing == 1 {
			rows = "row"
		}
		parts = append(parts, fmt.Sprintf("Pushing %d %s to %s.", r.Pushing, rows, what))
	}
	return strings.Join(parts, " ")
}

// Start looks for due syncs every Interval.
func (s *CrmSyncer) Start() {
	s.mu.Lock()
	s.stop = make(chan struct{})
	stop := s.stop
	s.mu.Unlock()
	every := s.Interval
	if every == 0 {
		every = time.Minute
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				s.Tick()
			}
		}
	}()
}

// Wait waits for running syncs.
func (s *CrmSyncer) Wait() { s.wg.Wait() }

// Stop stops looking for due syncs, ends running ones and waits for them.
func (s *CrmSyncer) Stop() {
	s.baseContext()
	s.mu.Lock()
	if !s.stopped {
		s.stopped = true
		if s.stop != nil {
			close(s.stop)
		}
		s.cancel()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (a *app) crmSyncRoutes(api func(string, Handler)) {
	api("GET /tables/{id}/crm-sync", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := a.table(r.PathValue("id")); err != nil {
			return err
		}
		return WriteJSON(w, 200, a.ops.CrmSync.Get(r.PathValue("id")))
	})
	api("PUT /tables/{id}/crm-sync", func(w http.ResponseWriter, r *http.Request) error {
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		str := func(k string) string { s, _ := body[k].(string); return strings.TrimSpace(s) }
		c, err := a.ops.CrmSync.Set(r.PathValue("id"), CrmSync{CRM: str("crm"), Object: str("object"), Every: str("every"),
			Pull: body["pull"] == true, Push: body["push"] == true})
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, c)
	})
	api("DELETE /tables/{id}/crm-sync", func(w http.ResponseWriter, r *http.Request) error {
		if _, err := a.table(r.PathValue("id")); err != nil {
			return err
		}
		if err := a.ops.CrmSync.Clear(r.PathValue("id")); err != nil {
			return err
		}
		return noContent(w)
	})
	api("POST /tables/{id}/crm-sync/run", func(w http.ResponseWriter, r *http.Request) error {
		// An optional {"from": "dialog"}; no body (or null) is a run from anywhere else.
		var body struct {
			From string `json:"from"`
		}
		if raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<10)); len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				return httpErr(400, "body must be JSON")
			}
		}
		trigger := "now"
		if body.From == "dialog" {
			trigger = "dialog"
		}
		c, err := a.ops.CrmSync.RunFrom(r.PathValue("id"), trigger)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, c)
	})
}
