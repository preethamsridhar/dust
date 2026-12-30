// Package pgexport mirrors a Dust table into a Postgres table: one text column per Dust column,
// keyed by Dust's row id. Exporting again updates changed rows, adds new rows and columns, and
// deletes rows no longer in Dust, all in one transaction. Columns added on the Postgres side, and
// columns since deleted in Dust, are left alone.
package pgexport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Dust's own columns in every exported table.
const (
	RowIDColumn      = "dust_row_id"
	ExportedAtColumn = "dust_exported_at"
	maxName          = 63 // Postgres's identifier limit
)

// Target is where a table goes. Schema "" is public.
type Target struct {
	Schema string `json:"schema,omitempty"`
	Table  string `json:"table"`
}

// Row is one row: its Dust id and a value per column (nil is NULL).
type Row struct {
	ID     string
	Values []*string
}

// Result is what an export did.
type Result struct {
	// Name is schema.table.
	Name     string   `json:"name"`
	Rows     int      `json:"rows"`
	Inserted int      `json:"inserted"`
	Updated  int      `json:"updated"`
	Deleted  int      `json:"deleted"`
	Columns  []string `json:"columns"`
	// Added are the columns this export added to a table that already existed.
	Added []string `json:"added,omitempty"`
	Ms    float64  `json:"ms"`
}

var validName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// CheckName checks a table or schema name someone typed.
func CheckName(kind, name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%s name must be lowercase letters, digits and _, starting with a letter or _ (63 characters at most)", kind)
	}
	return nil
}

var notWord = regexp.MustCompile(`[^a-z0-9]+`)

// snake is s in lowercase snake case, ASCII letters and digits only.
func snake(s string) string {
	return strings.Trim(notWord.ReplaceAllString(strings.ToLower(s), "_"), "_")
}

func cut(s string, n int) string {
	if len(s) > n {
		return strings.TrimRight(s[:n], "_")
	}
	return s
}

// TableName is the default Postgres name for a Dust table.
func TableName(name string) string {
	n := snake(name)
	if n == "" {
		return "dust_table"
	}
	if n[0] >= '0' && n[0] <= '9' {
		n = "t_" + n
	}
	return cut(n, maxName)
}

// Column is a Dust column to export: Key is its id, which never changes, and Name its name.
type Column struct{ Key, Name string }

// ColumnNames turns Dust column names into Postgres ones: snake case, unique, and never one of
// Dust's own columns (a clash gets _2, _3…). Clashes are settled in key order, not table order,
// so moving columns around never sends a value to another Postgres column on the next export.
func ColumnNames(cols []Column) []string {
	taken := map[string]bool{RowIDColumn: true, ExportedAtColumn: true}
	out := make([]string, len(cols))
	order := make([]int, len(cols))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return cols[order[a]].Key < cols[order[b]].Key })
	for _, i := range order {
		name := cols[i].Name
		base := snake(name)
		if base == "" {
			base = "column"
		}
		if base[0] >= '0' && base[0] <= '9' {
			base = "c_" + base
		}
		base = cut(base, maxName)
		n := base
		for k := 2; taken[n]; k++ {
			suffix := "_" + strconv.Itoa(k)
			n = cut(base, maxName-len(suffix)) + suffix
		}
		taken[n] = true
		out[i] = n
	}
	return out
}

func quote(parts ...string) string { return pgx.Identifier(parts).Sanitize() }

// Explain turns a Postgres or network error into something to act on, never including the
// connection's password.
func Explain(err error, url string) error {
	if err == nil {
		return nil
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "28P01", "28000":
			return errors.New("Postgres refused the user name or password")
		case "3D000":
			return fmt.Errorf("Postgres has no such database: %s", pg.Message)
		case "42501":
			return fmt.Errorf("the Postgres user isn't allowed to do this: %s", pg.Message)
		}
		return fmt.Errorf("Postgres: %s", pg.Message)
	}
	var connect *pgconn.ConnectError
	var netErr net.Error
	if errors.As(err, &connect) || errors.As(err, &netErr) {
		if cfg, perr := pgx.ParseConfig(url); perr == nil {
			return fmt.Errorf("can't reach Postgres at %s: check the host, the port and that it accepts connections from here", net.JoinHostPort(cfg.Host, strconv.Itoa(int(cfg.Port))))
		}
		return errors.New("can't reach Postgres: check the host, the port and that it accepts connections from here")
	}
	return errors.New(scrub(err.Error(), url))
}

var passwordField = regexp.MustCompile(`password=\S+`)

// scrub takes the connection's password out of a message: wherever it stands alone, so a short
// password never cuts letters out of other words.
func scrub(msg, url string) string {
	msg = passwordField.ReplaceAllString(msg, "password=***")
	cfg, err := pgx.ParseConfig(url)
	if err != nil || cfg.Password == "" {
		return msg
	}
	alnum := func(s string, i int) bool {
		if i < 0 || i >= len(s) {
			return false
		}
		c := s[i]
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	pw := cfg.Password
	var b strings.Builder
	for {
		i := strings.Index(msg, pw)
		if i < 0 {
			break
		}
		end := i + len(pw)
		if alnum(msg, i-1) && alnum(pw, 0) || alnum(msg, end) && alnum(pw, len(pw)-1) {
			b.WriteString(msg[:i+1]) // part of a longer word: keep it
			msg = msg[i+1:]
			continue
		}
		b.WriteString(msg[:i] + "***")
		msg = msg[end:]
	}
	return b.String() + msg
}

// Export writes rows into target, creating or updating the table. header names the columns in
// the order of each row's values.
func Export(ctx context.Context, url string, target Target, header []Column, rows []Row) (Result, error) {
	start := time.Now()
	if target.Schema == "" {
		target.Schema = "public"
	}
	if err := CheckName("schema", target.Schema); err != nil {
		return Result{}, err
	}
	if err := CheckName("table", target.Table); err != nil {
		return Result{}, err
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return Result{}, errors.New("the Postgres connection URL is not valid: it looks like postgres://user:password@host:5432/database")
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return Result{}, Explain(err, url)
	}
	defer conn.Close(context.Background())
	res, err := export(ctx, conn, target, ColumnNames(header), rows)
	if err != nil {
		return Result{}, Explain(err, url)
	}
	res.Ms = float64(time.Since(start).Microseconds()) / 1000
	return res, nil
}

// errNotOurs is a table in the way that Dust didn't make.
type errNotOurs struct{ name string }

func (e errNotOurs) Error() string {
	return e.name + " already exists and wasn't made by Dust (it has no " + RowIDColumn + " column): pick another table name"
}

func export(ctx context.Context, conn *pgx.Conn, target Target, columns []string, rows []Row) (Result, error) {
	name := target.Schema + "." + target.Table
	table := quote(target.Schema, target.Table)
	res := Result{Name: name, Rows: len(rows), Columns: columns}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if target.Schema != "public" {
		if _, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+quote(target.Schema)); err != nil {
			return res, err
		}
	}
	existing := map[string]bool{}
	found, err := tx.Query(ctx, "SELECT column_name FROM information_schema.columns WHERE table_schema = $1 AND table_name = $2", target.Schema, target.Table)
	if err != nil {
		return res, err
	}
	for found.Next() {
		var c string
		if err := found.Scan(&c); err != nil {
			found.Close()
			return res, err
		}
		existing[c] = true
	}
	found.Close()
	if err := found.Err(); err != nil {
		return res, err
	}

	if len(existing) == 0 {
		var defs strings.Builder
		defs.WriteString(quote(RowIDColumn) + " text PRIMARY KEY")
		for _, c := range columns {
			defs.WriteString(", " + quote(c) + " text")
		}
		defs.WriteString(", " + quote(ExportedAtColumn) + " timestamptz NOT NULL DEFAULT now()")
		if _, err := tx.Exec(ctx, "CREATE TABLE "+table+" ("+defs.String()+")"); err != nil {
			return res, err
		}
	} else {
		if !existing[RowIDColumn] {
			return res, errNotOurs{name}
		}
		if !existing[ExportedAtColumn] {
			if _, err := tx.Exec(ctx, "ALTER TABLE "+table+" ADD COLUMN "+quote(ExportedAtColumn)+" timestamptz NOT NULL DEFAULT now()"); err != nil {
				return res, err
			}
		}
		for _, c := range columns {
			if !existing[c] {
				if _, err := tx.Exec(ctx, "ALTER TABLE "+table+" ADD COLUMN "+quote(c)+" text"); err != nil {
					return res, err
				}
				res.Added = append(res.Added, c)
			}
		}
	}

	// Stage the rows with COPY, then merge them in with one statement each way.
	stageCols := append([]string{RowIDColumn}, columns...)
	var defs strings.Builder
	for i, c := range stageCols {
		if i > 0 {
			defs.WriteString(", ")
		}
		defs.WriteString(quote(c) + " text")
	}
	if _, err := tx.Exec(ctx, "CREATE TEMP TABLE dust_stage ("+defs.String()+") ON COMMIT DROP"); err != nil {
		return res, err
	}
	values := make([][]any, len(rows))
	for i, r := range rows {
		v := make([]any, len(stageCols))
		v[0] = r.ID
		for j := range columns {
			if j < len(r.Values) && r.Values[j] != nil {
				v[j+1] = *r.Values[j]
			}
		}
		values[i] = v
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"dust_stage"}, stageCols, pgx.CopyFromRows(values)); err != nil {
		return res, err
	}

	quoted := make([]string, len(stageCols))
	for i, c := range stageCols {
		quoted[i] = quote(c)
	}
	sets := make([]string, 0, len(columns)+1)
	for _, c := range columns {
		sets = append(sets, quote(c)+" = EXCLUDED."+quote(c))
	}
	sets = append(sets, quote(ExportedAtColumn)+" = EXCLUDED."+quote(ExportedAtColumn))
	list := strings.Join(quoted, ", ")
	upsert := "INSERT INTO " + table + " (" + list + ", " + quote(ExportedAtColumn) + ") SELECT " + list + ", now() FROM dust_stage" +
		" ON CONFLICT (" + quote(RowIDColumn) + ") DO UPDATE SET " + strings.Join(sets, ", ") + " RETURNING (xmax = 0)"
	merged, err := tx.Query(ctx, upsert)
	if err != nil {
		return res, err
	}
	for merged.Next() {
		var inserted bool
		if err := merged.Scan(&inserted); err != nil {
			merged.Close()
			return res, err
		}
		if inserted {
			res.Inserted++
		} else {
			res.Updated++
		}
	}
	merged.Close()
	if err := merged.Err(); err != nil {
		return res, err
	}
	gone, err := tx.Exec(ctx, "DELETE FROM "+table+" t WHERE NOT EXISTS (SELECT 1 FROM dust_stage s WHERE s."+quote(RowIDColumn)+" = t."+quote(RowIDColumn)+")")
	if err != nil {
		return res, err
	}
	res.Deleted = int(gone.RowsAffected())
	return res, tx.Commit(ctx)
}
