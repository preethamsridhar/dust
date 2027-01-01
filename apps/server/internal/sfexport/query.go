package sfexport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

type queryMeta struct {
	NumRows int `json:"numRows"`
	RowType []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	} `json:"rowType"`
	PartitionInfo []struct {
		RowCount int `json:"rowCount"`
	} `json:"partitionInfo"`
}

type queryResult struct {
	StatementHandle string      `json:"statementHandle"`
	Meta            *queryMeta  `json:"resultSetMetaData"`
	Data            [][]*string `json:"data"`
}

// Query runs one query as the connection's user and returns at most max rows; more is an error. It
// is compiled first as SELECT * FROM (query), which only a query can be and which runs nothing, so a
// statement that would change anything never runs.
func (c *Client) Query(ctx context.Context, sql string, max int) (pgexport.QueryResult, error) {
	sql = strings.TrimSpace(sql)
	for strings.HasSuffix(sql, ";") {
		sql = strings.TrimSpace(strings.TrimSuffix(sql, ";"))
	}
	if sql == "" {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("write a query, such as SELECT NAME, DOMAIN FROM SALES.ACCOUNTS")}
	}
	if !isQuery(sql) {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("that isn't a query: an import only reads, so use a SELECT")}
	}
	res, err := c.query(ctx, sql, max)
	if err != nil {
		return pgexport.QueryResult{}, c.explainQuery(err)
	}
	return res, nil
}

// checkFailed is the EXPLAIN that refused the query: what Snowflake said, and the query.
type checkFailed struct {
	err error
	sql string
}

func (e checkFailed) Error() string { return e.err.Error() }

func (c *Client) query(ctx context.Context, sql string, max int) (pgexport.QueryResult, error) {
	if _, err := c.statement(ctx, "EXPLAIN SELECT * FROM (\n"+sql+"\n)"); err != nil {
		return pgexport.QueryResult{}, checkFailed{err, sql}
	}
	first, err := c.statement(ctx, sql)
	if err != nil {
		return pgexport.QueryResult{}, err
	}
	meta := first.Meta
	if meta == nil || len(meta.RowType) == 0 {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("the query returned no columns: name the columns to import after SELECT")}
	}
	if meta.NumRows > max {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: fmt.Errorf("the query returned more than %d rows: add a LIMIT or a WHERE", max)}
	}
	var res pgexport.QueryResult
	for _, col := range meta.RowType {
		res.Columns = append(res.Columns, col.Name)
	}
	add := func(data [][]*string) {
		for _, row := range data {
			out := make([]string, len(res.Columns))
			for i := range out {
				if i < len(row) && row[i] != nil {
					out[i] = text(*row[i], meta.RowType[i].Type)
				}
			}
			res.Rows = append(res.Rows, out)
		}
	}
	add(first.Data)
	for n := 1; n < len(meta.PartitionInfo); n++ {
		var part queryResult
		_, _, err := c.retrying(ctx, func(int) (int, *resultSet, error) {
			raw, status, err := c.raw(ctx, "/api/v2/statements/"+url.PathEscape(first.StatementHandle)+"?partition="+strconv.Itoa(n))
			if err != nil {
				return status, nil, err
			}
			return status, &resultSet{}, json.Unmarshal(raw, &part)
		})
		if err != nil {
			return pgexport.QueryResult{}, err
		}
		add(part.Data)
	}
	return res, nil
}

// statement runs one statement with a 60-second limit, waiting while it runs, and reads its first
// result set with its metadata.
func (c *Client) statement(ctx context.Context, sql string) (*queryResult, error) {
	body := map[string]any{"statement": sql, "timeout": int(pgexport.QueryTimeout.Seconds()), "database": c.Conn.Database}
	if c.Conn.Warehouse != "" {
		body["warehouse"] = c.Conn.Warehouse
	}
	if c.Conn.Role != "" {
		body["role"] = c.Conn.Role
	}
	id := newRequestID()
	status, rs, err := c.retrying(ctx, func(attempt int) (int, *resultSet, error) {
		path := "/api/v2/statements?requestId=" + id
		if attempt > 0 {
			path += "&retry=true"
		}
		return c.request(ctx, "POST", path, body)
	})
	if err != nil {
		return nil, err
	}
	handle := rs.StatementHandle
	if status != 200 {
		if _, err := c.wait(ctx, handle); err != nil {
			return nil, err
		}
	}
	// The result set again, with its metadata (request reads only what an export needs).
	var out queryResult
	_, _, err = c.retrying(ctx, func(int) (int, *resultSet, error) {
		raw, status, err := c.raw(ctx, "/api/v2/statements/"+url.PathEscape(handle))
		if err != nil {
			return status, nil, err
		}
		return status, &resultSet{}, json.Unmarshal(raw, &out)
	})
	if err != nil {
		return nil, err
	}
	out.StatementHandle = handle
	return &out, nil
}

var (
	digits  = regexp.MustCompile(`^-?\d+$`)
	epoch   = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	epochTZ = regexp.MustCompile(`^(-?\d+(?:\.\d+)?) (\d+)$`)
)

// seconds turns "1700000000.123456789" into a time.
func seconds(s string) time.Time {
	whole, frac, _ := strings.Cut(s, ".")
	sec, _ := strconv.ParseInt(whole, 10, 64)
	frac = (frac + "000000000")[:9]
	nanos, _ := strconv.ParseInt(frac, 10, 64)
	if strings.HasPrefix(whole, "-") {
		nanos = -nanos
	}
	return time.Unix(sec, nanos)
}

// text is a value as a cell shows it. Dates and times that come as numbers since the epoch are
// written out (RFC 3339); anything already readable is kept.
func text(v, typ string) string {
	switch strings.ToLower(typ) {
	case "date":
		if digits.MatchString(v) {
			days, _ := strconv.Atoi(v)
			return time.Unix(0, 0).UTC().AddDate(0, 0, days).Format("2006-01-02")
		}
	case "time":
		if epoch.MatchString(v) {
			return seconds(v).UTC().Format("15:04:05")
		}
	case "timestamp_ntz", "timestamp_ltz":
		if epoch.MatchString(v) {
			return seconds(v).UTC().Format(time.RFC3339Nano)
		}
	case "timestamp_tz":
		if m := epochTZ.FindStringSubmatch(v); m != nil {
			offset, _ := strconv.Atoi(m[2])
			return seconds(m[1]).In(time.FixedZone("", (offset-1440)*60)).Format(time.RFC3339Nano)
		}
	}
	return v
}

// manyStatements is whether sql has a ; outside quotes.
func manyStatements(sql string) bool {
	var quote rune
	for _, r := range sql {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"':
			quote = r
		case r == ';':
			return true
		}
	}
	return false
}

// explainQuery is explain for an import: a query Snowflake won't compile is a BadQuery, said in
// terms of what to change.
func (c *Client) explainQuery(err error) error {
	var bad pgexport.BadQuery
	if errors.As(err, &bad) {
		return err
	}
	var check checkFailed
	if errors.As(err, &check) {
		var e *apiErr
		if errors.As(check.err, &e) && e.status == 422 {
			switch {
			case manyStatements(check.sql):
				return pgexport.BadQuery{Err: errors.New("an import runs one statement: remove everything after the first ;")}
			}
			return pgexport.BadQuery{Err: fmt.Errorf("Snowflake: %s", e.msg)}
		}
		err = check.err
	}
	return c.explain(err)
}

var queryStart = regexp.MustCompile(`(?i)^(select|with)\b`)

// isQuery is whether sql starts, after comments and opening parentheses, with SELECT or WITH: a
// check before anything is sent (Snowflake then compiles it as a subquery to be sure).
func isQuery(sql string) bool {
	s := sql
	for {
		s = strings.TrimLeft(s, " \t\r\n(")
		switch {
		case strings.HasPrefix(s, "--") || strings.HasPrefix(s, "//"):
			_, rest, ok := strings.Cut(s, "\n")
			if !ok {
				return false
			}
			s = rest
		case strings.HasPrefix(s, "/*"):
			_, rest, ok := strings.Cut(s[2:], "*/")
			if !ok {
				return false
			}
			s = rest
		default:
			return queryStart.MatchString(s)
		}
	}
}
