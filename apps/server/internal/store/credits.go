package store

import (
	"database/sql"
	"errors"
	"sort"
)

// ColumnRunsKept is how many runs are kept per table for its credit history. Column totals keep
// counting what pruned runs spent.
const ColumnRunsKept = 200

// ColumnRun is one run of a column (by hand, automatic or scheduled) and the provider credits it spent.
type ColumnRun struct {
	ID         string `json:"id"`
	TableID    string `json:"tableId"`
	ColumnID   string `json:"columnId"`
	ColumnName string `json:"columnName,omitempty"`
	// Kind is "run", or "refresh" for a scheduled re-run.
	Kind string `json:"kind"`
	// Status is running, done or stopped.
	Status     string             `json:"status"`
	Rows       int                `json:"rows"`
	Done       int                `json:"done"`
	Credits    float64            `json:"credits"`
	ByProvider map[string]float64 `json:"byProvider"`
	StartedAt  string             `json:"startedAt"`
	FinishedAt string             `json:"finishedAt,omitempty"`
}

// CreditTotal is what a column has spent, over all its runs.
type CreditTotal struct {
	Credits    float64            `json:"credits"`
	ByProvider map[string]float64 `json:"byProvider"`
	// Budget is the column's credit cap, filled in by the API (nil: none).
	Budget *float64 `json:"budget,omitempty"`
}

// StartColumnRun records a run as it starts.
func (s *Store) StartColumnRun(r ColumnRun) error {
	_, err := s.exec("INSERT INTO column_runs (id, table_id, column_id, kind, status, rows, started_at) VALUES (?, ?, ?, ?, 'running', ?, ?)",
		r.ID, r.TableID, r.ColumnID, r.Kind, r.Rows, r.StartedAt)
	return err
}

// AddRunCredits adds one cell's spend to its run and to the column's total, together.
func (s *Store) AddRunCredits(runID, tableID, columnID string, byProvider map[string]float64) error {
	return s.Tx(func(tx *Store) error {
		for provider, credits := range byProvider {
			if credits == 0 {
				continue
			}
			if _, err := tx.exec("INSERT INTO run_credits (run_id, provider, credits) VALUES (?, ?, ?) ON CONFLICT (run_id, provider) DO UPDATE SET credits = credits + excluded.credits",
				runID, provider, credits); err != nil {
				return err
			}
			if _, err := tx.exec("UPDATE column_runs SET credits = credits + ? WHERE id = ?", credits, runID); err != nil {
				return err
			}
			if _, err := tx.exec("INSERT INTO column_credits (column_id, table_id, provider, credits) VALUES (?, ?, ?, ?) ON CONFLICT (column_id, provider) DO UPDATE SET credits = credits + excluded.credits",
				columnID, tableID, provider, credits); err != nil {
				return err
			}
		}
		return nil
	})
}

// FinishColumnRun closes a run, and prunes the table's oldest runs past ColumnRunsKept.
func (s *Store) FinishColumnRun(runID, status string, done int, at string) error {
	return s.Tx(func(tx *Store) error {
		var tableID string
		if err := tx.q.QueryRowContext(bg, "SELECT table_id FROM column_runs WHERE id = ?", runID).Scan(&tableID); err != nil {
			if err == sql.ErrNoRows {
				return nil
			}
			return err
		}
		if _, err := tx.exec("UPDATE column_runs SET status = ?, done = ?, finished_at = ? WHERE id = ?", status, done, at, runID); err != nil {
			return err
		}
		_, err := tx.exec("DELETE FROM column_runs WHERE table_id = ? AND rowid <= (SELECT rowid FROM column_runs WHERE table_id = ? ORDER BY rowid DESC LIMIT 1 OFFSET ?)",
			tableID, tableID, ColumnRunsKept)
		return err
	})
}

// StopUnfinishedRuns marks runs a restart cut off as stopped: after a restart nothing is running.
func (s *Store) StopUnfinishedRuns() (int, error) {
	res, err := s.exec("UPDATE column_runs SET status = 'stopped', finished_at = ? WHERE status = 'running'", nowISO())
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// ListColumnRuns returns a table's runs, newest first, with what each spent per provider.
func (s *Store) ListColumnRuns(tableID string, limit int) ([]ColumnRun, error) {
	rows, err := s.q.QueryContext(bg, `SELECT r.id, r.column_id, c.name, r.kind, r.status, r.rows, r.done, r.credits, r.started_at, r.finished_at
		FROM column_runs r JOIN columns c ON c.id = r.column_id WHERE r.table_id = ? ORDER BY r.rowid DESC LIMIT ?`, tableID, limit)
	if err != nil {
		return nil, err
	}
	out := []ColumnRun{}
	index := map[string]int{}
	for rows.Next() {
		r := ColumnRun{TableID: tableID, ByProvider: map[string]float64{}}
		var finished sql.NullString
		if err := rows.Scan(&r.ID, &r.ColumnID, &r.ColumnName, &r.Kind, &r.Status, &r.Rows, &r.Done, &r.Credits, &r.StartedAt, &finished); err != nil {
			rows.Close()
			return nil, err
		}
		r.FinishedAt = finished.String
		index[r.ID] = len(out)
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return out, nil
	}
	spent, err := s.q.QueryContext(bg, `SELECT rc.run_id, rc.provider, rc.credits FROM run_credits rc
		JOIN column_runs r ON r.id = rc.run_id WHERE r.table_id = ?`, tableID)
	if err != nil {
		return nil, err
	}
	defer spent.Close()
	for spent.Next() {
		var id, provider string
		var credits float64
		if err := spent.Scan(&id, &provider, &credits); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			out[i].ByProvider[provider] = credits
		}
	}
	return out, spent.Err()
}

// CreditTotals is what each column of a table has spent, by column id. Columns that never spent
// a credit are left out.
func (s *Store) CreditTotals(tableID string) (map[string]CreditTotal, error) {
	rows, err := s.q.QueryContext(bg, "SELECT column_id, provider, credits FROM column_credits WHERE table_id = ?", tableID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]CreditTotal{}
	for rows.Next() {
		var col, provider string
		var credits float64
		if err := rows.Scan(&col, &provider, &credits); err != nil {
			return nil, err
		}
		t, ok := out[col]
		if !ok {
			t.ByProvider = map[string]float64{}
		}
		t.ByProvider[provider] = credits
		t.Credits += credits
		out[col] = t
	}
	return out, rows.Err()
}

// ColumnSpent is what a column has spent across all its runs.
func (s *Store) ColumnSpent(columnID string) (float64, error) {
	var total float64
	err := s.q.QueryRowContext(bg, "SELECT COALESCE(SUM(credits), 0) FROM column_credits WHERE column_id = ?", columnID).Scan(&total)
	return total, err
}

// Providers lists a spend's providers, biggest first (ties by name), for messages.
func Providers(byProvider map[string]float64) []string {
	ids := make([]string, 0, len(byProvider))
	for id, c := range byProvider {
		if c != 0 {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool {
		if byProvider[ids[i]] != byProvider[ids[j]] {
			return byProvider[ids[i]] > byProvider[ids[j]]
		}
		return ids[i] < ids[j]
	})
	return ids
}

// LastColumnRun is a column's latest run, finished or not, or nil when it never ran.
func (s *Store) LastColumnRun(columnID string) (*ColumnRun, error) {
	r := ColumnRun{ColumnID: columnID, ByProvider: map[string]float64{}}
	var finished sql.NullString
	err := s.q.QueryRowContext(bg, `SELECT r.id, r.table_id, c.name, r.kind, r.status, r.rows, r.done, r.credits, r.started_at, r.finished_at
		FROM column_runs r JOIN columns c ON c.id = r.column_id WHERE r.column_id = ? ORDER BY r.rowid DESC LIMIT 1`, columnID).
		Scan(&r.ID, &r.TableID, &r.ColumnName, &r.Kind, &r.Status, &r.Rows, &r.Done, &r.Credits, &r.StartedAt, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.FinishedAt = finished.String
	spent, err := s.q.QueryContext(bg, "SELECT provider, credits FROM run_credits WHERE run_id = ?", r.ID)
	if err != nil {
		return nil, err
	}
	defer spent.Close()
	for spent.Next() {
		var provider string
		var credits float64
		if err := spent.Scan(&provider, &credits); err != nil {
			return nil, err
		}
		r.ByProvider[provider] = credits
	}
	return &r, spent.Err()
}
