package server

// Refresh a warehouse import. A table made from a query remembers the query; refreshing runs it
// again and brings the table up to date, matched on a key column: new keys become rows (so auto-run
// columns enrich them), changed values are updated, and new result columns are added. Rows the query
// no longer returns stay, and a blank never clears a cell. On demand, or hourly, daily or weekly.

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// RefreshTimeout bounds one refresh.
const RefreshTimeout = 5 * time.Minute

// WarehouseRefresh is where a table's rows come from and how it is kept up to date.
type WarehouseRefresh struct {
	Source string `json:"source"` // postgres, bigquery, snowflake or databricks
	Query  string `json:"query"`
	// Key is the column whose values tell rows apart; "" until one is picked.
	Key       string      `json:"key"`
	Every     string      `json:"every"` // "", hourly, daily or weekly
	NextRunAt string      `json:"nextRunAt"`
	Running   bool        `json:"running,omitempty"`
	Last      *RefreshRun `json:"last,omitempty"`
}

// RefreshRun is what one refresh did.
type RefreshRun struct {
	At      string `json:"at"`
	Status  string `json:"status"` // done or failed
	Added   int    `json:"added"`
	Updated int    `json:"updated"`
	// Gone is how many of the table's rows the query no longer returns (they stay).
	Gone    int    `json:"gone"`
	Error   string `json:"error,omitempty"`
	Trigger string `json:"trigger"` // now or schedule
	Summary string `json:"summary"`
}

func refreshKey(tableID string) string { return "wh_refresh:" + tableID }

var warehouseNames = map[string]string{"postgres": "Postgres", "bigquery": "BigQuery", "snowflake": "Snowflake", "databricks": "Databricks"}

// warehouseQuery runs a read-only query in a warehouse, as an import does.
func warehouseQuery(ctx context.Context, settings *Settings, source, sql string) (pgexport.QueryResult, error) {
	switch source {
	case "postgres":
		url := settings.PostgresURL()
		if url == "" {
			return pgexport.QueryResult{}, httpErr(400, "%s", NoPostgresMessage)
		}
		ctx, cancel := context.WithTimeout(ctx, pgexport.QueryTimeout+15*time.Second)
		defer cancel()
		return pgexport.Query(ctx, url, sql, MaxRows)
	case "bigquery":
		c, err := settings.BigQuery()
		if err != nil {
			return pgexport.QueryResult{}, httpErr(400, "%s", err.Error())
		}
		if c == nil {
			return pgexport.QueryResult{}, httpErr(400, "%s", NoGoogleKeyMessage)
		}
		ctx, cancel := context.WithTimeout(ctx, pgexport.QueryTimeout+30*time.Second)
		defer cancel()
		return c.Query(ctx, "", sql, MaxRows)
	case "snowflake":
		c, err := settings.Snowflake()
		if err != nil {
			return pgexport.QueryResult{}, httpErr(400, "%s", err.Error())
		}
		if c == nil {
			return pgexport.QueryResult{}, httpErr(400, "%s", NoSnowflakeMessage)
		}
		ctx, cancel := context.WithTimeout(ctx, pgexport.QueryTimeout+30*time.Second)
		defer cancel()
		return c.Query(ctx, sql, MaxRows)
	case "databricks":
		c, err := settings.Databricks()
		if err != nil {
			return pgexport.QueryResult{}, httpErr(400, "%s", err.Error())
		}
		if c == nil {
			return pgexport.QueryResult{}, httpErr(400, "%s", NoDatabricksMessage)
		}
		ctx, cancel := context.WithTimeout(ctx, pgexport.QueryTimeout+30*time.Second)
		defer cancel()
		return c.Query(ctx, sql, MaxRows)
	}
	return pgexport.QueryResult{}, httpErr(400, "unknown warehouse %q", source)
}

// guessKey is the first column whose values are all there and all different, or "".
func guessKey(names []string, rows [][]string) string {
	for i, n := range names {
		seen := map[string]bool{}
		ok := len(rows) > 0
		for _, r := range rows {
			v := ""
			if i < len(r) {
				v = norm(strings.TrimSpace(r[i]))
			}
			if v == "" || seen[v] {
				ok = false
				break
			}
			seen[v] = true
		}
		if ok {
			return n
		}
	}
	return ""
}

func getRefresh(st *store.Store, tableID string) *WarehouseRefresh {
	raw := st.GetSetting(refreshKey(tableID))
	if raw == "" {
		return nil
	}
	var w WarehouseRefresh
	if json.Unmarshal([]byte(raw), &w) != nil {
		return nil
	}
	return &w
}

func saveRefresh(st *store.Store, tableID string, w WarehouseRefresh) error {
	w.Running = false
	raw, _ := json.Marshal(w)
	return st.SetSetting(refreshKey(tableID), string(raw))
}

// WarehouseRefresher refreshes warehouse imports when asked and when they're due.
type WarehouseRefresher struct {
	Store    *store.Store
	Settings *Settings
	Runner   *Runner
	Bus      *EventBus
	// Now is the clock (tests set it).
	Now func() time.Time
	// Interval is how often to look for due refreshes (default a minute).
	Interval time.Duration

	mu      sync.Mutex
	running map[string]bool
	wg      sync.WaitGroup
	base    context.Context
	cancel  context.CancelFunc
	stop    chan struct{}
	stopped bool
}

func (r *WarehouseRefresher) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func (r *WarehouseRefresher) baseContext() context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.base == nil {
		r.base, r.cancel = context.WithCancel(context.Background())
	}
	return r.base
}

// Get is a table's refresh, or nil when it wasn't imported from a warehouse.
func (r *WarehouseRefresher) Get(tableID string) *WarehouseRefresh {
	w := getRefresh(r.Store, tableID)
	if w != nil {
		r.mu.Lock()
		w.Running = r.running[tableID]
		r.mu.Unlock()
	}
	return w
}

func (r *WarehouseRefresher) next(every string) string {
	if every == "" {
		return ""
	}
	return r.now().Add(time.Duration(core.RefreshMs(every)) * time.Millisecond).Format(time.RFC3339)
}

// Set changes the key column and the schedule; nil leaves one as it is.
func (r *WarehouseRefresher) Set(tableID string, key, every *string) (*WarehouseRefresh, error) {
	w := r.Get(tableID)
	if w == nil {
		return nil, httpErr(404, "This table wasn't imported from a warehouse.")
	}
	if key != nil {
		if strings.TrimSpace(*key) == "" {
			w.Key = ""
		} else {
			cols, err := r.Store.ListColumns(tableID)
			if err != nil {
				return nil, err
			}
			col := columnNamed(cols, []string{*key})
			if col == nil {
				return nil, httpErr(400, "no column named %s in this table", strings.TrimSpace(*key))
			}
			w.Key = col.Name
		}
	}
	if every != nil {
		if *every != "" && core.RefreshMs(*every) == core.RefreshMs("") {
			return nil, httpErr(400, "every is hourly, daily, weekly or empty")
		}
		w.Every, w.NextRunAt = *every, r.next(*every)
	}
	if w.Every != "" && w.Key == "" {
		return nil, httpErr(400, "Pick the column that tells rows apart before setting a schedule.")
	}
	if err := saveRefresh(r.Store, tableID, *w); err != nil {
		return nil, err
	}
	return r.Get(tableID), nil
}

// Tick starts the refreshes that are due and returns their tables.
func (r *WarehouseRefresher) Tick() []string {
	tables, err := r.Store.ListTables()
	if err != nil {
		log.Printf("warehouse refresh: %v", err)
		return nil
	}
	now := r.now()
	var started []string
	for _, t := range tables {
		w := r.Get(t.ID)
		if w == nil || w.Running || w.Every == "" || w.Key == "" {
			continue
		}
		if next, err := time.Parse(time.RFC3339, w.NextRunAt); err == nil && now.Before(next) {
			continue
		}
		if r.start(t.ID, false, "schedule") {
			started = append(started, t.ID)
		}
	}
	return started
}

// RunNow refreshes a table and waits for it.
func (r *WarehouseRefresher) RunNow(tableID string) (*WarehouseRefresh, error) {
	w := r.Get(tableID)
	if w == nil {
		return nil, httpErr(404, "This table wasn't imported from a warehouse.")
	}
	if w.Key == "" {
		return nil, httpErr(400, "Pick the column that tells rows apart (its values are all different), then refresh.")
	}
	if !r.start(tableID, true, "now") {
		return nil, httpErr(409, "A refresh is already running for this table.")
	}
	return r.Get(tableID), nil
}

func (r *WarehouseRefresher) start(tableID string, wait bool, trigger string) bool {
	base := r.baseContext()
	r.mu.Lock()
	if r.running == nil {
		r.running = map[string]bool{}
	}
	if r.running[tableID] || r.stopped {
		r.mu.Unlock()
		return false
	}
	r.running[tableID] = true
	r.wg.Add(1)
	r.mu.Unlock()
	run := func() {
		defer r.wg.Done()
		defer func() {
			r.mu.Lock()
			delete(r.running, tableID)
			r.mu.Unlock()
		}()
		r.run(base, tableID, trigger)
	}
	if wait {
		run()
	} else {
		go run()
	}
	return true
}

func (r *WarehouseRefresher) run(base context.Context, tableID, trigger string) {
	w := r.Get(tableID)
	if w == nil {
		return
	}
	ctx, cancel := context.WithTimeout(base, RefreshTimeout)
	defer cancel()
	last := &RefreshRun{At: r.now().Format(time.RFC3339), Status: "done", Trigger: trigger}
	err := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("%v", p)
			}
		}()
		last.Added, last.Updated, last.Gone, err = r.pull(ctx, tableID, *w)
		return err
	}()
	if err != nil {
		last.Status, last.Error = "failed", err.Error()
	}
	last.Summary = refreshSummary(*w, *last)
	// Changed while it ran: keep what the user set, record the run.
	if now := getRefresh(r.Store, tableID); now != nil {
		w = now
	}
	w.Last = last
	w.NextRunAt = r.next(w.Every)
	if err := saveRefresh(r.Store, tableID, *w); err != nil {
		log.Printf("warehouse refresh: %v", err)
	}
}

// pull runs the query and upserts its rows, matched on the key column.
func (r *WarehouseRefresher) pull(ctx context.Context, tableID string, w WarehouseRefresh) (added, updated, gone int, err error) {
	res, err := warehouseQuery(ctx, r.Settings, w.Source, w.Query)
	if err != nil {
		return 0, 0, 0, err
	}
	names := columnNames(res.Columns, res.Rows)
	ki := -1
	for i, n := range names {
		if norm(n) == norm(w.Key) {
			ki = i
		}
	}
	if ki < 0 {
		return 0, 0, 0, fmt.Errorf("the query no longer returns the %s column", w.Key)
	}
	cols, err := r.Store.ListColumns(tableID)
	if err != nil {
		return 0, 0, 0, err
	}
	byName := map[string]*core.Column{}
	for i := range cols {
		byName[norm(cols[i].Name)] = &cols[i]
	}
	keyCol := byName[norm(w.Key)]
	if keyCol == nil {
		return 0, 0, 0, fmt.Errorf("the %s column is gone from the table: refresh matches rows on it", w.Key)
	}
	rows, err := r.Store.ListRows(tableID)
	if err != nil {
		return 0, 0, 0, err
	}
	byKey := map[string]core.Row{}
	for _, row := range rows {
		c := row.Cells[keyCol.ID]
		if k := norm(strings.TrimSpace(c.Str())); k != "" {
			byKey[k] = row
		}
	}
	at := func(row []string, i int) string {
		if i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}
	seen := map[string]bool{}
	var changes []core.Fields
	adding := 0
	for _, row := range res.Rows {
		k := at(row, ki)
		if k == "" || seen[norm(k)] {
			continue
		}
		seen[norm(k)] = true
		cur, known := byKey[norm(k)]
		f := core.Fields{Keys: []string{keyCol.Name}, Values: map[string]string{keyCol.Name: k}}
		changed := false
		for i, n := range names {
			v := at(row, i)
			if i == ki || v == "" {
				continue // a blank never clears a cell
			}
			if col := byName[norm(n)]; known && col != nil {
				c := cur.Cells[col.ID]
				if strings.TrimSpace(c.Str()) == v {
					continue
				}
			}
			f.Keys = append(f.Keys, n)
			f.Values[n] = v
			changed = true
		}
		if !known {
			adding++
			changes = append(changes, f)
		} else if changed {
			changes = append(changes, f)
		}
	}
	for k := range byKey {
		if !seen[k] {
			gone++
		}
	}
	if len(changes) == 0 {
		return 0, 0, gone, nil
	}
	if len(rows)+adding > MaxRows {
		return 0, 0, gone, fmt.Errorf("the table would pass %d rows", MaxRows)
	}
	ops := &Ops{Store: r.Store, Runner: r.Runner, Bus: r.Bus}
	up, err := ops.UpsertRows(tableID, changes, UpsertOptions{MatchColumnID: keyCol.ID, AddColumns: true, Provider: w.Source, Reason: "warehouse refresh"})
	if err != nil {
		return 0, 0, gone, err
	}
	return up.Added, up.Updated, gone, nil
}

func refreshSummary(w WarehouseRefresh, r RefreshRun) string {
	name := warehouseNames[w.Source]
	if r.Status == "failed" {
		return fmt.Sprintf("The refresh from %s failed: %s.", name, strings.TrimSuffix(r.Error, "."))
	}
	rows := func(n int) string {
		if n == 1 {
			return "row"
		}
		return "rows"
	}
	var s string
	switch {
	case r.Added > 0 && r.Updated > 0:
		s = fmt.Sprintf("%d new and %d changed rows from %s.", r.Added, r.Updated, name)
	case r.Added > 0:
		s = fmt.Sprintf("%d new %s from %s.", r.Added, rows(r.Added), name)
	case r.Updated > 0:
		s = fmt.Sprintf("%d changed %s from %s.", r.Updated, rows(r.Updated), name)
	default:
		s = fmt.Sprintf("Nothing new or changed in %s.", name)
	}
	switch {
	case r.Gone == 1:
		s += " 1 row is no longer in the query: it stays in the table."
	case r.Gone > 1:
		s += fmt.Sprintf(" %d rows are no longer in the query: they stay in the table.", r.Gone)
	}
	return s
}

// Start looks for due refreshes every Interval.
func (r *WarehouseRefresher) Start() {
	r.mu.Lock()
	r.stop = make(chan struct{})
	stop := r.stop
	r.mu.Unlock()
	every := r.Interval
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
				r.Tick()
			}
		}
	}()
}

// Wait waits for running refreshes.
func (r *WarehouseRefresher) Wait() { r.wg.Wait() }

// Stop stops looking for due refreshes, ends running ones and waits for them.
func (r *WarehouseRefresher) Stop() {
	r.baseContext()
	r.mu.Lock()
	if !r.stopped {
		r.stopped = true
		if r.stop != nil {
			close(r.stop)
		}
		r.cancel()
	}
	r.mu.Unlock()
	r.wg.Wait()
}

func (a *app) refreshRoutes(api func(string, Handler)) {
	api("GET /tables/{id}/refresh", func(w http.ResponseWriter, r *http.Request) error {
		ref := a.ops.Refresher.Get(r.PathValue("id"))
		if ref == nil {
			return httpErr(404, "This table wasn't imported from a warehouse.")
		}
		return WriteJSON(w, 200, ref)
	})
	api("PUT /tables/{id}/refresh", func(w http.ResponseWriter, r *http.Request) error {
		body, err := ReadJSON(r, false)
		if err != nil {
			return err
		}
		var key, every *string
		if v, ok := body["key"].(string); ok {
			key = &v
		}
		if v, ok := body["every"].(string); ok {
			every = &v
		}
		ref, err := a.ops.Refresher.Set(r.PathValue("id"), key, every)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, ref)
	})
	api("POST /tables/{id}/refresh/run", func(w http.ResponseWriter, r *http.Request) error {
		ref, err := a.ops.Refresher.RunNow(r.PathValue("id"))
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, ref)
	})
}
