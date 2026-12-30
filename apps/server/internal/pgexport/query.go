package pgexport

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

// QueryTimeout is how long an import's query may run.
const QueryTimeout = 60 * time.Second

// QueryResult is what a query read: its column names and each row's values as Postgres prints
// them (NULL is "").
type QueryResult struct {
	Columns []string
	Rows    [][]string
}

// Query runs one SELECT in a read-only transaction and returns at most max rows; more is an error,
// so an import never silently drops rows.
func Query(ctx context.Context, url, sql string, max int) (QueryResult, error) {
	sql = strings.TrimSpace(sql)
	for strings.HasSuffix(sql, ";") {
		sql = strings.TrimSpace(strings.TrimSuffix(sql, ";"))
	}
	if sql == "" {
		return QueryResult{}, BadQuery{errors.New("write a query, such as SELECT name, domain FROM accounts")}
	}
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return QueryResult{}, errors.New("the Postgres connection URL is not valid: it looks like postgres://user:password@host:5432/database")
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return QueryResult{}, Explain(err, url)
	}
	defer conn.Close(context.Background())
	res, err := query(ctx, conn, sql, max)
	if err != nil {
		return QueryResult{}, explainQuery(err, url)
	}
	return res, nil
}

func query(ctx context.Context, conn *pgx.Conn, sql string, max int) (QueryResult, error) {
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return QueryResult{}, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(ctx, fmt.Sprintf("SET LOCAL statement_timeout = %d", QueryTimeout.Milliseconds())); err != nil {
		return QueryResult{}, err
	}
	// Text results are exactly what Postgres prints for every type, and the extended protocol
	// this uses refuses more than one statement.
	rows, err := tx.Query(ctx, sql, pgx.QueryResultFormats{pgx.TextFormatCode})
	if err != nil {
		return QueryResult{}, err
	}
	defer rows.Close()
	var res QueryResult
	fields := rows.FieldDescriptions()
	for _, f := range fields {
		name := f.Name
		if name == "?column?" { // Postgres's name for an expression with no AS
			name = ""
		}
		res.Columns = append(res.Columns, name)
	}
	for rows.Next() {
		if len(res.Rows) == max {
			return QueryResult{}, BadQuery{fmt.Errorf("the query returned more than %d rows: add a LIMIT or a WHERE", max)}
		}
		raw := rows.RawValues()
		row := make([]string, len(raw))
		for i, v := range raw {
			row[i] = string(v)
			// Postgres prints booleans as t and f.
			if fields[i].DataTypeOID == pgtype.BoolOID {
				row[i] = map[string]string{"t": "true", "f": "false"}[row[i]]
			}
		}
		res.Rows = append(res.Rows, row)
	}
	// Postgres's own refusals (a write in this read-only transaction) come first: a statement that
	// isn't a query has no columns either.
	if err := rows.Err(); err != nil {
		return QueryResult{}, err
	}
	if len(fields) == 0 {
		return QueryResult{}, BadQuery{errors.New("the query returned no columns: name the columns to import after SELECT")}
	}
	return res, nil
}

// BadQuery is a query to fix, as opposed to a connection that failed.
type BadQuery struct{ Err error }

func (e BadQuery) Error() string { return e.Err.Error() }
func (e BadQuery) Unwrap() error { return e.Err }

// explainQuery adds what an import's own refusals mean to Explain; Postgres refusing the query is
// a BadQuery.
func explainQuery(err error, url string) error {
	var bad BadQuery
	if errors.As(err, &bad) {
		return err
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return Explain(err, url)
	}
	switch {
	case pg.Code == "25006":
		err = errors.New("the query tried to change data: an import only reads, so use a SELECT")
	case pg.Code == "57014":
		err = fmt.Errorf("the query took longer than %d seconds: narrow it with a WHERE or a LIMIT", int(QueryTimeout.Seconds()))
	case strings.Contains(pg.Message, "multiple commands"):
		err = errors.New("an import runs one statement: remove everything after the first ;")
	default:
		err = Explain(err, url)
	}
	return BadQuery{err}
}
