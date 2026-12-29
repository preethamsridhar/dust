package store

import (
	"database/sql"
	"errors"
)

// TableHook is a table's inbound webhook.
type TableHook struct {
	TableID string `json:"tableId"`
	HookID  string `json:"hookId"`
	Secret  string `json:"secret"`
	// OldSecret is still accepted until OldSecretUntil (ms), after a rotation.
	OldSecret      *string `json:"oldSecret"`
	OldSecretUntil *int64  `json:"oldSecretUntil"`
	MatchColumnID  *string `json:"matchColumnId"`
	AddColumns     bool    `json:"addColumns"`
	CreatedAt      string  `json:"createdAt"`
}

// HookDelivery is one inbound delivery, as the log shows it.
type HookDelivery struct {
	ID         int64   `json:"id"`
	At         int64   `json:"at"`
	Status     int     `json:"status"`
	Added      int     `json:"added"`
	Updated    int     `json:"updated"`
	Error      *string `json:"error"`
	DeliveryID *string `json:"deliveryId"`
}

const hookFields = "table_id, hook_id, secret, old_secret, old_secret_until, match_column_id, add_columns, created_at"

func (s *Store) hook(where string, arg string) (*TableHook, error) {
	var h TableHook
	var old, match sql.NullString
	var until sql.NullInt64
	var add int
	err := s.q.QueryRowContext(bg, "SELECT "+hookFields+" FROM table_hooks WHERE "+where+" = ?", arg).
		Scan(&h.TableID, &h.HookID, &h.Secret, &old, &until, &match, &add, &h.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	h.OldSecret, h.MatchColumnID, h.AddColumns = strp(old), strp(match), add != 0
	if until.Valid {
		h.OldSecretUntil = &until.Int64
	}
	return &h, nil
}

// GetHook returns a table's webhook, or nil.
func (s *Store) GetHook(tableID string) (*TableHook, error) { return s.hook("table_id", tableID) }

// FindHook returns the webhook with this public id, or nil.
func (s *Store) FindHook(hookID string) (*TableHook, error) { return s.hook("hook_id", hookID) }

// SaveHook saves a table's webhook.
func (s *Store) SaveHook(h TableHook) error {
	var until any
	if h.OldSecretUntil != nil {
		until = *h.OldSecretUntil
	}
	add := 0
	if h.AddColumns {
		add = 1
	}
	_, err := s.exec("INSERT OR REPLACE INTO table_hooks ("+hookFields+") VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
		h.TableID, h.HookID, h.Secret, nullStr(h.OldSecret), until, nullStr(h.MatchColumnID), add, h.CreatedAt)
	return err
}

// DeleteHook removes a table's webhook and its log.
func (s *Store) DeleteHook(tableID string) error {
	return s.Tx(func(tx *Store) error {
		for _, t := range []string{"table_hooks", "hook_deliveries", "hook_seen"} {
			if _, err := tx.exec("DELETE FROM "+t+" WHERE table_id = ?", tableID); err != nil {
				return err
			}
		}
		return nil
	})
}

// LogDelivery records a delivery, keeping the newest 50 per table.
func (s *Store) LogDelivery(tableID string, d HookDelivery) error {
	if _, err := s.exec("INSERT INTO hook_deliveries (table_id, at, status, added, updated, error, delivery_id) VALUES (?, ?, ?, ?, ?, ?, ?)",
		tableID, d.At, d.Status, d.Added, d.Updated, nullStr(d.Error), nullStr(d.DeliveryID)); err != nil {
		return err
	}
	_, err := s.exec("DELETE FROM hook_deliveries WHERE table_id = ? AND id NOT IN (SELECT id FROM hook_deliveries WHERE table_id = ? ORDER BY id DESC LIMIT 50)",
		tableID, tableID)
	return err
}

// ListDeliveries lists a table's deliveries, newest first.
func (s *Store) ListDeliveries(tableID string) ([]HookDelivery, error) {
	rows, err := s.q.QueryContext(bg, "SELECT id, at, status, added, updated, error, delivery_id FROM hook_deliveries WHERE table_id = ? ORDER BY id DESC", tableID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HookDelivery{}
	for rows.Next() {
		var d HookDelivery
		var e, id sql.NullString
		if err := rows.Scan(&d.ID, &d.At, &d.Status, &d.Added, &d.Updated, &e, &id); err != nil {
			return nil, err
		}
		d.Error, d.DeliveryID = strp(e), strp(id)
		out = append(out, d)
	}
	return out, rows.Err()
}

// MarkDelivery is true the first time a delivery id is seen in 24 hours.
func (s *Store) MarkDelivery(tableID, deliveryID string, now int64) (bool, error) {
	if _, err := s.exec("DELETE FROM hook_seen WHERE at < ?", now-24*3600_000); err != nil {
		return false, err
	}
	r, err := s.exec("INSERT OR IGNORE INTO hook_seen (table_id, delivery_id, at) VALUES (?, ?, ?)", tableID, deliveryID, now)
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	return n > 0, nil
}
