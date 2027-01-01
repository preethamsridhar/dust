// Package store keeps tables, columns, rows and everything around them in SQLite. The schema and
// the JSON stored in it are the same as the TypeScript server's, so an existing database opens as is.
//
// Each row's cells are one JSON object keyed by column id; single cells are updated in place with
// json_set so concurrent enrichments don't clobber each other.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	_ "modernc.org/sqlite"
)

// CellRunsKept is how many runs are kept per cell for its history.
const CellRunsKept = 20

// NewID makes an id like tbl_3f9c0a1b2c3d4e5f.
func NewID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

const schema = `
CREATE TABLE IF NOT EXISTS tables (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS columns (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  type TEXT NOT NULL,
  config TEXT NOT NULL,
  position INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS rows (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  cells TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS rows_by_table ON rows(table_id, position);
CREATE INDEX IF NOT EXISTS columns_by_table ON columns(table_id, position);
CREATE TABLE IF NOT EXISTS provider_cache (
  key TEXT PRIMARY KEY,
  result TEXT NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS column_refresh (
  column_id TEXT PRIMARY KEY REFERENCES columns(id) ON DELETE CASCADE,
  last_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS signals (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  column_id TEXT NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  row_id TEXT NOT NULL REFERENCES rows(id) ON DELETE CASCADE,
  previous TEXT NOT NULL,
  value TEXT NOT NULL,
  at TEXT NOT NULL,
  delivery TEXT
);
CREATE INDEX IF NOT EXISTS signals_by_time ON signals(at DESC);
CREATE INDEX IF NOT EXISTS signals_by_table ON signals(table_id, at DESC);
CREATE TABLE IF NOT EXISTS crm_links (
  row_id TEXT NOT NULL REFERENCES rows(id) ON DELETE CASCADE,
  crm TEXT NOT NULL,
  object TEXT NOT NULL,
  remote_id TEXT NOT NULL,
  pushed_at TEXT NOT NULL,
  PRIMARY KEY (row_id, crm, object)
);
CREATE TABLE IF NOT EXISTS crm_pushes (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  started_at TEXT NOT NULL,
  summary TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS crm_pushes_by_table ON crm_pushes(table_id, started_at DESC);
CREATE TABLE IF NOT EXISTS table_hooks (
  table_id TEXT PRIMARY KEY REFERENCES tables(id) ON DELETE CASCADE,
  hook_id TEXT NOT NULL UNIQUE,
  secret TEXT NOT NULL,
  old_secret TEXT,
  old_secret_until INTEGER,
  match_column_id TEXT,
  add_columns INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS hook_deliveries (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  at INTEGER NOT NULL,
  status INTEGER NOT NULL,
  added INTEGER NOT NULL DEFAULT 0,
  updated INTEGER NOT NULL DEFAULT 0,
  error TEXT,
  delivery_id TEXT
);
CREATE INDEX IF NOT EXISTS hook_deliveries_by_table ON hook_deliveries(table_id, id DESC);
CREATE TABLE IF NOT EXISTS hook_seen (
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  delivery_id TEXT NOT NULL,
  at INTEGER NOT NULL,
  PRIMARY KEY (table_id, delivery_id)
);
CREATE TABLE IF NOT EXISTS cell_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  row_id TEXT NOT NULL REFERENCES rows(id) ON DELETE CASCADE,
  column_id TEXT NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  at TEXT NOT NULL,
  kind TEXT NOT NULL,
  status TEXT NOT NULL,
  value TEXT,
  provider TEXT,
  credits REAL,
  error TEXT,
  ms INTEGER
);
CREATE INDEX IF NOT EXISTS cell_runs_by_cell ON cell_runs(row_id, column_id, id DESC);
CREATE INDEX IF NOT EXISTS cell_runs_by_column ON cell_runs(column_id);
CREATE TABLE IF NOT EXISTS column_runs (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  column_id TEXT NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  status TEXT NOT NULL,
  rows INTEGER NOT NULL,
  done INTEGER NOT NULL DEFAULT 0,
  credits REAL NOT NULL DEFAULT 0,
  started_at TEXT NOT NULL,
  finished_at TEXT
);
CREATE INDEX IF NOT EXISTS column_runs_by_table ON column_runs(table_id);
CREATE INDEX IF NOT EXISTS column_runs_by_column ON column_runs(column_id);
CREATE TABLE IF NOT EXISTS run_credits (
  run_id TEXT NOT NULL REFERENCES column_runs(id) ON DELETE CASCADE,
  provider TEXT NOT NULL,
  credits REAL NOT NULL,
  PRIMARY KEY (run_id, provider)
);
CREATE TABLE IF NOT EXISTS column_credits (
  column_id TEXT NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  provider TEXT NOT NULL,
  credits REAL NOT NULL,
  PRIMARY KEY (column_id, provider)
);
CREATE INDEX IF NOT EXISTS column_credits_by_table ON column_credits(table_id);
CREATE TABLE IF NOT EXISTS prompt_versions (
  column_id TEXT NOT NULL REFERENCES columns(id) ON DELETE CASCADE,
  version INTEGER NOT NULL,
  config TEXT NOT NULL,
  restored_from INTEGER,
  created_at TEXT NOT NULL,
  PRIMARY KEY (column_id, version)
);
CREATE TABLE IF NOT EXISTS views (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  config TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS views_by_table ON views(table_id);
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY,
  email TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  role TEXT NOT NULL,
  password TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS sessions (
  token_hash TEXT PRIMARY KEY,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  expires_at INTEGER NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_by_user ON sessions(user_id);
CREATE TABLE IF NOT EXISTS table_shares (
  table_id TEXT PRIMARY KEY REFERENCES tables(id) ON DELETE CASCADE,
  owner_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS table_share_people (
  table_id TEXT NOT NULL REFERENCES table_shares(table_id) ON DELETE CASCADE,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  level TEXT NOT NULL,
  PRIMARY KEY (table_id, user_id)
);
CREATE TABLE IF NOT EXISTS audit_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  at INTEGER NOT NULL,
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  target TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS user_scim (
  user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  external_id TEXT NOT NULL DEFAULT '',
  active INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE IF NOT EXISTS user_identities (
  issuer TEXT NOT NULL,
  subject TEXT NOT NULL,
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  PRIMARY KEY (issuer, subject)
);
CREATE TABLE IF NOT EXISTS automations (
  id TEXT PRIMARY KEY,
  table_id TEXT NOT NULL REFERENCES tables(id) ON DELETE CASCADE,
  name TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  cond TEXT NOT NULL,
  action TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS automations_by_table ON automations(table_id, created_at);
CREATE TABLE IF NOT EXISTS automation_rows (
  automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
  row_id TEXT NOT NULL REFERENCES rows(id) ON DELETE CASCADE,
  at INTEGER NOT NULL,
  PRIMARY KEY (automation_id, row_id)
);
CREATE INDEX IF NOT EXISTS automation_rows_by_row ON automation_rows(row_id);
CREATE TABLE IF NOT EXISTS agent_tasks (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  instruction TEXT NOT NULL,
  schedule TEXT NOT NULL,
  allowed TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at TEXT NOT NULL,
  next_run_at INTEGER NOT NULL DEFAULT 0,
  last_run_at INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS agent_task_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  task_id TEXT NOT NULL REFERENCES agent_tasks(id) ON DELETE CASCADE,
  started_at INTEGER NOT NULL,
  finished_at INTEGER NOT NULL,
  status TEXT NOT NULL,
  summary TEXT NOT NULL,
  log TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS agent_task_runs_by_task ON agent_task_runs(task_id, id);
CREATE TABLE IF NOT EXISTS automation_runs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  automation_id TEXT NOT NULL REFERENCES automations(id) ON DELETE CASCADE,
  at INTEGER NOT NULL,
  rows INTEGER NOT NULL,
  status TEXT NOT NULL,
  detail TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS automation_runs_by_automation ON automation_runs(automation_id, id DESC);
`

// querier is what both a database and a transaction can do.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Store is the database. The database has one connection, so statements from different
// goroutines run one at a time, as they did on Node's single thread. Inside Tx, use the Store it
// hands you: it runs on the transaction, and a nested Tx joins it.
type Store struct {
	DB    *sql.DB
	q     querier
	inTx  bool
	stmts *stmtCache
}

// stmtCache keeps prepared statements, so a statement run thousands of times (saving a cell) is
// parsed once rather than each time.
type stmtCache struct {
	mu sync.Mutex
	m  map[string]*sql.Stmt
}

// maxStmts caps the cache; past it, statements run unprepared.
const maxStmts = 256

// get returns the statement, preparing it first unless inTx: the store has one connection, which an
// open transaction holds, so preparing on the database then would wait forever.
func (c *stmtCache) get(db *sql.DB, query string, inTx bool) *sql.Stmt {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	st, ok := c.m[query]
	full := len(c.m) >= maxStmts
	c.mu.Unlock()
	if ok {
		return st
	}
	if inTx || full {
		return nil
	}
	// Prepared without the lock held: preparing waits for the connection, and whoever holds it may
	// need this cache meanwhile.
	st, err := db.PrepareContext(bg, query)
	if err != nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.m[query]; ok {
		_ = st.Close()
		return prev
	}
	c.m[query] = st
	return st
}

// Open opens (and creates) the database at path; ":memory:" for a throwaway one.
func Open(path string) (*Store, error) {
	dsn := "file::memory:"
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		dsn = "file:" + filepath.ToSlash(path)
	}
	// WAL with synchronous=NORMAL: commits don't wait on the disk, and the database can't be
	// corrupted; only a power cut (not a crash) can lose the last few commits.
	db, err := sql.Open("sqlite", dsn+"?_busy_timeout=5000&_foreign_keys=1&_journal_mode=WAL&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, err
	}
	// One connection: an in-memory database lives on it, and per-connection pragmas stay set.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	s := &Store{DB: db, q: db, stmts: &stmtCache{m: map[string]*sql.Stmt{}}}
	// Prepared now, so they are ready inside transactions too (see stmtCache.get).
	for _, q := range []string{setCellSQL, logRunSQL, trimRunsSQL} {
		s.stmts.get(db, q, false)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.DB.Close() }

var bg = context.Background()

// Tx runs fn in a transaction, committed when fn returns nil. Inside a Tx it just calls fn.
func (s *Store) Tx(fn func(tx *Store) error) error {
	if s.inTx {
		return fn(s)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	if err := fn(&Store{DB: s.DB, q: tx, inTx: true, stmts: s.stmts}); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Store) exec(query string, args ...any) (sql.Result, error) {
	st := s.stmts.get(s.DB, query, s.inTx)
	if st == nil {
		return s.q.ExecContext(bg, query, args...)
	}
	if tx, ok := s.q.(*sql.Tx); ok {
		return tx.StmtContext(bg, st).ExecContext(bg, args...)
	}
	return st.ExecContext(bg, args...)
}

// Exec runs a statement (for tests and one-off maintenance).
func (s *Store) Exec(query string, args ...any) error {
	_, err := s.exec(query, args...)
	return err
}

// Count runs a query returning one number (for tests).
func (s *Store) Count(query string, args ...any) int {
	var n int
	_ = s.q.QueryRowContext(bg, query, args...).Scan(&n)
	return n
}

func nowISO() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000Z") }

// NowISO is the current time as JavaScript's toISOString writes it.
func NowISO() string { return nowISO() }

// NowISOAt is t as JavaScript's toISOString writes it.
func NowISOAt(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func nullStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func strp(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	return &ns.String
}

// ------------------------------------------------------------ tables

// ListTables lists tables, newest first, with their row counts.
func (s *Store) ListTables() ([]core.Table, error) {
	rows, err := s.q.QueryContext(bg, `SELECT t.id, t.name, t.created_at, (SELECT COUNT(*) FROM rows r WHERE r.table_id = t.id) AS row_count
		FROM tables t ORDER BY t.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.Table{}
	for rows.Next() {
		var t core.Table
		var n int
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &n); err != nil {
			return nil, err
		}
		t.RowCount = &n
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetTable returns a table, or nil.
func (s *Store) GetTable(id string) (*core.Table, error) {
	var t core.Table
	err := s.q.QueryRowContext(bg, "SELECT id, name, created_at FROM tables WHERE id = ?", id).Scan(&t.ID, &t.Name, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// CreateTable makes an empty table.
func (s *Store) CreateTable(name string) (core.Table, error) {
	name = core.ClipName(name)
	t := core.Table{ID: NewID("tbl"), Name: name, CreatedAt: nowISO()}
	_, err := s.exec("INSERT INTO tables (id, name, created_at) VALUES (?, ?, ?)", t.ID, t.Name, t.CreatedAt)
	return t, err
}

// RenameTable renames a table.
func (s *Store) RenameTable(id, name string) error {
	name = core.ClipName(name)
	_, err := s.exec("UPDATE tables SET name = ? WHERE id = ?", name, id)
	return err
}

// DeleteTable deletes a table, everything in it, and its per-table settings (saved CRM mappings, where it was last exported).
func (s *Store) DeleteTable(id string) error {
	return s.Tx(func(tx *Store) error {
		if _, err := tx.exec("DELETE FROM tables WHERE id = ?", id); err != nil {
			return err
		}
		// The table's own settings: one placeholder per key, so a new key can't go unbound.
		keys := []any{"pg_export:" + id, "bq_export:" + id, "sf_export:" + id, "audience:" + id, "sheets_export:" + id, "crm_sync:" + id, "send:" + id, "crm_fields:" + id, "wh_refresh:" + id, "dbx_export:" + id}
		args := append([]any{"crm_mapping:" + id + ":%", "crm_writeback:" + id + ":%"}, keys...)
		_, err := tx.exec("DELETE FROM settings WHERE key LIKE ? OR key LIKE ? OR key IN (?"+strings.Repeat(", ?", len(keys)-1)+")", args...)
		return err
	})
}

// ------------------------------------------------------------ columns

func scanColumns(rows *sql.Rows) ([]core.Column, error) {
	defer rows.Close()
	out := []core.Column{}
	for rows.Next() {
		var c core.Column
		var cfg string
		if err := rows.Scan(&c.ID, &c.TableID, &c.Name, &c.Type, &cfg, &c.Position); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &c.Config); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

const columnFields = "id, table_id, name, type, config, position"

// ListColumns lists a table's columns in order.
func (s *Store) ListColumns(tableID string) ([]core.Column, error) {
	rows, err := s.q.QueryContext(bg, "SELECT "+columnFields+" FROM columns WHERE table_id = ? ORDER BY position", tableID)
	if err != nil {
		return nil, err
	}
	return scanColumns(rows)
}

// GetColumn returns a column, or nil.
func (s *Store) GetColumn(id string) (*core.Column, error) {
	rows, err := s.q.QueryContext(bg, "SELECT "+columnFields+" FROM columns WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	cs, err := scanColumns(rows)
	if err != nil || len(cs) == 0 {
		return nil, err
	}
	return &cs[0], nil
}

// AddColumn adds a column at the end of a table.
func (s *Store) AddColumn(tableID, name string, config core.ColumnConfig) (core.Column, error) {
	name = core.ClipName(name)
	var max int
	if err := s.q.QueryRowContext(bg, "SELECT COALESCE(MAX(position), -1) FROM columns WHERE table_id = ?", tableID).Scan(&max); err != nil {
		return core.Column{}, err
	}
	cfg, err := json.Marshal(config)
	if err != nil {
		return core.Column{}, err
	}
	c := core.Column{ID: NewID("col"), TableID: tableID, Name: name, Type: config.Type, Config: config, Position: max + 1}
	_, err = s.exec("INSERT INTO columns (id, table_id, name, type, config, position) VALUES (?, ?, ?, ?, ?, ?)",
		c.ID, tableID, name, c.Type, string(cfg), c.Position)
	if err != nil {
		return c, err
	}
	_, err = s.RecordPrompt(c.ID, config, 0)
	return c, err
}

// UpdateColumn renames a column and/or replaces its config (nil leaves either alone).
func (s *Store) UpdateColumn(id string, name *string, config *core.ColumnConfig) error {
	if name != nil {
		clipped := core.ClipName(*name)
		name = &clipped
		if _, err := s.exec("UPDATE columns SET name = ? WHERE id = ?", *name, id); err != nil {
			return err
		}
	}
	if config != nil {
		cfg, err := json.Marshal(*config)
		if err != nil {
			return err
		}
		if _, err := s.exec("UPDATE columns SET config = ?, type = ? WHERE id = ?", string(cfg), config.Type, id); err != nil {
			return err
		}
		if _, err := s.RecordPrompt(id, *config, 0); err != nil {
			return err
		}
	}
	return nil
}

// DeleteColumn deletes a column and its cells.
func (s *Store) DeleteColumn(tableID, id string) error {
	return s.Tx(func(tx *Store) error {
		if _, err := tx.exec("DELETE FROM columns WHERE id = ?", id); err != nil {
			return err
		}
		_, err := tx.exec("UPDATE rows SET cells = json_remove(cells, ?) WHERE table_id = ?", `$."`+id+`"`, tableID)
		return err
	})
}

// ------------------------------------------------------------ rows

func scanRows(rows *sql.Rows) ([]core.Row, error) {
	defer rows.Close()
	out := []core.Row{}
	for rows.Next() {
		var r core.Row
		var cells string
		if err := rows.Scan(&r.ID, &r.TableID, &r.Position, &cells); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cells), &r.Cells); err != nil {
			return nil, err
		}
		if r.Cells == nil {
			r.Cells = map[string]core.Cell{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListRows lists a table's rows in order.
func (s *Store) ListRows(tableID string) ([]core.Row, error) {
	rows, err := s.q.QueryContext(bg, "SELECT id, table_id, position, cells FROM rows WHERE table_id = ? ORDER BY position", tableID)
	if err != nil {
		return nil, err
	}
	return scanRows(rows)
}

// GetRow returns a row, or nil.
func (s *Store) GetRow(id string) (*core.Row, error) {
	rows, err := s.q.QueryContext(bg, "SELECT id, table_id, position, cells FROM rows WHERE id = ?", id)
	if err != nil {
		return nil, err
	}
	rs, err := scanRows(rows)
	if err != nil || len(rs) == 0 {
		return nil, err
	}
	return &rs[0], nil
}

// AddRows appends rows to a table.
func (s *Store) AddRows(tableID string, cellsList []map[string]core.Cell) ([]core.Row, error) {
	var out []core.Row
	err := s.Tx(func(tx *Store) error {
		var pos int
		if err := tx.q.QueryRowContext(bg, "SELECT COALESCE(MAX(position), -1) FROM rows WHERE table_id = ?", tableID).Scan(&pos); err != nil {
			return err
		}
		out = make([]core.Row, 0, len(cellsList))
		for _, cells := range cellsList {
			if cells == nil {
				cells = map[string]core.Cell{}
			}
			pos++
			r := core.Row{ID: NewID("row"), TableID: tableID, Position: pos, Cells: cells}
			b, err := json.Marshal(cells)
			if err != nil {
				return err
			}
			if _, err := tx.exec("INSERT INTO rows (id, table_id, position, cells) VALUES (?, ?, ?, ?)", r.ID, tableID, pos, string(b)); err != nil {
				return err
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// DeleteRows deletes rows of a table.
func (s *Store) DeleteRows(tableID string, ids []string) error {
	return s.Tx(func(tx *Store) error {
		for _, id := range ids {
			if _, err := tx.exec("DELETE FROM rows WHERE id = ? AND table_id = ?", id, tableID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetCell replaces one cell in place.
func (s *Store) SetCell(rowID, columnID string, cell core.Cell) error {
	b, err := json.Marshal(cell)
	if err != nil {
		return err
	}
	_, err = s.exec(setCellSQL, `$."`+columnID+`"`, string(b), rowID)
	return err
}

// ResetStuckCells puts queued and running cells back to idle: after a restart nothing is running.
func (s *Store) ResetStuckCells() (int, error) {
	rows, err := s.q.QueryContext(bg, `SELECT id, cells FROM rows WHERE cells LIKE '%"status":"queued"%' OR cells LIKE '%"status":"running"%'`)
	if err != nil {
		return 0, err
	}
	type stuck struct{ id, cells string }
	var found []stuck
	for rows.Next() {
		var r stuck
		if err := rows.Scan(&r.id, &r.cells); err != nil {
			rows.Close()
			return 0, err
		}
		found = append(found, r)
	}
	rows.Close()
	err = s.Tx(func(tx *Store) error {
		for _, r := range found {
			var cells map[string]core.Cell
			if err := json.Unmarshal([]byte(r.cells), &cells); err != nil {
				return err
			}
			for k, c := range cells {
				if c.Status == "queued" || c.Status == "running" {
					c.Status = "idle"
					cells[k] = c
				}
			}
			b, _ := json.Marshal(cells)
			if _, err := tx.exec("UPDATE rows SET cells = ? WHERE id = ?", string(b), r.id); err != nil {
				return err
			}
		}
		return nil
	})
	return len(found), err
}

// ------------------------------------------------------------ scheduled re-runs

// Scheduled is a column with a refresh schedule and when it last ran (nil if never).
type Scheduled struct {
	core.Column
	LastAt *int64
}

// ListScheduled lists every column with a refresh schedule.
func (s *Store) ListScheduled() ([]Scheduled, error) {
	rows, err := s.q.QueryContext(bg, `SELECT c.id, c.table_id, c.name, c.type, c.config, c.position, r.last_at
		FROM columns c LEFT JOIN column_refresh r ON r.column_id = c.id WHERE json_extract(c.config, '$.refresh') IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Scheduled
	for rows.Next() {
		var c Scheduled
		var cfg string
		var last sql.NullInt64
		if err := rows.Scan(&c.ID, &c.TableID, &c.Name, &c.Type, &cfg, &c.Position, &last); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(cfg), &c.Config); err != nil {
			return nil, err
		}
		if last.Valid {
			c.LastAt = &last.Int64
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SetRefreshedAt records when a scheduled column last ran (ms).
func (s *Store) SetRefreshedAt(columnID string, at int64) error {
	_, err := s.exec("INSERT OR REPLACE INTO column_refresh (column_id, last_at) VALUES (?, ?)", columnID, at)
	return err
}

// ------------------------------------------------------------ signals

// NewSignal is a signal to record.
type NewSignal struct {
	TableID, ColumnID, RowID, Previous, Value, At string
}

// AddSignal records a fired signal and returns its id.
func (s *Store) AddSignal(sig NewSignal) (string, error) {
	id := NewID("sig")
	_, err := s.exec("INSERT INTO signals (id, table_id, column_id, row_id, previous, value, at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		id, sig.TableID, sig.ColumnID, sig.RowID, sig.Previous, sig.Value, sig.At)
	return id, err
}

// SetSignalDelivery records a signal's webhook outcome.
func (s *Store) SetSignalDelivery(id, delivery string) error {
	_, err := s.exec("UPDATE signals SET delivery = ? WHERE id = ?", delivery, id)
	return err
}

// SignalQuery picks signals: one by ID, a table's, or all (newest first, Limit 1..5000, default 100).
type SignalQuery struct {
	TableID, ID string
	Limit       int
}

// ListSignals lists signals newest first, with the names the feed shows.
func (s *Store) ListSignals(q SignalQuery) ([]core.SignalItem, error) {
	where, args := "", []any{}
	if q.ID != "" {
		where, args = "WHERE s.id = ?", []any{q.ID}
	} else if q.TableID != "" {
		where, args = "WHERE s.table_id = ?", []any{q.TableID}
	}
	limit := q.Limit
	if limit == 0 {
		limit = 100
	}
	limit = min(max(limit, 1), 5000)
	rows, err := s.q.QueryContext(bg, `SELECT s.id, s.table_id, s.column_id, s.row_id, s.previous, s.value, s.at, s.delivery, t.name, c.name, r.cells
		FROM signals s JOIN tables t ON t.id = s.table_id JOIN columns c ON c.id = s.column_id JOIN rows r ON r.id = s.row_id
		`+where+` ORDER BY s.at DESC, s.rowid DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	type item struct {
		core.SignalItem
		cells string
	}
	var items []item
	for rows.Next() {
		var it item
		var delivery sql.NullString
		if err := rows.Scan(&it.ID, &it.TableID, &it.ColumnID, &it.RowID, &it.Previous, &it.Value, &it.At, &delivery, &it.TableName, &it.ColumnName, &it.cells); err != nil {
			rows.Close()
			return nil, err
		}
		it.Delivery = strp(delivery)
		items = append(items, it)
	}
	rows.Close()
	// Labels come from each table's first text columns, read once per table.
	textCols := map[string][]core.Column{}
	out := make([]core.SignalItem, 0, len(items))
	for _, it := range items {
		cols, ok := textCols[it.TableID]
		if !ok {
			all, err := s.ListColumns(it.TableID)
			if err != nil {
				return nil, err
			}
			cols = all
			textCols[it.TableID] = cols
		}
		var cells map[string]core.Cell
		_ = json.Unmarshal([]byte(it.cells), &cells)
		it.RowLabel = RowLabel(cols, cells)
		out = append(out, it.SignalItem)
	}
	return out, nil
}

// RowLabel is a row's first two text values, e.g. "Ada Lovelace", for messages about the row.
func RowLabel(columns []core.Column, cells map[string]core.Cell) string {
	var parts []string
	n := 0
	for _, c := range columns {
		if c.Type != "text" {
			continue
		}
		if n++; n > 2 {
			break
		}
		if cell, ok := cells[c.ID]; ok && cell.Value != nil {
			if v := strings.TrimSpace(*cell.Value); v != "" {
				parts = append(parts, v)
			}
		}
	}
	label := []rune(strings.Join(parts, " "))
	if len(label) > 80 {
		label = label[:80]
	}
	if len(label) == 0 {
		return "Untitled row"
	}
	return string(label)
}

// ------------------------------------------------------------ CRM pushes

// CrmLinks maps row id to the CRM record it was last pushed to.
func (s *Store) CrmLinks(tableID, crm, object string) (map[string]string, error) {
	rows, err := s.q.QueryContext(bg, "SELECT l.row_id, l.remote_id FROM crm_links l JOIN rows r ON r.id = l.row_id WHERE r.table_id = ? AND l.crm = ? AND l.object = ?",
		tableID, crm, object)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var row, remote string
		if err := rows.Scan(&row, &remote); err != nil {
			return nil, err
		}
		out[row] = remote
	}
	return out, rows.Err()
}

// CrmLink is a row and the CRM record it was pushed to.
type CrmLink struct{ RowID, RemoteID string }

// SetCrmLinks remembers which record each row was pushed to. Rows deleted mid-push are skipped.
func (s *Store) SetCrmLinks(crm, object string, links []CrmLink) error {
	at := nowISO()
	return s.Tx(func(tx *Store) error {
		for _, l := range links {
			if _, err := tx.exec("INSERT OR REPLACE INTO crm_links (row_id, crm, object, remote_id, pushed_at) SELECT ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM rows WHERE id = ?)",
				l.RowID, crm, object, l.RemoteID, at, l.RowID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SavePush saves (or updates) a push summary.
func (s *Store) SavePush(p core.CrmPushSummary) error {
	if p.Problems == nil {
		p.Problems = []core.PushProblem{}
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.exec("INSERT INTO crm_pushes (id, table_id, started_at, summary) VALUES (?, ?, ?, ?) ON CONFLICT(id) DO UPDATE SET summary = excluded.summary",
		p.ID, p.TableID, p.StartedAt, string(b))
	return err
}

func (s *Store) pushes(query string, args ...any) ([]core.CrmPushSummary, error) {
	rows, err := s.q.QueryContext(bg, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.CrmPushSummary
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var p core.CrmPushSummary
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// GetPush returns a push summary, or nil.
func (s *Store) GetPush(id string) (*core.CrmPushSummary, error) {
	ps, err := s.pushes("SELECT summary FROM crm_pushes WHERE id = ?", id)
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	return &ps[0], nil
}

// LastPush returns a table's latest push to a CRM object, or nil.
func (s *Store) LastPush(tableID, crm, object string) (*core.CrmPushSummary, error) {
	ps, err := s.pushes("SELECT summary FROM crm_pushes WHERE table_id = ? ORDER BY started_at DESC, rowid DESC LIMIT 50", tableID)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if p.CRM == crm && p.Object == object {
			return &p, nil
		}
	}
	return nil, nil
}

// FailRunningPushes marks pushes cut off by a restart as failed.
func (s *Store) FailRunningPushes() (int, error) {
	ps, err := s.pushes("SELECT summary FROM crm_pushes")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, p := range ps {
		if p.Status != "running" {
			continue
		}
		p.Status, p.Error, p.FinishedAt = "failed", "Dust restarted during the push; run it again", nowISO()
		if err := s.SavePush(p); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ------------------------------------------------------------ cache + settings

// GetCached returns a cached provider result no older than maxAge.
func (s *Store) GetCached(key string, maxAge time.Duration) (core.ProviderResult, bool) {
	var raw string
	var at int64
	if err := s.q.QueryRowContext(bg, "SELECT result, created_at FROM provider_cache WHERE key = ?", key).Scan(&raw, &at); err != nil {
		return core.ProviderResult{}, false
	}
	if time.Now().UnixMilli()-at > maxAge.Milliseconds() {
		return core.ProviderResult{}, false
	}
	var r core.ProviderResult
	if json.Unmarshal([]byte(raw), &r) != nil {
		return core.ProviderResult{}, false
	}
	if r.Fields == nil {
		r.Fields = map[string]string{}
	}
	return r, true
}

// SetCached caches a provider result.
func (s *Store) SetCached(key string, r core.ProviderResult) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.exec("INSERT OR REPLACE INTO provider_cache (key, result, created_at) VALUES (?, ?, ?)", key, string(b), time.Now().UnixMilli())
	return err
}

// GetSetting returns a setting ("" when unset).
func (s *Store) GetSetting(key string) string {
	var v string
	_ = s.q.QueryRowContext(bg, "SELECT value FROM settings WHERE key = ?", key).Scan(&v)
	return v
}

// SetSetting saves a setting; an empty value deletes it.
func (s *Store) SetSetting(key, value string) error {
	if value == "" {
		_, err := s.exec("DELETE FROM settings WHERE key = ?", key)
		return err
	}
	_, err := s.exec("INSERT OR REPLACE INTO settings (key, value) VALUES (?, ?)", key, value)
	return err
}

// ------------------------------------------------------------ cell history

// LogCellRun keeps one run of a cell; only the last CellRunsKept per cell stay.
func (s *Store) LogCellRun(rowID, columnID string, r core.CellRun) error {
	var ms any
	if r.Ms != nil {
		ms = int64(*r.Ms + 0.5)
	}
	var credits any
	if r.Credits != nil {
		credits = *r.Credits
	}
	opt := func(v string) any {
		if v == "" {
			return nil
		}
		return v
	}
	if _, err := s.exec(logRunSQL,
		rowID, columnID, r.At, r.Kind, r.Status, nullStr(r.Value), opt(r.Provider), credits, opt(r.Error), ms); err != nil {
		return err
	}
	_, err := s.exec(trimRunsSQL,
		rowID, columnID, rowID, columnID, CellRunsKept)
	return err
}

// ListCellRuns returns a cell's kept runs, newest first.
func (s *Store) ListCellRuns(rowID, columnID string) ([]core.CellRun, error) {
	rows, err := s.q.QueryContext(bg, "SELECT at, kind, status, value, provider, credits, error, ms FROM cell_runs WHERE row_id = ? AND column_id = ? ORDER BY id DESC LIMIT ?",
		rowID, columnID, CellRunsKept)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []core.CellRun{}
	for rows.Next() {
		var r core.CellRun
		var value, provider, errText sql.NullString
		var credits sql.NullFloat64
		var ms sql.NullInt64
		if err := rows.Scan(&r.At, &r.Kind, &r.Status, &value, &provider, &credits, &errText, &ms); err != nil {
			return nil, err
		}
		r.Value, r.Provider, r.Error = strp(value), provider.String, errText.String
		if credits.Valid {
			r.Credits = &credits.Float64
		}
		if ms.Valid {
			f := float64(ms.Int64)
			r.Ms = &f
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// The statements a run executes for every row.
const (
	setCellSQL  = "UPDATE rows SET cells = json_set(cells, ?, json(?)) WHERE id = ?"
	logRunSQL   = "INSERT INTO cell_runs (row_id, column_id, at, kind, status, value, provider, credits, error, ms) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)"
	trimRunsSQL = "DELETE FROM cell_runs WHERE row_id = ? AND column_id = ? AND id <= (SELECT id FROM cell_runs WHERE row_id = ? AND column_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)"
)
