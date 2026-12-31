package server

// Audiences: a table whose rows are kept in step with the rows of other tables, each narrowed by
// one of its saved views, merged on a key column (an email, a domain). It refreshes on its own a
// moment after a source changes: matching rows are added or updated, rows that stop matching are
// removed. Columns the audience has that no source has (enrichments, notes) are its own and keep
// their values for rows that stay.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// MaxAudienceSources is how many tables one audience may combine.
const MaxAudienceSources = 10

func audienceKey(tableID string) string { return "audience:" + tableID }

// AudienceSource is one table an audience takes rows from, narrowed by a saved view when ViewID
// is set. The names are filled in when an audience is read.
type AudienceSource struct {
	TableID   string `json:"tableId"`
	ViewID    string `json:"viewId,omitempty"`
	TableName string `json:"tableName,omitempty"`
	ViewName  string `json:"viewName,omitempty"`
}

// Audience is a table's audience settings and what its last refresh did.
type Audience struct {
	// Key names the column rows are matched on, in every source (any case).
	Key         string           `json:"key"`
	Sources     []AudienceSource `json:"sources"`
	RefreshedAt string           `json:"refreshedAt,omitempty"`
	Rows        int              `json:"rows"`
	Added       int              `json:"added"`
	Updated     int              `json:"updated"`
	Removed     int              `json:"removed"`
	// Note says what the last refresh couldn't use (a source table or view since deleted).
	Note string `json:"note,omitempty"`
}

// Audiences keeps every audience in step with its sources.
type Audiences struct {
	Ops *Ops
	// Debounce is how long after a source's last change an audience refreshes (default 500 ms);
	// MaxWait bounds it while changes keep coming (default 5 s).
	Debounce time.Duration
	MaxWait  time.Duration

	mu      sync.Mutex
	unsub   []func()
	pending map[string]*pendingRefresh
	locks   map[string]*sync.Mutex
}

type pendingRefresh struct {
	first time.Time
	timer *time.Timer
}

// Get is a table's audience, or nil when it isn't one.
func (a *Audiences) Get(tableID string) *Audience {
	raw := a.Ops.Store.GetSetting(audienceKey(tableID))
	if raw == "" {
		return nil
	}
	var au Audience
	if json.Unmarshal([]byte(raw), &au) != nil {
		return nil
	}
	return &au
}

func (a *Audiences) save(tableID string, au Audience) error {
	for i := range au.Sources {
		au.Sources[i].TableName, au.Sources[i].ViewName = "", ""
	}
	raw, _ := json.Marshal(au)
	return a.Ops.Store.SetSetting(audienceKey(tableID), string(raw))
}

// Describe is an audience with its sources' table and view names.
func (a *Audiences) Describe(au Audience) Audience {
	out := au
	out.Sources = make([]AudienceSource, len(au.Sources))
	for i, s := range au.Sources {
		if t, _ := a.Ops.Store.GetTable(s.TableID); t != nil {
			s.TableName = t.Name
		}
		if s.ViewID != "" {
			if v, _ := a.Ops.Store.GetView(s.TableID, s.ViewID); v != nil {
				s.ViewName = v.Name
			}
		}
		out.Sources[i] = s
	}
	return out
}

func audienceColumn(columns []core.Column, name string) *core.Column {
	for i := range columns {
		if norm(columns[i].Name) == norm(name) {
			return &columns[i]
		}
	}
	return nil
}

// check validates an audience for the table selfID (named selfName; "" for one not made yet).
func (a *Audiences) check(selfID, selfName string, au Audience) (Audience, error) {
	au.Key = strings.TrimSpace(au.Key)
	if au.Key == "" {
		return au, httpErr(400, "Name the column rows are matched on (an email or a domain, say)")
	}
	if len(au.Sources) == 0 {
		return au, httpErr(400, "Pick at least one source table")
	}
	if len(au.Sources) > MaxAudienceSources {
		return au, httpErr(400, "%d source tables at most", MaxAudienceSources)
	}
	seen := map[string]bool{}
	clean := make([]AudienceSource, 0, len(au.Sources))
	for _, s := range au.Sources {
		if selfID != "" && s.TableID == selfID {
			return au, httpErr(400, "An audience can't be its own source")
		}
		t, err := a.Ops.Store.GetTable(s.TableID)
		if err != nil {
			return au, err
		}
		if t == nil {
			return au, httpErr(400, "There's no table %s", s.TableID)
		}
		if seen[s.TableID+"/"+s.ViewID] {
			return au, httpErr(400, "%s is a source twice", t.Name)
		}
		seen[s.TableID+"/"+s.ViewID] = true
		if s.ViewID != "" {
			v, err := a.Ops.Store.GetView(s.TableID, s.ViewID)
			if err != nil {
				return au, err
			}
			if v == nil {
				return au, httpErr(400, "%s has no saved view %s", t.Name, s.ViewID)
			}
		}
		columns, err := a.Ops.Store.ListColumns(s.TableID)
		if err != nil {
			return au, err
		}
		if audienceColumn(columns, au.Key) == nil {
			return au, httpErr(400, "%s has no column %s to match rows on", t.Name, au.Key)
		}
		// A source that is itself an audience mustn't take its rows from this one, however far back.
		if selfID != "" {
			if via := a.reaches(s.TableID, selfID, map[string]bool{}); via {
				return au, httpErr(400, "%s already takes its rows from %s, so %s can't take rows from it", t.Name, selfName, selfName)
			}
		}
		clean = append(clean, AudienceSource{TableID: s.TableID, ViewID: s.ViewID})
	}
	au.Sources = clean
	return au, nil
}

// reaches is whether the audience from takes rows, directly or through other audiences, from to.
func (a *Audiences) reaches(from, to string, seen map[string]bool) bool {
	if seen[from] {
		return false
	}
	seen[from] = true
	au := a.Get(from)
	if au == nil {
		return false
	}
	for _, s := range au.Sources {
		if s.TableID == to || a.reaches(s.TableID, to, seen) {
			return true
		}
	}
	return false
}

// Dependents names the audiences that take rows straight from tableID, sorted.
func (a *Audiences) Dependents(tableID string) ([]string, error) {
	tables, err := a.Ops.Store.ListTables()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, t := range tables {
		if t.ID == tableID {
			continue
		}
		if au := a.Get(t.ID); au != nil && slices.ContainsFunc(au.Sources, func(s AudienceSource) bool { return s.TableID == tableID }) {
			out = append(out, t.Name)
		}
	}
	slices.Sort(out)
	return out, nil
}

// Create makes a new table that is an audience, and fills it.
func (a *Audiences) Create(name string, au Audience) (core.Table, Audience, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return core.Table{}, au, httpErr(400, "Name the audience")
	}
	au, err := a.check("", name, au)
	if err != nil {
		return core.Table{}, au, err
	}
	t, err := a.Ops.Store.CreateTable(name)
	if err != nil {
		return t, au, err
	}
	if err := a.save(t.ID, au); err != nil {
		return t, au, err
	}
	a.Sync()
	res, err := a.Refresh(t.ID)
	return t, res, err
}

// Set changes a table's audience settings (making it an audience if it wasn't), then refreshes it.
func (a *Audiences) Set(tableID string, au Audience) (Audience, error) {
	t, err := a.Ops.Store.GetTable(tableID)
	if err != nil {
		return au, err
	}
	if t == nil {
		return au, httpErr(404, "not found")
	}
	if au, err = a.check(tableID, t.Name, au); err != nil {
		return au, err
	}
	if old := a.Get(tableID); old != nil {
		old.Key, old.Sources = au.Key, au.Sources
		au = *old
	}
	if err := a.save(tableID, au); err != nil {
		return au, err
	}
	a.Sync()
	return a.Refresh(tableID)
}

// Clear turns an audience back into a plain table: its rows stay, and it no longer follows its
// sources.
func (a *Audiences) Clear(tableID string) error {
	if err := a.Ops.Store.SetSetting(audienceKey(tableID), ""); err != nil {
		return err
	}
	a.mu.Lock()
	if p := a.pending[tableID]; p != nil {
		p.timer.Stop()
		delete(a.pending, tableID)
	}
	a.mu.Unlock()
	a.Sync()
	return nil
}

func (a *Audiences) lock(tableID string) *sync.Mutex {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.locks == nil {
		a.locks = map[string]*sync.Mutex{}
	}
	if a.locks[tableID] == nil {
		a.locks[tableID] = &sync.Mutex{}
	}
	return a.locks[tableID]
}

// merged is one audience row: its key and its values by audience column name.
type merged struct {
	key    string
	values map[string]string
}

// Refresh brings an audience's rows in step with its sources now.
func (a *Audiences) Refresh(tableID string) (Audience, error) {
	l := a.lock(tableID)
	l.Lock()
	defer l.Unlock()
	au := a.Get(tableID)
	if au == nil {
		return Audience{}, httpErr(404, "%s isn't an audience", tableID)
	}
	st := a.Ops.Store

	// The sources' matching rows, merged on the key: the first source to give a value wins.
	var names []string               // audience column names, in the order first seen
	canonical := map[string]string{} // norm(name) -> audience column name
	name := func(n string) string {
		if c, ok := canonical[norm(n)]; ok {
			return c
		}
		canonical[norm(n)] = n
		names = append(names, n)
		return n
	}
	byKey := map[string]*merged{}
	var order []*merged
	var notes []string
	// broken: a source couldn't be read, so a row missing from the merge may only be missing from it.
	broken := false
	now := a.Ops.now()
	for _, s := range au.Sources {
		t, err := st.GetTable(s.TableID)
		if err != nil {
			return *au, err
		}
		if t == nil {
			notes = append(notes, "a source table was deleted")
			broken = true
			continue
		}
		columns, err := st.ListColumns(s.TableID)
		if err != nil {
			return *au, err
		}
		keyCol := audienceColumn(columns, au.Key)
		if keyCol == nil {
			notes = append(notes, fmt.Sprintf("%s has no %s column any more", t.Name, au.Key))
			broken = true
			continue
		}
		var view ViewConfig
		if s.ViewID != "" {
			v, err := st.GetView(s.TableID, s.ViewID)
			if err != nil {
				return *au, err
			}
			if v == nil {
				notes = append(notes, fmt.Sprintf("a saved view of %s was deleted", t.Name))
				broken = true
				continue
			}
			_ = json.Unmarshal(v.View, &view)
		}
		match := MatchView(view, columns, now)
		rows, err := st.ListRows(s.TableID)
		if err != nil {
			return *au, err
		}
		keyName := name(keyCol.Name)
		colNames := make([]string, len(columns))
		for i, c := range columns {
			if c.ID == keyCol.ID {
				colNames[i] = keyName
			} else {
				colNames[i] = name(c.Name)
			}
		}
		for _, r := range rows {
			k := norm(cellText(r.Cells[keyCol.ID]))
			if k == "" || !match(r) {
				continue
			}
			m := byKey[k]
			if m == nil {
				if len(order) >= MaxRows {
					return *au, httpErr(400, "this audience would have more than %d rows: narrow its sources with saved views", MaxRows)
				}
				m = &merged{key: k, values: map[string]string{}}
				byKey[k] = m
				order = append(order, m)
			}
			for i, c := range columns {
				v := cellText(r.Cells[c.ID])
				if c.ID == keyCol.ID {
					v = strings.TrimSpace(v)
				}
				if strings.TrimSpace(v) != "" && m.values[colNames[i]] == "" {
					m.values[colNames[i]] = v
				}
			}
		}
	}
	if len(names) == 0 {
		names = []string{au.Key}
		canonical[norm(au.Key)] = au.Key
	}
	keyName := canonical[norm(au.Key)]

	// The audience as it is: its key column (made if missing) and its rows by key.
	columns, err := st.ListColumns(tableID)
	if err != nil {
		return *au, err
	}
	keyCol := audienceColumn(columns, keyName)
	if keyCol == nil {
		c, err := st.AddColumn(tableID, keyName, core.ColumnConfig{Type: "text"})
		if err != nil {
			return *au, err
		}
		keyCol = &c
		columns = append(columns, c)
	}
	managed := map[string]*core.Column{} // audience column name -> its column, for names a source has
	for _, n := range names {
		if c := audienceColumn(columns, n); c != nil && c.Config.Type != "formula" {
			managed[n] = c
		}
	}
	existing, err := st.ListRows(tableID)
	if err != nil {
		return *au, err
	}
	have := map[string]core.Row{}
	var remove []string
	for _, r := range existing {
		k := norm(cellText(r.Cells[keyCol.ID]))
		if _, dup := have[k]; k == "" || dup || (byKey[k] == nil && !broken) {
			remove = append(remove, r.ID)
			continue
		}
		have[k] = r
	}
	if broken {
		// Nor are values cleared: the source that can't be read may hold them.
		notes = append(notes, "no rows are removed until it's fixed")
	}

	// What changed: new rows, changed values, and values cleared in every source.
	var upserts []core.Fields
	type clear struct{ rowID, colID string }
	var clears []clear
	added, updated := 0, 0
	for _, m := range order {
		r, ok := have[m.key]
		f := core.Fields{Values: map[string]string{}}
		changed := !ok
		for _, n := range names {
			v := m.values[n]
			if n == keyName && ok {
				continue // matched on it already
			}
			if !ok {
				if v != "" {
					f.Set(n, v)
				}
				continue
			}
			c := managed[n]
			old := ""
			if c != nil {
				old = cellText(r.Cells[c.ID])
			}
			switch {
			case v != "" && v != old:
				f.Set(n, v)
				changed = true
			case v == "" && old != "" && c != nil:
				if !broken {
					clears = append(clears, clear{r.ID, c.ID})
				}
				changed = true
			}
		}
		if !ok {
			f.Set(keyName, m.values[keyName])
			added++
		} else if changed {
			updated++
		}
		if len(f.Keys) > 0 {
			if ok {
				f.Set(keyName, cellText(r.Cells[keyCol.ID]))
			}
			upserts = append(upserts, f)
		}
	}
	if len(remove) > 0 {
		if err := st.DeleteRows(tableID, remove); err != nil {
			return *au, err
		}
		a.Ops.Bus.Emit(tableID, Reload("audience refreshed"))
	}
	if len(upserts) > 0 {
		if _, err := a.Ops.UpsertRows(tableID, upserts, UpsertOptions{MatchColumnID: keyCol.ID, AddColumns: true, Reason: "audience refreshed"}); err != nil {
			return *au, err
		}
	}
	for _, c := range clears {
		if _, err := a.Ops.SetCellValue(tableID, c.rowID, c.colID, nil, "audience"); err != nil {
			return *au, err
		}
	}

	au.Rows, au.Added, au.Updated, au.Removed = len(existing)-len(remove)+added, added, updated, len(remove)
	au.RefreshedAt = isoAt(now)
	au.Note = strings.Join(notes, "; ")
	if a.Get(tableID) == nil { // turned back into a plain table meanwhile
		return *au, nil
	}
	if err := a.save(tableID, *au); err != nil {
		return *au, err
	}
	return a.Describe(*au), nil
}

// Sync listens to every audience's sources, so a change to one refreshes the audiences that use
// it. It is called after any audience changes.
func (a *Audiences) Sync() {
	tables, err := a.Ops.Store.ListTables()
	if err != nil {
		log.Printf("audiences: %v", err)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, u := range a.unsub {
		u()
	}
	a.unsub = nil
	for _, t := range tables {
		au := a.Get(t.ID)
		if au == nil {
			continue
		}
		audienceID := t.ID
		for _, s := range au.Sources {
			a.unsub = append(a.unsub, a.Ops.Bus.Subscribe(s.TableID, func(e Event) {
				// Runs in flight change cells many times; only settled values and reshapes count.
				if e.Type == "reload" || (e.Type == "cell" && e.Cell != nil && e.Cell.Status != "queued" && e.Cell.Status != "running") {
					a.schedule(audienceID)
				}
			}))
		}
	}
}

// schedule refreshes an audience Debounce after its sources' last change, or MaxWait after the
// first while changes keep coming.
func (a *Audiences) schedule(tableID string) {
	debounce, maxWait := a.Debounce, a.MaxWait
	if debounce <= 0 {
		debounce = 500 * time.Millisecond
	}
	if maxWait <= 0 {
		maxWait = 5 * time.Second
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pending == nil {
		a.pending = map[string]*pendingRefresh{}
	}
	p := a.pending[tableID]
	if p == nil {
		p = &pendingRefresh{first: time.Now()}
		a.pending[tableID] = p
	} else {
		p.timer.Stop()
	}
	wait := min(debounce, max(0, maxWait-time.Since(p.first)))
	p.timer = time.AfterFunc(wait, func() {
		a.mu.Lock()
		if a.pending[tableID] == p {
			delete(a.pending, tableID)
		}
		a.mu.Unlock()
		if a.Get(tableID) == nil {
			return
		}
		if _, err := a.Refresh(tableID); err != nil {
			log.Printf("audience %s: %v", tableID, err)
		}
	})
}

// audienceRoutes serves the audience API.
func (a *app) audienceRoutes(api func(string, Handler)) {
	read := func(r *http.Request) (Audience, error) {
		body, err := ReadJSON(r, false)
		if err != nil {
			return Audience{}, err
		}
		raw, _ := json.Marshal(body)
		var au Audience
		if err := json.Unmarshal(raw, &au); err != nil {
			return au, httpErr(400, "key must be text and sources a list of {tableId, viewId}")
		}
		return au, nil
	}
	api("POST /audiences", func(w http.ResponseWriter, r *http.Request) error {
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		raw, _ := json.Marshal(body)
		var in struct {
			Name string `json:"name"`
			Audience
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return httpErr(400, "name and key must be text and sources a list of {tableId, viewId}")
		}
		if a.sourcesHidden(r, in.Sources) {
			return httpErr(404, "table not found")
		}
		t, au, err := a.Audiences.Create(in.Name, in.Audience)
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, map[string]any{"id": t.ID, "name": t.Name, "audience": au})
	})
	api("GET /tables/{id}/audience", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		au := a.Audiences.Get(t.ID)
		if au == nil {
			return httpErr(404, "%s isn't an audience", t.Name)
		}
		return WriteJSON(w, 200, a.Audiences.Describe(*au))
	})
	api("PUT /tables/{id}/audience", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		au, err := read(r)
		if err != nil {
			return err
		}
		if a.sourcesHidden(r, au.Sources) {
			return httpErr(404, "table not found")
		}
		res, err := a.Audiences.Set(t.ID, au)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, res)
	})
	api("POST /tables/{id}/audience/refresh", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		res, err := a.Audiences.Refresh(t.ID)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, res)
	})
	api("DELETE /tables/{id}/audience", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		if a.Audiences.Get(t.ID) == nil {
			return httpErr(404, "%s isn't an audience", t.Name)
		}
		if err := a.Audiences.Clear(t.ID); err != nil {
			return err
		}
		return noContent(w)
	})
}

// cellText is a cell's value, or "".
func cellText(c core.Cell) string { return c.Str() }
