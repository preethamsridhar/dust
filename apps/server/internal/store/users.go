package store

import (
	"database/sql"
	"errors"
	"strings"
)

// User is one person who signs in to Dust. Password is a PBKDF2 hash; it never leaves the server.
type User struct {
	ID        string `json:"id"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	Role      string `json:"role"`
	Password  string `json:"-"`
	CreatedAt string `json:"createdAt"`
}

const userFields = "id, email, name, role, password, created_at"

// ErrEmailTaken is returned when another user already has the email.
var ErrEmailTaken = errors.New("email taken")

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Email, &u.Name, &u.Role, &u.Password, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// CountUsers is how many users there are; none means Dust runs without sign-in.
func (s *Store) CountUsers() int { return s.Count("SELECT COUNT(*) FROM users") }

// CountAdmins is how many users are admins.
func (s *Store) CountAdmins() int {
	return s.Count("SELECT COUNT(*) FROM users WHERE role = 'admin' AND id NOT IN (SELECT user_id FROM user_scim WHERE active = 0)")
}

// ListUsers returns every user, oldest first.
func (s *Store) ListUsers() ([]User, error) {
	rows, err := s.q.QueryContext(bg, "SELECT "+userFields+" FROM users ORDER BY created_at, email")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *u)
	}
	return out, rows.Err()
}

// GetUser returns the user with this id, or nil.
func (s *Store) GetUser(id string) (*User, error) {
	return scanUser(s.q.QueryRowContext(bg, "SELECT "+userFields+" FROM users WHERE id = ?", id))
}

// FindUserByEmail returns the user with this email (any case), or nil.
func (s *Store) FindUserByEmail(email string) (*User, error) {
	return scanUser(s.q.QueryRowContext(bg, "SELECT "+userFields+" FROM users WHERE email = ?", strings.ToLower(strings.TrimSpace(email))))
}

// CreateUser adds a user; the email is kept in lower case.
func (s *Store) CreateUser(email, name, role, passwordHash string) (User, error) {
	u := User{ID: NewID("usr"), Email: strings.ToLower(strings.TrimSpace(email)), Name: strings.TrimSpace(name), Role: role, Password: passwordHash, CreatedAt: nowISO()}
	if existing, err := s.FindUserByEmail(u.Email); err != nil {
		return User{}, err
	} else if existing != nil {
		return User{}, ErrEmailTaken
	}
	_, err := s.exec("INSERT INTO users ("+userFields+") VALUES (?, ?, ?, ?, ?, ?)", u.ID, u.Email, u.Name, u.Role, u.Password, u.CreatedAt)
	return u, err
}

// UpdateUser saves a user's email (kept in lower case), name, role and password hash.
func (s *Store) UpdateUser(u User) error {
	_, err := s.exec("UPDATE users SET email = ?, name = ?, role = ?, password = ? WHERE id = ?", strings.ToLower(strings.TrimSpace(u.Email)), u.Name, u.Role, u.Password, u.ID)
	return err
}

// DeleteUser removes a user and their sessions.
func (s *Store) DeleteUser(id string) error {
	return s.Tx(func(tx *Store) error {
		if _, err := tx.exec("DELETE FROM sessions WHERE user_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.exec("DELETE FROM user_identities WHERE user_id = ?", id); err != nil {
			return err
		}
		if _, err := tx.exec("DELETE FROM user_scim WHERE user_id = ?", id); err != nil {
			return err
		}
		_, err := tx.exec("DELETE FROM users WHERE id = ?", id)
		return err
	})
}

// CreateSession records a session by the hash of its token, ending at expiresAt (ms).
func (s *Store) CreateSession(tokenHash, userID string, expiresAt int64) error {
	_, err := s.exec("INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)", tokenHash, userID, expiresAt, nowISO())
	return err
}

// SessionUser returns the user a session belongs to, or nil when it is unknown or ended by now (ms).
func (s *Store) SessionUser(tokenHash string, now int64) (*User, error) {
	return scanUser(s.q.QueryRowContext(bg, "SELECT u.id, u.email, u.name, u.role, u.password, u.created_at FROM sessions s JOIN users u ON u.id = s.user_id WHERE s.token_hash = ? AND s.expires_at > ? AND u.id NOT IN (SELECT user_id FROM user_scim WHERE active = 0)", tokenHash, now))
}

// DeleteSession ends one session.
func (s *Store) DeleteSession(tokenHash string) error {
	_, err := s.exec("DELETE FROM sessions WHERE token_hash = ?", tokenHash)
	return err
}

// DeleteUserSessions ends a user's sessions, except keep (a token hash, or "").
func (s *Store) DeleteUserSessions(userID, keep string) error {
	_, err := s.exec("DELETE FROM sessions WHERE user_id = ? AND token_hash != ?", userID, keep)
	return err
}

// PurgeSessions deletes sessions that ended before now (ms).
func (s *Store) PurgeSessions(now int64) error {
	_, err := s.exec("DELETE FROM sessions WHERE expires_at <= ?", now)
	return err
}

// IdentityUser returns the user a single sign-on identity (issuer and subject) is linked to, or nil.
func (s *Store) IdentityUser(issuer, subject string) (*User, error) {
	return scanUser(s.q.QueryRowContext(bg, "SELECT u.id, u.email, u.name, u.role, u.password, u.created_at FROM user_identities i JOIN users u ON u.id = i.user_id WHERE i.issuer = ? AND i.subject = ?", issuer, subject))
}

// LinkIdentity links a single sign-on identity to a user.
func (s *Store) LinkIdentity(issuer, subject, userID string) error {
	_, err := s.exec("INSERT OR REPLACE INTO user_identities (issuer, subject, user_id) VALUES (?, ?, ?)", issuer, subject, userID)
	return err
}

// SCIM is what an identity provider manages about a user: its own id for them, and whether the
// account is on.
type SCIM struct {
	ExternalID string
	Active     bool
}

// UserSCIM returns a user's SCIM state; a user the provider never touched is active.
func (s *Store) UserSCIM(userID string) (SCIM, error) {
	out := SCIM{Active: true}
	var active int
	err := s.q.QueryRowContext(bg, "SELECT external_id, active FROM user_scim WHERE user_id = ?", userID).Scan(&out.ExternalID, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	out.Active = active != 0
	return out, err
}

// SetUserSCIM saves a user's SCIM state; turning an account off also ends its sessions.
func (s *Store) SetUserSCIM(userID string, v SCIM) error {
	return s.Tx(func(tx *Store) error {
		active := 0
		if v.Active {
			active = 1
		}
		if _, err := tx.exec("INSERT OR REPLACE INTO user_scim (user_id, external_id, active) VALUES (?, ?, ?)", userID, v.ExternalID, active); err != nil {
			return err
		}
		if !v.Active {
			_, err := tx.exec("DELETE FROM sessions WHERE user_id = ?", userID)
			return err
		}
		return nil
	})
}

// InactiveUsers is the ids of accounts turned off by an identity provider.
func (s *Store) InactiveUsers() (map[string]bool, error) {
	rows, err := s.q.QueryContext(bg, "SELECT user_id FROM user_scim WHERE active = 0")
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
