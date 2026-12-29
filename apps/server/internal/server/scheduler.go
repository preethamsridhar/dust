package server

// Scheduled re-runs: every minute, starts the columns whose refresh is due. When each column last
// ran is kept in the database, so a restart picks up where it left off (and runs an overdue column
// once, not once per missed slot).

import (
	"errors"
	"log"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// Scheduler starts scheduled re-runs.
type Scheduler struct {
	Store  *store.Store
	Runner *Runner
	// Now is the clock (tests set it).
	Now func() time.Time
	// Interval is how often to look for due columns (default a minute).
	Interval time.Duration

	stopOnce sync.Once
	stop     chan struct{}
}

func (s *Scheduler) nowMs() int64 {
	if s.Now != nil {
		return s.Now().UnixMilli()
	}
	return time.Now().UnixMilli()
}

// Start checks for due columns every Interval, and once 5 seconds after starting.
func (s *Scheduler) Start() {
	s.stop = make(chan struct{})
	every := s.Interval
	if every == 0 {
		every = time.Minute
	}
	tick := func() {
		defer func() {
			if p := recover(); p != nil {
				log.Printf("scheduled re-run check failed: %v", p)
			}
		}()
		s.Tick()
	}
	go func() {
		first := time.NewTimer(5 * time.Second)
		t := time.NewTicker(every)
		defer first.Stop()
		defer t.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-first.C:
				tick()
			case <-t.C:
				tick()
			}
		}
	}()
}

// Stop stops checking.
func (s *Scheduler) Stop() {
	s.stopOnce.Do(func() {
		if s.stop != nil {
			close(s.stop)
		}
	})
}

// Reset is for a schedule just turned on or changed: count from now, don't run straight away.
func (s *Scheduler) Reset(columnID string) {
	if err := s.Store.SetRefreshedAt(columnID, s.nowMs()); err != nil {
		log.Printf("resetting schedule of %s: %v", columnID, err)
	}
}

// RunNow re-runs a column now like a scheduled run (change tracking, signals) and restarts its clock.
func (s *Scheduler) RunNow(columnID string) (int, error) {
	col, err := s.Store.GetColumn(columnID)
	if err != nil {
		return 0, err
	}
	if col == nil {
		return 0, errors.New("column not found")
	}
	if col.Config.Refresh != "" {
		s.Reset(col.ID)
	}
	return s.Runner.Run(col.TableID, col.ID, RunOptions{Mode: "all", RowIDs: s.rowsFor(*col), Refresh: true})
}

// rowsFor are the rows a re-run should touch: they have the inputs, and the value wasn't typed in.
func (s *Scheduler) rowsFor(col core.Column) []string {
	columns, _ := s.Store.ListColumns(col.TableID)
	rows, _ := s.Store.ListRows(col.TableID)
	ids := []string{}
	for _, r := range rows {
		c, ok := r.Cells[col.ID]
		if ok && c.Meta != nil && c.Meta.Provider == "manual" && c.Str() != "" {
			continue
		}
		if Ready(col, columns, r) {
			ids = append(ids, r.ID)
		}
	}
	return ids
}

// Tick starts every due column and returns the ids of the columns that started.
func (s *Scheduler) Tick() []string {
	now := s.nowMs()
	started := []string{}
	cols, err := s.Store.ListScheduled()
	if err != nil {
		log.Printf("listing scheduled columns: %v", err)
		return started
	}
	for _, col := range cols {
		every := col.Config.Refresh
		if every == "" {
			continue
		}
		if col.LastAt == nil {
			_ = s.Store.SetRefreshedAt(col.ID, now) // first sight: start its clock
			continue
		}
		if !core.IsDue(*col.LastAt, every, now) || s.Runner.Status(col.ID).Running {
			continue // a running column is tried again next tick
		}
		rowIDs := s.rowsFor(col.Column)
		_ = s.Store.SetRefreshedAt(col.ID, now)
		n, err := s.Runner.Run(col.TableID, col.ID, RunOptions{Mode: "all", RowIDs: rowIDs, Refresh: true})
		if err != nil {
			log.Printf("scheduled re-run of column %s failed: %v", col.ID, err)
		} else if n > 0 {
			started = append(started, col.ID)
		}
	}
	return started
}

// RefreshInfo is when a scheduled column last ran and runs next.
type RefreshInfo struct {
	Every  string `json:"every"`
	LastAt string `json:"lastAt"`
	NextAt string `json:"nextAt"`
}

// Info is when each scheduled column of a table last ran and runs next.
func (s *Scheduler) Info(tableID string) map[string]RefreshInfo {
	out := map[string]RefreshInfo{}
	cols, _ := s.Store.ListScheduled()
	for _, col := range cols {
		every := col.Config.Refresh
		if col.TableID != tableID || every == "" {
			continue
		}
		last := s.nowMs()
		if col.LastAt != nil {
			last = *col.LastAt
		}
		out[col.ID] = RefreshInfo{Every: every, LastAt: isoAt(time.UnixMilli(last)), NextAt: isoAt(time.UnixMilli(core.NextRefreshAt(last, every)))}
	}
	return out
}
