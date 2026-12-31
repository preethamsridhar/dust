package store

// AuditKept is how many audit entries are kept; older ones are dropped as new ones come in.
const AuditKept = 50000

// AuditEntry is one thing someone did: who, what, to which table or person, and when (ms).
type AuditEntry struct {
	ID     int64  `json:"id"`
	At     int64  `json:"-"`
	Actor  string `json:"actor"`
	Action string `json:"action"`
	Target string `json:"target,omitempty"`
}

// AddAudit records an entry. Every 1,000 entries it drops the oldest down to AuditKept - 1,000, so there
// are never more than AuditKept.
func (s *Store) AddAudit(e AuditEntry) error {
	res, err := s.exec("INSERT INTO audit_log (at, actor, action, target) VALUES (?, ?, ?, ?)", e.At, e.Actor, e.Action, e.Target)
	if err != nil {
		return err
	}
	if id, err := res.LastInsertId(); err == nil && id%1000 == 0 {
		_, err = s.exec("DELETE FROM audit_log WHERE id <= ?", id-AuditKept+1000)
		return err
	}
	return nil
}

// Audit lists up to limit entries, newest first, older than the entry before (0 for the newest).
func (s *Store) Audit(before int64, limit int) ([]AuditEntry, error) {
	q := "SELECT id, at, actor, action, target FROM audit_log"
	args := []any{}
	if before > 0 {
		q += " WHERE id < ?"
		args = append(args, before)
	}
	q += " ORDER BY id DESC LIMIT ?"
	rows, err := s.q.QueryContext(bg, q, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Target); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
