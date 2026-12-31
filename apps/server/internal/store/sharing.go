package store

import "database/sql"

// Share is who may see a table kept to some people: its owner, and others at a level (viewer or
// editor). A table with no Share is open to everyone in the Dust. Admins always see every table.
type Share struct {
	Owner  string            // user id; "" once the owner is removed
	People map[string]string // user id -> viewer or editor
}

// TableShare returns a table's Share, or nil when it's open to everyone.
func (s *Store) TableShare(tableID string) (*Share, error) {
	var owner string
	err := s.q.QueryRowContext(bg, "SELECT owner_id FROM table_shares WHERE table_id = ?", tableID).Scan(&owner)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := &Share{Owner: owner, People: map[string]string{}}
	rows, err := s.q.QueryContext(bg, "SELECT user_id, level FROM table_share_people WHERE table_id = ?", tableID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, level string
		if err := rows.Scan(&id, &level); err != nil {
			return nil, err
		}
		out.People[id] = level
	}
	return out, rows.Err()
}

// SetTableShare keeps a table to share's people, or opens it to everyone when share is nil.
func (s *Store) SetTableShare(tableID string, share *Share) error {
	return s.Tx(func(tx *Store) error {
		if _, err := tx.exec("DELETE FROM table_shares WHERE table_id = ?", tableID); err != nil {
			return err
		}
		if share == nil {
			return nil
		}
		if _, err := tx.exec("INSERT INTO table_shares (table_id, owner_id) VALUES (?, ?)", tableID, share.Owner); err != nil {
			return err
		}
		for id, level := range share.People {
			if _, err := tx.exec("INSERT INTO table_share_people (table_id, user_id, level) VALUES (?, ?, ?)", tableID, id, level); err != nil {
				return err
			}
		}
		return nil
	})
}

// HiddenTables is the ids of the tables kept from a user: kept to some people, not owned by them,
// and not shared with them. Admins are the caller's business.
func (s *Store) HiddenTables(userID string) (map[string]bool, error) {
	rows, err := s.q.QueryContext(bg, `SELECT table_id FROM table_shares WHERE owner_id != ?
		AND table_id NOT IN (SELECT table_id FROM table_share_people WHERE user_id = ?)`, userID, userID)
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
