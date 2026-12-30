package store

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// SavedView is a named way of looking at a table: its search, filters, sort and hidden columns.
// View is that set as JSON; the server checks its shape.
type SavedView struct {
	ID        string          `json:"id"`
	TableID   string          `json:"tableId"`
	Name      string          `json:"name"`
	View      json.RawMessage `json:"view"`
	CreatedAt string          `json:"createdAt"`
	UpdatedAt string          `json:"updatedAt"`
}

const viewColumns = "id, table_id, name, config, created_at, updated_at"

func scanView(row interface{ Scan(...any) error }) (SavedView, error) {
	var v SavedView
	var config string
	err := row.Scan(&v.ID, &v.TableID, &v.Name, &config, &v.CreatedAt, &v.UpdatedAt)
	v.View = json.RawMessage(config)
	return v, err
}

// ListViews is a table's saved views, oldest first.
func (s *Store) ListViews(tableID string) ([]SavedView, error) {
	rows, err := s.q.QueryContext(bg, "SELECT "+viewColumns+" FROM views WHERE table_id = ? ORDER BY rowid", tableID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SavedView{}
	for rows.Next() {
		v, err := scanView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetView is one of a table's views, or nil.
func (s *Store) GetView(tableID, id string) (*SavedView, error) {
	v, err := scanView(s.q.QueryRowContext(bg, "SELECT "+viewColumns+" FROM views WHERE table_id = ? AND id = ?", tableID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// CreateView saves a view.
func (s *Store) CreateView(tableID, name string, view json.RawMessage) (SavedView, error) {
	now := nowISO()
	v := SavedView{ID: NewID("view"), TableID: tableID, Name: name, View: view, CreatedAt: now, UpdatedAt: now}
	_, err := s.exec("INSERT INTO views (id, table_id, name, config, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
		v.ID, tableID, name, string(view), now, now)
	return v, err
}

// UpdateView renames a view and/or replaces its set (nil leaves either alone).
func (s *Store) UpdateView(id string, name *string, view json.RawMessage) error {
	if name != nil {
		if _, err := s.exec("UPDATE views SET name = ?, updated_at = ? WHERE id = ?", *name, nowISO(), id); err != nil {
			return err
		}
	}
	if view != nil {
		if _, err := s.exec("UPDATE views SET config = ?, updated_at = ? WHERE id = ?", string(view), nowISO(), id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteView deletes a view.
func (s *Store) DeleteView(id string) error {
	_, err := s.exec("DELETE FROM views WHERE id = ?", id)
	return err
}
