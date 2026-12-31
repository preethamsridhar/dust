package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// RunMode picks which cells a run touches: empty ones, all, or the ones that failed.
type RunMode = string

const maxChainDepth = 5

// RunOptions narrows a run.
type RunOptions struct {
	Mode   RunMode
	RowIDs []string // nil means every row
	// Depth is how many auto-run hops led here; stops runaway chains between columns.
	Depth int
	// Refresh is a scheduled re-run: skip the cache, record changes, keep old values on failure.
	Refresh bool
}

// SignalInput is a change from a scheduled re-run that matched the column's signal rule.
type SignalInput struct {
	TableID, ColumnID, RowID, Previous, Value, At string
}

// RunnerOptions wires the runner. Only Store, Settings and Bus are required.
type RunnerOptions struct {
	Store    *store.Store
	Settings *Settings
	Bus      *EventBus
	// MakeResearcher builds the AI client from the Anthropic key ("" when none is set).
	MakeResearcher func(apiKey string) (Researcher, error)
	Fetch          func(req *http.Request) (*http.Response, error)
	ResolveMx      func(ctx context.Context, domain string) ([]core.MX, error)
	ResolveHost    func(ctx context.Context, host string) ([]string, error)
	// CacheTTL is how long a provider answer is reused (default 30 days).
	CacheTTL time.Duration
	// Concurrency is how many rows run at once per column (default 8).
	Concurrency int
	Limiter     core.Limiter
	OnSignal    func(SignalInput)
	// HTTPRetryBase is the first retry wait of HTTP columns (tests make it short).
	HTTPRetryBase *time.Duration
}

type job struct {
	depth   int
	rowIDs  []string
	refresh bool
	cancel  context.CancelFunc
	ctx     context.Context
	total   int
	mu      sync.Mutex
	done    int
	end     chan struct{}
	// run is this run's record: what it has spent so far, per provider.
	run store.ColumnRun
	// budget is the column's credit cap (0: none), and base what it had spent before this run.
	budget, base float64
	// paid lets one paid provider call through at a time when there is a budget; gated is what
	// those calls spent, counted as each one returns.
	paid  chan struct{}
	gated float64
	// overBudget is set once the column reached its budget; the rows left go back untouched.
	overBudget bool
	// promptVersion is the AI column's prompt version this run fills cells with.
	promptVersion int
}

func (j *job) progress() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.done
}

// spent is what the run has spent so far.
func (j *job) spent() (float64, map[string]float64) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.run.Credits, maps.Clone(j.run.ByProvider)
}

// event is a progress event of this run.
func (j *job) event(columnID string, running bool) Event {
	credits, by := j.spent()
	e := Event{Type: "run", ColumnID: columnID, Done: j.progress(), Total: j.total, Running: running, RunID: j.run.ID, Credits: credits, ByProvider: by, Budget: j.budget}
	if !running && j.reachedBudget() {
		e.Stopped = "budget"
	}
	return e
}

// exhausted is true once the column has spent its budget; it marks the run as stopped by it.
func (j *job) exhausted() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.budget > 0 && j.base+max(j.run.Credits, j.gated) >= j.budget {
		j.overBudget = true
	}
	return j.overBudget
}

// gate lets a paid call through only while the budget has room, one call at a time, so a run
// with several rows in flight goes past its budget by one call at most.
func (j *job) gate(ctx context.Context, _ string) (func(float64), bool) {
	select {
	case j.paid <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	if j.exhausted() {
		<-j.paid
		return nil, false
	}
	return func(spent float64) {
		j.mu.Lock()
		j.gated += spent
		j.mu.Unlock()
		<-j.paid
	}, true
}

func (j *job) reachedBudget() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.overBudget
}

// BudgetError is returned when a column has already spent its credit budget.
type BudgetError struct {
	Column string
	Budget float64
}

func (e *BudgetError) Error() string {
	return fmt.Sprintf("%s has used its %s-credit budget. Raise the budget to run it again.", e.Column, strconv.FormatFloat(e.Budget, 'f', -1, 64))
}

// spend records one cell's spend: in memory for live progress, and in the database at once, so a
// crash or a stop never loses credits already spent.
func (r *Runner) spend(j *job, attempts []core.Attempt) {
	by := map[string]float64{}
	for _, a := range attempts {
		if a.Credits != 0 {
			by[a.Provider] += a.Credits
		}
	}
	if len(by) == 0 {
		return
	}
	j.mu.Lock()
	for p, c := range by {
		j.run.ByProvider[p] += c
		j.run.Credits += c
	}
	j.mu.Unlock()
	if err := r.o.Store.AddRunCredits(j.run.ID, j.run.TableID, j.run.ColumnID, by); err != nil {
		log.Printf("recording credits of run %s: %v", j.run.ID, err)
	}
}

// LastRun is the column's last finished run since the server started, or nil.
func (r *Runner) LastRun(columnID string) *store.ColumnRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run, ok := r.last[columnID]; ok {
		c := run
		c.ByProvider = maps.Clone(run.ByProvider)
		return &c
	}
	return nil
}

type pendingRun struct {
	tableID string
	rowIDs  []string
	seen    map[string]bool
	depth   int
}

// Runner runs enrichment, AI and HTTP columns over rows in the background and streams every cell
// change to connected browsers through the event bus.
type Runner struct {
	o       RunnerOptions
	limiter core.Limiter
	mu      sync.Mutex
	jobs    map[string]*job
	// pending are rows waiting for a column that was busy when they asked to run.
	pending map[string]*pendingRun
	// last is each column's last finished run.
	last map[string]store.ColumnRun
}

// NewRunner makes a runner.
func NewRunner(o RunnerOptions) *Runner {
	l := o.Limiter
	if l == nil {
		// Paid APIs rate-limit per key; keep a few calls in flight per provider. Dropcontact holds a
		// slot while it polls, and allows 60 requests a second; Lusha plans allow ~40 a minute.
		l = core.NewLimiter(map[string]int{"hunter": 3, "apollo": 3, "pdl": 5, "website": 8, "ai": 4, "http": 4, "dropcontact": 10, "lusha": 2, "builtwith": 4, "companieshouse": 2}, 4)
	}
	if o.ResolveHost == nil {
		o.ResolveHost = core.DNSResolveHost
	}
	if o.ResolveMx == nil {
		o.ResolveMx = core.DNSResolveMx
	}
	return &Runner{o: o, limiter: l, jobs: map[string]*job{}, pending: map[string]*pendingRun{}, last: map[string]store.ColumnRun{}}
}

// RunStatus is a column's run progress.
type RunStatus struct {
	Running bool `json:"running"`
	Done    int  `json:"done"`
	Total   int  `json:"total"`
	// Credits is what the current run has spent so far.
	Credits    float64            `json:"credits,omitempty"`
	ByProvider map[string]float64 `json:"byProvider,omitempty"`
}

// Status is a column's run progress.
func (r *Runner) Status(columnID string) RunStatus {
	r.mu.Lock()
	j := r.jobs[columnID]
	r.mu.Unlock()
	if j == nil {
		return RunStatus{}
	}
	credits, by := j.spent()
	return RunStatus{Running: true, Done: j.progress(), Total: j.total, Credits: credits, ByProvider: by}
}

// Wait waits for a column's current run, and the follow-up run of rows queued meanwhile.
func (r *Runner) Wait(columnID string) {
	for {
		r.mu.Lock()
		j := r.jobs[columnID]
		r.mu.Unlock()
		if j == nil {
			return
		}
		<-j.end
	}
}

// Dependencies are the column ids an enrichment, AI or HTTP column reads from.
func Dependencies(column core.Column, columns []core.Column) []string {
	cfg := column.Config
	switch cfg.Type {
	case "lookup":
		return []string{cfg.LookupKey}
	case "enrich":
		out := []string{}
		for _, id := range cfg.Inputs {
			out = append(out, id)
		}
		return out
	case "ai", "http":
		byName := map[string]string{}
		for _, c := range columns {
			if _, ok := byName[strings.ToLower(c.Name)]; !ok {
				byName[strings.ToLower(c.Name)] = c.ID
			}
		}
		// Later columns with the same name win, as a JavaScript Map built in order does.
		for _, c := range columns {
			byName[strings.ToLower(c.Name)] = c.ID
		}
		var refs []string
		if cfg.Type == "ai" {
			refs = core.TemplateRefs(cfg.Prompt)
		} else {
			refs, _ = core.HTTPRefs(cfg)
		}
		out := []string{}
		for _, n := range refs {
			if id, ok := byName[strings.ToLower(n)]; ok {
				out = append(out, id)
			}
		}
		return out
	}
	return []string{}
}

func hasValue(row core.Row, id string) bool {
	if id == "" {
		return false
	}
	c, ok := row.Cells[id]
	return ok && strings.TrimSpace(c.Str()) != ""
}

// Ready is true when a row has what the column needs, so running it won't just say "missing input".
func Ready(column core.Column, columns []core.Column, row core.Row) bool {
	cfg := column.Config
	switch cfg.Type {
	case "lookup":
		return hasValue(row, cfg.LookupKey)
	case "enrich":
		recipe, ok := core.Recipes[cfg.Recipe]
		if !ok {
			return false
		}
		for _, in := range recipe.Inputs {
			if in.Required && !hasValue(row, cfg.Inputs[in.Name]) {
				return false
			}
		}
		return true
	case "http":
		for _, d := range Dependencies(column, columns) {
			if !hasValue(row, d) {
				return false
			}
		}
		return true
	case "ai":
		deps := Dependencies(column, columns)
		if len(deps) == 0 {
			for id := range row.Cells {
				if hasValue(row, id) {
					return true
				}
			}
			return false
		}
		for _, d := range deps {
			if !hasValue(row, d) {
				return false
			}
		}
		return true
	}
	return false
}

func (r *Runner) emit(tableID string, e Event) { r.o.Bus.Emit(tableID, e) }

func (r *Runner) setCell(tableID, rowID, columnID string, cell core.Cell) {
	if err := r.o.Store.SetCell(rowID, columnID, cell); err != nil {
		log.Printf("saving cell %s/%s: %v", rowID, columnID, err)
	}
	c := cell
	r.emit(tableID, Event{Type: "cell", RowID: rowID, ColumnID: columnID, Cell: &c})
}

func (r *Runner) rows(tableID string, ids []string) []core.Row {
	if ids == nil {
		rows, _ := r.o.Store.ListRows(tableID)
		return rows
	}
	// Many rows: one read of the table beats a query per row.
	if len(ids) > 32 {
		all, _ := r.o.Store.ListRows(tableID)
		byID := make(map[string]core.Row, len(all))
		for _, row := range all {
			byID[row.ID] = row
		}
		out := make([]core.Row, 0, len(ids))
		for _, id := range ids {
			if row, ok := byID[id]; ok {
				out = append(out, row)
			}
		}
		return out
	}
	out := []core.Row{}
	for _, id := range ids {
		if row, _ := r.o.Store.GetRow(id); row != nil {
			out = append(out, *row)
		}
	}
	return out
}

// AutoRun starts auto-run columns for rows that were just added (changed nil) or whose cells in
// the changed columns just changed. Only columns with autoRun on, only rows that have the inputs,
// and never over a value typed in by hand.
func (r *Runner) AutoRun(tableID string, rowIDs []string, changed map[string]bool, depth int) {
	if len(rowIDs) == 0 || depth > maxChainDepth {
		return
	}
	columns, _ := r.o.Store.ListColumns(tableID)
	var auto []core.Column
	for _, c := range columns {
		if core.IsRunnable(c.Config.Type) && c.Config.AutoRun {
			auto = append(auto, c)
		}
	}
	if len(auto) == 0 {
		return
	}
	rows := r.rows(tableID, rowIDs)
	for _, col := range auto {
		// condOnly: only a column the run condition reads changed, not an input. The column's
		// answers aren't stale then; it only fills rows that have never run and now match.
		condOnly := false
		if changed != nil {
			hit := false
			for _, d := range Dependencies(col, columns) {
				hit = hit || changed[d]
			}
			if !hit {
				for _, d := range col.Config.When.Columns() {
					condOnly = condOnly || changed[d]
				}
				if !condOnly {
					continue
				}
			}
		}
		var ids []string
		for _, row := range rows {
			cell, has := row.Cells[col.ID]
			if has && cell.Meta != nil && cell.Meta.Provider == "manual" && cell.Str() != "" {
				continue
			}
			if !Ready(col, columns, row) {
				continue
			}
			if !col.Config.When.Matches(row) {
				continue
			}
			if condOnly && has && cell.Status != "" && cell.Status != "idle" {
				continue
			}
			// New rows: only fill what's empty. Changed inputs: the old answer is stale.
			if changed == nil && (cell.Str() != "" || cell.Status == "queued" || cell.Status == "running") {
				continue
			}
			ids = append(ids, row.ID)
		}
		if len(ids) > 0 {
			r.schedule(tableID, col.ID, ids, depth)
		}
	}
}

// schedule runs the rows now, or queues them behind the column's current run. Two goroutines can
// race to start the same column; the loser queues its rows instead of dropping them.
func (r *Runner) schedule(tableID, columnID string, rowIDs []string, depth int) {
	for {
		r.mu.Lock()
		if r.jobs[columnID] != nil {
			// finish() takes the queue under this same lock, so these rows can't be missed.
			p := r.pending[columnID]
			if p == nil {
				p = &pendingRun{tableID: tableID, seen: map[string]bool{}, depth: depth}
				r.pending[columnID] = p
			}
			for _, id := range rowIDs {
				if !p.seen[id] {
					p.seen[id] = true
					p.rowIDs = append(p.rowIDs, id)
				}
			}
			p.depth = max(p.depth, depth)
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		_, err := r.Run(tableID, columnID, RunOptions{Mode: "all", RowIDs: rowIDs, Depth: depth})
		if !errors.Is(err, ErrColumnBusy) {
			if err != nil && !errors.As(err, new(*BudgetError)) {
				log.Printf("auto-run of column %s: %v", columnID, err)
			}
			return
		}
	}
}

// Stop stops a column's run; its cells go back to what they held.
func (r *Runner) Stop(columnID string) {
	r.mu.Lock()
	j := r.jobs[columnID]
	r.mu.Unlock()
	if j != nil {
		j.cancel()
	}
}

// RecomputeFormulas recomputes formula columns for the rows (all rows when nil) and returns the
// formula columns that changed.
func (r *Runner) RecomputeFormulas(tableID string, rowIDs []string) map[string]bool {
	changed := map[string]bool{}
	columns, _ := r.o.Store.ListColumns(tableID)
	var formulas []core.Column
	for _, c := range columns {
		if c.Config.Type == "formula" {
			formulas = append(formulas, c)
		}
	}
	if len(formulas) == 0 {
		return changed
	}
	var writes []formulaWrite
	for _, row := range r.rows(tableID, rowIDs) {
		// A formula can read another formula (a score often does), to its left or right: go over
		// the row again until nothing changes, so the order of the columns doesn't matter. Values
		// that feed each other in a loop stop after one pass per formula.
		final := map[string]core.Cell{}
		for pass := 0; pass <= len(formulas); pass++ {
			moved := false
			for _, col := range formulas {
				if cell, ok := formulaCell(col, columns, row); ok {
					row.Cells[col.ID] = cell // later formulas in this row read it
					final[col.ID] = cell
					moved = true
				}
			}
			if !moved {
				break
			}
		}
		for _, col := range formulas {
			if cell, ok := final[col.ID]; ok {
				writes = append(writes, formulaWrite{row.ID, col.ID, cell})
			}
		}
	}
	for _, w := range r.saveFormulas(tableID, writes) {
		changed[w.columnID] = true
	}
	return changed
}

// formulaCell is a formula column's new cell in the row, and false when it hasn't changed.
func formulaCell(col core.Column, columns []core.Column, row core.Row) (core.Cell, bool) {
	prev, had := row.Cells[col.ID]
	if col.Config.Op == "score" {
		// A score always has a value, and its cell says which rules counted.
		total, parts := core.Score(col.Config.ScoreRules, columns, row)
		value := core.FormatPoints(total)
		if had && prev.Str() == value && prev.Meta != nil && slices.Equal(prev.Meta.Score, parts) {
			return core.Cell{}, false
		}
		return core.Cell{Value: &value, Status: "done", Meta: &core.CellMeta{Provider: "score", Score: parts}}, true
	}
	value := core.EvaluateFormula(col.Config, columns, row)
	// Unchanged: skip. A missing cell is always written, as the TypeScript server did.
	if had && (value == "" && prev.Value == nil || value != "" && prev.Str() == value) {
		return core.Cell{}, false
	}
	if value == "" {
		return core.Cell{Status: "empty"}, true
	}
	return core.Cell{Value: &value, Status: "done"}, true
}

// ErrColumnBusy is returned when a column is already running.
var ErrColumnBusy = errors.New("this column is already running")

// Run starts a run in the background and returns how many rows were queued.
// RunStart is what starting a run did: the rows queued, and those its run condition left out.
type RunStart struct {
	Queued  int `json:"queued"`
	Skipped int `json:"skipped"`
}

func (r *Runner) Run(tableID, columnID string, o RunOptions) (int, error) {
	s, err := r.Start(tableID, columnID, o)
	return s.Queued, err
}

// Start runs a column on the rows the options pick that match its run condition.
func (r *Runner) Start(tableID, columnID string, o RunOptions) (RunStart, error) {
	column, _ := r.o.Store.GetColumn(columnID)
	if column == nil || column.TableID != tableID {
		return RunStart{}, errors.New("column not found")
	}
	switch column.Config.Type {
	case "text":
		return RunStart{}, errors.New("text columns have nothing to run")
	case "formula":
		r.RecomputeFormulas(tableID, o.RowIDs)
		return RunStart{}, nil
	}
	promptVersion, err := r.o.Store.RecordPrompt(column.ID, column.Config, 0)
	if err != nil {
		return RunStart{}, err
	}
	var budget, base float64
	if b := column.Config.Budget; b != nil {
		budget = *b
		if base, err = r.o.Store.ColumnSpent(columnID); err != nil {
			return RunStart{}, fmt.Errorf("reading what %s has spent: %w", column.Name, err)
		}
		if base >= budget {
			return RunStart{}, &BudgetError{Column: column.Name, Budget: budget}
		}
	}
	r.mu.Lock()
	if r.jobs[columnID] != nil {
		r.mu.Unlock()
		return RunStart{}, ErrColumnBusy
	}
	// Hold the slot while choosing rows, so two callers can't both start this column.
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{depth: o.Depth, refresh: o.Refresh, cancel: cancel, ctx: ctx, end: make(chan struct{}), budget: budget, base: base, promptVersion: promptVersion, paid: make(chan struct{}, 1)}
	r.jobs[columnID] = j
	r.mu.Unlock()

	mode := o.Mode
	if mode == "" {
		mode = "empty"
	}
	var wanted map[string]bool
	if o.RowIDs != nil {
		wanted = map[string]bool{}
		for _, id := range o.RowIDs {
			wanted[id] = true
		}
	}
	all, _ := r.o.Store.ListRows(tableID)
	var rows []core.Row
	skipped := 0
	for _, row := range all {
		if wanted != nil && !wanted[row.ID] {
			continue
		}
		cell, has := row.Cells[columnID]
		switch mode {
		case "all":
		case "errors":
			if cell.Status != "error" {
				continue
			}
		default:
			if has && cell.Status != "idle" && cell.Status != "error" && cell.Status != "queued" {
				continue
			}
		}
		if !column.Config.When.Matches(row) {
			skipped++
			continue
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		r.mu.Lock()
		delete(r.jobs, columnID)
		r.mu.Unlock()
		cancel()
		close(j.end)
		return RunStart{Skipped: skipped}, nil
	}

	before := map[string]*string{}
	queued := make([]core.Cell, len(rows))
	for i, row := range rows {
		old := row.Cells[columnID]
		before[row.ID] = old.Value
		old.Status = "queued"
		queued[i] = old
		j.rowIDs = append(j.rowIDs, row.ID)
	}
	// One transaction for every queued cell: a write each would cost a commit each.
	err = r.o.Store.Tx(func(tx *store.Store) error {
		for i, row := range rows {
			if err := tx.SetCell(row.ID, columnID, queued[i]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		log.Printf("queueing cells of column %s: %v", columnID, err)
	}
	for i, row := range rows {
		c := queued[i]
		r.emit(tableID, Event{Type: "cell", RowID: row.ID, ColumnID: columnID, Cell: &c})
	}
	j.total = len(rows)
	kind := "run"
	if o.Refresh {
		kind = "refresh"
	}
	j.run = store.ColumnRun{ID: store.NewID("run"), TableID: tableID, ColumnID: columnID, Kind: kind, Status: "running", Rows: j.total, ByProvider: map[string]float64{}, StartedAt: store.NowISO()}
	if err := r.o.Store.StartColumnRun(j.run); err != nil {
		log.Printf("recording run of column %s: %v", columnID, err)
	}
	r.emit(tableID, j.event(columnID, true))

	go r.finish(tableID, *column, j, before)
	return RunStart{Queued: len(rows), Skipped: skipped}, nil
}

func (r *Runner) finish(tableID string, column core.Column, j *job, before map[string]*string) {
	columnID := column.ID
	func() {
		defer func() {
			// Never let a run take the server down; put any cell left mid-flight back to idle.
			if p := recover(); p != nil {
				log.Printf("run of column %s failed: %v", columnID, p)
				rows, _ := r.o.Store.ListRows(tableID)
				for _, row := range rows {
					if c, ok := row.Cells[columnID]; ok && (c.Status == "queued" || c.Status == "running") {
						c.Status = "idle"
						r.setCell(tableID, row.ID, columnID, c)
					}
				}
			}
		}()
		r.process(tableID, column, j)
	}()

	status := "done"
	if j.ctx.Err() != nil {
		status = "stopped"
	} else if j.reachedBudget() {
		status = "budget"
	}
	finished := store.NowISO()
	if err := r.o.Store.FinishColumnRun(j.run.ID, status, j.progress(), finished); err != nil {
		log.Printf("recording the end of run %s: %v", j.run.ID, err)
	}
	j.mu.Lock()
	j.run.Status, j.run.Done, j.run.FinishedAt = status, j.done, finished
	last := j.run
	last.ByProvider = maps.Clone(j.run.ByProvider)
	j.mu.Unlock()

	r.mu.Lock()
	delete(r.jobs, columnID)
	aborted := j.ctx.Err() != nil
	waiting := r.pending[columnID]
	delete(r.pending, columnID) // a stop cancels what was waiting too
	r.last[columnID] = last
	r.mu.Unlock()
	j.cancel()
	r.emit(tableID, j.event(columnID, false))
	defer close(j.end)
	if aborted {
		return
	}
	// Rows that asked while this run was busy go next.
	if waiting != nil {
		r.schedule(waiting.tableID, columnID, waiting.rowIDs, waiting.depth)
	}
	// Columns that read this one can now run for the rows whose value changed.
	var changedRows []string
	for _, row := range r.rows(tableID, j.rowIDs) {
		var now *string
		if c, ok := row.Cells[columnID]; ok {
			now = c.Value
		}
		if !sameValue(now, before[row.ID]) {
			changedRows = append(changedRows, row.ID)
		}
	}
	if len(changedRows) > 0 {
		changed := r.RecomputeFormulas(tableID, changedRows)
		changed[columnID] = true
		r.AutoRun(tableID, changedRows, changed, j.depth+1)
	}
}

func sameValue(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// RunAll runs every enrichment, AI and HTTP column left to right, each on its empty cells.
func (r *Runner) RunAll(tableID string) {
	columns, _ := r.o.Store.ListColumns(tableID)
	for _, col := range columns {
		if col.Config.Type == "formula" {
			r.RecomputeFormulas(tableID, nil)
		}
		if !core.IsRunnable(col.Config.Type) {
			continue
		}
		_, _ = r.Run(tableID, col.ID, RunOptions{Mode: "empty"}) // already running: just wait for it
		r.Wait(col.ID)
	}
}

func (r *Runner) process(tableID string, column core.Column, j *job) {
	var researcher Researcher
	if column.Config.Type == "lookup" {
		r.processLookup(tableID, column, j)
		return
	}
	if column.Config.Type == "ai" {
		var err error
		if r.o.MakeResearcher == nil {
			err = errors.New("AI columns are off on this server")
		} else {
			researcher, err = r.o.MakeResearcher(r.o.Settings.AnthropicKey())
		}
		if err != nil {
			// No usable credentials: fail every queued cell with a fix-it message.
			msg := NoKeyMessage + " (" + err.Error() + ")"
			at := store.NowISO()
			for _, id := range j.rowIDs {
				cell := core.Cell{Status: "error", Meta: &core.CellMeta{Error: msg, UpdatedAt: at}}
				r.logRun(id, column.ID, cell, j.refresh, 0)
				if j.refresh {
					row, _ := r.o.Store.GetRow(id)
					var old *core.Cell
					if row != nil {
						if c, ok := row.Cells[column.ID]; ok {
							old = &c
						}
					}
					cell = core.MergeRefresh(old, cell, at)
				}
				r.setCell(tableID, id, column.ID, cell)
				j.mu.Lock()
				j.done++
				j.mu.Unlock()
			}
			return
		}
	}
	queue := make(chan string, len(j.rowIDs))
	for _, id := range j.rowIDs {
		queue <- id
	}
	close(queue)
	n := r.o.Concurrency
	if n <= 0 {
		n = 8
	}
	n = min(n, len(j.rowIDs))
	var wg sync.WaitGroup
	var panicked any
	var pmu sync.Mutex
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				if p := recover(); p != nil {
					pmu.Lock()
					panicked = p
					pmu.Unlock()
				}
			}()
			for id := range queue {
				if j.ctx.Err() != nil || j.exhausted() {
					row, _ := r.o.Store.GetRow(id)
					var old *core.Cell
					if row != nil {
						if c, ok := row.Cells[column.ID]; ok {
							old = &c
						}
					}
					r.restore(tableID, id, column.ID, old)
					continue
				}
				r.processRow(tableID, column, id, j, researcher)
				j.mu.Lock()
				j.done++
				j.mu.Unlock()
				r.emit(tableID, j.event(column.ID, true))
			}
		}()
	}
	wg.Wait()
	if panicked != nil {
		panic(panicked)
	}
}

// logRun keeps a finished run in the cell's history.
func (r *Runner) logRun(rowID, columnID string, cell core.Cell, refresh bool, ms float64) {
	if err := r.o.Store.LogCellRun(rowID, columnID, cellRun(cell, refresh, ms)); err != nil {
		log.Printf("logging run of %s/%s: %v", rowID, columnID, err)
	}
}

// cellRun is the history entry of a finished run of a cell.
func cellRun(cell core.Cell, refresh bool, ms float64) core.CellRun {
	m := core.CellMeta{}
	if cell.Meta != nil {
		m = *cell.Meta
	}
	kind := "run"
	if refresh {
		kind = "refresh"
	}
	at := m.UpdatedAt
	if at == "" {
		at = store.NowISO()
	}
	run := core.CellRun{At: at, Kind: kind, Status: cell.Status, Value: cell.Value, Provider: m.Provider, Error: m.Error, Ms: &ms}
	if m.Credits != 0 {
		c := m.Credits
		run.Credits = &c
	}
	return run
}

// restore puts a stopped cell back to what it held before the run.
func (r *Runner) restore(tableID, rowID, columnID string, cell *core.Cell) {
	if cell != nil && cell.Str() != "" {
		c := *cell
		c.Status = "done"
		r.setCell(tableID, rowID, columnID, c)
		return
	}
	r.setCell(tableID, rowID, columnID, core.Cell{Status: "idle"})
}

var notFound = regexp.MustCompile(`(?i)^not found\.?$`)

func msSince(t time.Time) float64 { return math.Round(float64(time.Since(t).Microseconds()) / 1000) }

type cacheAdapter struct {
	r       *Runner
	refresh bool
}

func (c cacheAdapter) Get(key string) (core.ProviderResult, bool) {
	if c.refresh {
		return core.ProviderResult{}, false
	}
	ttl := c.r.o.CacheTTL
	if ttl == 0 {
		ttl = 30 * 24 * time.Hour
	}
	return c.r.o.Store.GetCached(key, ttl)
}

func (c cacheAdapter) Set(key string, v core.ProviderResult) {
	if err := c.r.o.Store.SetCached(key, v); err != nil {
		log.Printf("caching %s: %v", key, err)
	}
}

func (r *Runner) providerContext() core.ProviderContext {
	return core.ProviderContext{Fetch: r.o.Fetch, Keys: r.o.Settings.ProviderKeys(), ResolveMx: r.o.ResolveMx, ResolveHost: r.o.ResolveHost}
}

func (r *Runner) processRow(tableID string, column core.Column, rowID string, j *job, researcher Researcher) {
	// Re-read the row and columns: earlier columns may have filled inputs meanwhile.
	row, _ := r.o.Store.GetRow(rowID)
	if row == nil {
		return
	}
	ctx := j.ctx
	var old *core.Cell
	if c, ok := row.Cells[column.ID]; ok {
		old = &c
	}
	columns, _ := r.o.Store.ListColumns(tableID)
	running := core.Cell{Status: "running"}
	if old != nil {
		running = *old
		running.Status = "running"
	}
	r.setCell(tableID, rowID, column.ID, running)
	updatedAt := store.NowISO()
	started := time.Now()
	// A scheduled re-run merges with the value already there (see MergeRefresh).
	put := func(cell core.Cell) {
		r.logRun(rowID, column.ID, cell, j.refresh, msSince(started))
		final, sig := settle(tableID, column, rowID, old, cell, j.refresh, updatedAt)
		if column.Config.Approve {
			// Build on the cell as it is now: a change approved during the run stays.
			base := old
			if row, err := r.o.Store.GetRow(rowID); err == nil && row != nil {
				if c, ok := row.Cells[column.ID]; ok {
					base = &c
				}
			}
			final, sig = propose(base, final, updatedAt), nil
		}
		r.setCell(tableID, rowID, column.ID, final)
		if sig != nil && r.o.OnSignal != nil {
			r.o.OnSignal(*sig)
		}
	}
	fail := func(err error) {
		if ctx.Err() != nil {
			r.restore(tableID, rowID, column.ID, old)
			return
		}
		put(core.Cell{Status: "error", Meta: &core.CellMeta{Error: err.Error(), UpdatedAt: updatedAt}})
	}
	str := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}

	cfg := column.Config
	switch cfg.Type {
	case "enrich":
		input := map[string]string{}
		for name, colID := range cfg.Inputs {
			c := row.Cells[colID]
			input[name] = c.Str()
		}
		pc := r.providerContext()
		opts := core.WaterfallOptions{
			Recipe: cfg.Recipe, Output: cfg.Output, Input: input, Providers: cfg.Providers, MinConfidence: cfg.MinConfidence,
			PC: &pc, Cache: cacheAdapter{r, j.refresh}, Limiter: r.limiter,
		}
		if j.budget > 0 {
			opts.Gate = j.gate
		}
		res := core.RunWaterfall(ctx, opts)
		// Credits are spent once a provider answered, even when the run was stopped meanwhile.
		r.spend(j, res.Attempts)
		// A row the budget stopped before it found anything goes back untouched, like the rows after it.
		if ctx.Err() != nil || res.Value == "" && j.reachedBudget() {
			r.restore(tableID, rowID, column.ID, old)
			return
		}
		status := "empty"
		if res.Value != "" {
			status = "done"
		} else if res.Error != "" && !strings.HasPrefix(res.Error, "missing input") {
			status = "error"
		}
		put(core.Cell{Value: str(res.Value), Status: status, Meta: &core.CellMeta{
			Provider: res.Provider, Attempts: res.Attempts, Credits: res.Credits, Confidence: res.Confidence,
			LowConfidence: res.LowConfidence, Error: res.Error, UpdatedAt: updatedAt, Fields: keptFields(cfg, res.Fields),
		}})

	case "ai":
		if researcher == nil {
			return
		}
		values := core.RowValuesByName(columns, *row)
		refs := core.TemplateRefs(cfg.Prompt)
		lower := map[string]string{}
		for k, v := range values {
			lower[strings.ToLower(k)] = v
		}
		if len(refs) > 0 {
			missing := true
			for _, ref := range refs {
				if lower[strings.ToLower(ref)] != "" {
					missing = false
				}
			}
			if missing {
				put(core.Cell{Status: "empty", Meta: &core.CellMeta{Error: "missing input", UpdatedAt: updatedAt}})
				return
			}
		}
		model := cfg.Model
		if model == "" {
			model = r.o.Settings.AIModel()
		}
		prompt := core.RenderTemplate(cfg.Prompt, values)
		// An agent column remembers: a cell it filled before is researched again from what it found.
		remembered := cfg.Memory && old != nil && old.Str() != ""
		if remembered {
			at := ""
			if old.Meta != nil {
				at = first(old.Meta.CheckedAt, old.Meta.UpdatedAt)
			}
			prompt = core.MemoryPrompt(prompt, old.Str(), at)
		}
		callStart := time.Now()
		var out ResearchResult
		err := r.limiter(ctx, "ai", func() error {
			var err error
			out, err = researcher.Research(ctx, ResearchRequest{Prompt: prompt, WebSearch: cfg.WebSearch, Model: model, Effort: cfg.Effort, Reasoning: !cfg.NoReasoning})
			return err
		})
		if err != nil {
			fail(err)
			return
		}
		if remembered && core.IsNoChange(out.Text) {
			// Nothing new: the cell keeps its answer and sources, checked now.
			m := core.CellMeta{}
			if old.Meta != nil {
				m = *old.Meta
			}
			m.CheckedAt, m.RefreshError = updatedAt, ""
			m.Reasoning = out.Reasoning
			m.Attempts = []core.Attempt{{Provider: "claude", Outcome: "hit", Ms: msSince(callStart)}}
			put(core.Cell{Status: "done", Value: old.Value, Meta: &m})
			return
		}
		miss := out.Text == "" || notFound.MatchString(out.Text)
		cell := core.Cell{Status: "done", Value: str(out.Text)}
		outcome := "hit"
		if miss {
			cell = core.Cell{Status: "empty"}
			outcome = "miss"
		}
		sources := out.Sources
		if sources == nil {
			sources = []string{}
		}
		cell.Meta = &core.CellMeta{Provider: "claude", Sources: sources, UpdatedAt: updatedAt, Reasoning: out.Reasoning, PromptVersion: j.promptVersion,
			Attempts: []core.Attempt{{Provider: "claude", Outcome: outcome, Ms: msSince(callStart), Credits: 0}}}
		put(cell)

	case "http":
		callStart := time.Now()
		var res core.HTTPRunResult
		err := r.limiter(ctx, "http", func() error {
			var err error
			res, err = core.RunHTTPRequest(ctx, cfg, core.RowValuesByName(columns, *row), &core.HTTPRunContext{
				ProviderContext: r.providerContext(), Secret: r.o.Settings.Secret, RetryBase: r.o.HTTPRetryBase,
			})
			return err
		})
		if err != nil {
			fail(err)
			return
		}
		ms := msSince(callStart)
		if len(res.Missing) > 0 {
			put(core.Cell{Status: "empty", Meta: &core.CellMeta{Error: "missing input: " + strings.Join(res.Missing, ", "), UpdatedAt: updatedAt}})
			return
		}
		cell := core.Cell{Value: res.Value, Status: "empty"}
		outcome := "miss"
		if res.Value != nil && *res.Value != "" {
			cell.Status, outcome = "done", "hit"
		} else {
			cell.Value = nil
		}
		cell.Meta = &core.CellMeta{Provider: "http", Sources: []string{res.URL}, Raw: res.Raw, UpdatedAt: updatedAt,
			Attempts: []core.Attempt{{Provider: "http", Outcome: outcome, Ms: ms, Credits: 0}}}
		put(cell)
	}
}

// PreviewResult is an HTTP column's request tried on one row.
type PreviewResult struct {
	Value    *string  `json:"value,omitempty"`
	Status   int      `json:"status,omitempty"`
	URL      string   `json:"url,omitempty"`
	Missing  []string `json:"missing,omitempty"`
	Raw      string   `json:"raw,omitempty"`
	Error    string   `json:"error,omitempty"`
	RowLabel string   `json:"rowLabel,omitempty"`
}

// PreviewHTTP runs an HTTP config on the first row that has its inputs, without saving anything.
func (r *Runner) PreviewHTTP(ctx context.Context, tableID string, cfg core.ColumnConfig) PreviewResult {
	columns, _ := r.o.Store.ListColumns(tableID)
	fake := core.Column{ID: "preview", TableID: tableID, Name: "preview", Type: "http", Config: cfg}
	rows, _ := r.o.Store.ListRows(tableID)
	for i, row := range rows {
		if !Ready(fake, columns, row) {
			continue
		}
		label := "Row " + strconv.Itoa(i+1)
		retries := 0
		res, err := core.RunHTTPRequest(ctx, cfg, core.RowValuesByName(columns, row), &core.HTTPRunContext{
			ProviderContext: core.ProviderContext{Fetch: r.o.Fetch, ResolveHost: r.o.ResolveHost, Timeout: 10 * time.Second},
			Secret:          r.o.Settings.Secret, Retries: &retries,
		})
		if err != nil {
			return PreviewResult{Error: err.Error(), RowLabel: label}
		}
		return PreviewResult{Value: res.Value, Status: res.Status, URL: res.URL, Missing: res.Missing, Raw: res.Raw, RowLabel: label}
	}
	return PreviewResult{Error: "No row has all the columns this request uses yet."}
}

type formulaWrite struct {
	rowID, columnID string
	cell            core.Cell
}

// saveFormulas saves recomputed formula cells in one transaction, then tells open tabs. It returns
// the writes that were saved.
func (r *Runner) saveFormulas(tableID string, writes []formulaWrite) []formulaWrite {
	if len(writes) == 0 {
		return nil
	}
	saved := writes
	err := r.o.Store.Tx(func(tx *store.Store) error {
		for _, w := range writes {
			if err := tx.SetCell(w.rowID, w.columnID, w.cell); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		// One bad write mustn't lose them all: save them one by one, keeping those that work.
		log.Printf("saving formula cells in %s: %v; saving them one by one", tableID, err)
		saved = nil
		for _, w := range writes {
			if err := r.o.Store.SetCell(w.rowID, w.columnID, w.cell); err != nil {
				log.Printf("saving formula cell %s/%s: %v", w.rowID, w.columnID, err)
				continue
			}
			saved = append(saved, w)
		}
	}
	for _, w := range saved {
		c := w.cell
		r.emit(tableID, Event{Type: "cell", RowID: w.rowID, ColumnID: w.columnID, Cell: &c})
	}
	return saved
}
