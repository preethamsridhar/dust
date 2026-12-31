package store

import (
	"database/sql"
	"strings"
)

// Automation is an action a table takes on each row once, when the row comes to match a condition.
// When and Action are JSON the server reads (a run condition, and what to do).
type Automation struct {
	ID        string `json:"id"`
	TableID   string `json:"tableId"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	When      string `json:"when"`
	Action    string `json:"action"`
	CreatedAt string `json:"createdAt"`
}

// AutomationRun is one firing: how many rows it took, and how it went.
type AutomationRun struct {
	AutomationID string `json:"automationId"`
	At           int64  `json:"at"`
	Rows         int    `json:"rows"`
	Status       string `json:"status"`
	Detail       string `json:"detail"`
}

const automationFields = "id, table_id, name, enabled, cond, action, created_at"

func scanAutomations(rows *sql.Rows, err error) ([]Automation, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Automation{}
	for rows.Next() {
		var a Automation
		var on int
		if err := rows.Scan(&a.ID, &a.TableID, &a.Name, &on, &a.When, &a.Action, &a.CreatedAt); err != nil {
			return nil, err
		}
		a.Enabled = on == 1
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveAutomation adds an automation or replaces it, keeping the rows it has already fired for.
func (s *Store) SaveAutomation(a Automation) error {
	on := 0
	if a.Enabled {
		on = 1
	}
	_, err := s.exec("INSERT INTO automations ("+automationFields+") VALUES (?, ?, ?, ?, ?, ?, ?) "+
		"ON CONFLICT(id) DO UPDATE SET name = excluded.name, enabled = excluded.enabled, cond = excluded.cond, action = excluded.action",
		a.ID, a.TableID, a.Name, on, a.When, a.Action, a.CreatedAt)
	return err
}

// ListAutomations lists a table's automations, oldest first.
func (s *Store) ListAutomations(tableID string) ([]Automation, error) {
	return scanAutomations(s.q.QueryContext(bg, "SELECT "+automationFields+" FROM automations WHERE table_id = ? ORDER BY created_at, id", tableID))
}

// EnabledAutomations lists every table's automations that are on.
func (s *Store) EnabledAutomations() ([]Automation, error) {
	return scanAutomations(s.q.QueryContext(bg, "SELECT "+automationFields+" FROM automations WHERE enabled = 1 ORDER BY table_id, created_at, id"))
}

// GetAutomation is one automation, or nil.
func (s *Store) GetAutomation(id string) (*Automation, error) {
	l, err := scanAutomations(s.q.QueryContext(bg, "SELECT "+automationFields+" FROM automations WHERE id = ?", id))
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return &l[0], nil
}

// DeleteAutomation removes an automation, the rows it fired for and its log.
func (s *Store) DeleteAutomation(id string) error {
	_, err := s.exec("DELETE FROM automations WHERE id = ?", id)
	return err
}

// ClaimRows marks rows as fired for an automation and returns the ones that weren't already, in
// order: a row is only ever claimed once, however many changes race to fire it.
func (s *Store) ClaimRows(automationID string, rowIDs []string, at int64) ([]string, error) {
	out := []string{}
	err := s.Tx(func(tx *Store) error {
		for _, id := range rowIDs {
			r, err := tx.exec("INSERT OR IGNORE INTO automation_rows (automation_id, row_id, at) VALUES (?, ?, ?)", automationID, id, at)
			if err != nil {
				return err
			}
			if n, _ := r.RowsAffected(); n == 1 {
				out = append(out, id)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ReleaseRows unmarks rows whose action couldn't start, so they fire next time.
func (s *Store) ReleaseRows(automationID string, rowIDs []string) error {
	if len(rowIDs) == 0 {
		return nil
	}
	args := []any{automationID}
	for _, id := range rowIDs {
		args = append(args, id)
	}
	_, err := s.exec("DELETE FROM automation_rows WHERE automation_id = ? AND row_id IN (?"+strings.Repeat(", ?", len(rowIDs)-1)+")", args...)
	return err
}

// ClaimedRows are the rows an automation has fired for.
func (s *Store) ClaimedRows(automationID string) (map[string]bool, error) {
	rows, err := s.q.QueryContext(bg, "SELECT row_id FROM automation_rows WHERE automation_id = ?", automationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// LogAutomation records a firing, keeping the newest 50 per automation.
func (s *Store) LogAutomation(r AutomationRun) error {
	if _, err := s.exec("INSERT INTO automation_runs (automation_id, at, rows, status, detail) VALUES (?, ?, ?, ?, ?)",
		r.AutomationID, r.At, r.Rows, r.Status, r.Detail); err != nil {
		return err
	}
	_, err := s.exec("DELETE FROM automation_runs WHERE automation_id = ? AND id NOT IN (SELECT id FROM automation_runs WHERE automation_id = ? ORDER BY id DESC LIMIT 50)",
		r.AutomationID, r.AutomationID)
	return err
}

// AutomationLog lists an automation's firings, newest first.
func (s *Store) AutomationLog(automationID string) ([]AutomationRun, error) {
	rows, err := s.q.QueryContext(bg, "SELECT automation_id, at, rows, status, detail FROM automation_runs WHERE automation_id = ? ORDER BY id DESC", automationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutomationRun{}
	for rows.Next() {
		var r AutomationRun
		if err := rows.Scan(&r.AutomationID, &r.At, &r.Rows, &r.Status, &r.Detail); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// FiredCount is how many rows an automation has acted on (rows claimed at 0 were skipped: they
// already matched when it was made).
func (s *Store) FiredCount(automationID string) (int, error) {
	var n int
	err := s.q.QueryRowContext(bg, "SELECT COUNT(*) FROM automation_rows WHERE automation_id = ? AND at > 0", automationID).Scan(&n)
	return n, err
}
