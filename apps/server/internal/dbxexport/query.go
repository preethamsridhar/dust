package dbxexport

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// Query runs one query on the warehouse and returns at most max rows; more is an error. It is
// compiled first as EXPLAIN SELECT * FROM (query), which only a query can be and which runs
// nothing, so a statement that would change anything never runs.
func (c *Client) Query(ctx context.Context, sql string, max int) (pgexport.QueryResult, error) {
	sql = strings.TrimSpace(sql)
	for strings.HasSuffix(sql, ";") {
		sql = strings.TrimSpace(strings.TrimSuffix(sql, ";"))
	}
	if sql == "" {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("write a query, such as SELECT name, domain FROM main.sales.accounts")}
	}
	if !isQuery(sql) {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("that isn't a query: an import only reads, so use a SELECT")}
	}
	if manyStatements(sql) {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("an import runs one statement: remove everything after the first ;")}
	}
	if _, err := c.run(ctx, "EXPLAIN SELECT * FROM (\n"+sql+"\n) AS dust_q", nil); err != nil {
		var e *apiErr
		if errors.As(err, &e) && e.status == 200 {
			// The statement ran and failed: the query is what to fix.
			return pgexport.QueryResult{}, pgexport.BadQuery{Err: fmt.Errorf("Databricks: %s", e.msg)}
		}
		return pgexport.QueryResult{}, c.explain(err)
	}
	res, err := c.query(ctx, sql, max)
	if err != nil {
		var bad pgexport.BadQuery
		if errors.As(err, &bad) {
			return res, err
		}
		return res, c.explain(err)
	}
	return res, nil
}

func (c *Client) query(ctx context.Context, sql string, max int) (pgexport.QueryResult, error) {
	first, err := c.runLimit(ctx, sql, nil, max+1)
	if err != nil {
		return pgexport.QueryResult{}, err
	}
	cols := first.columns()
	if len(cols) == 0 {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("the query returned no columns: name the columns to import after SELECT")}
	}
	if first.Manifest.TotalRows > max || first.Manifest.Truncated {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: fmt.Errorf("the query returned more than %d rows: add a LIMIT or a WHERE", max)}
	}
	res := pgexport.QueryResult{Columns: cols}
	add := func(data [][]*string) {
		for _, row := range data {
			out := make([]string, len(cols))
			for i := range out {
				if i < len(row) && row[i] != nil {
					out[i] = *row[i]
				}
			}
			res.Rows = append(res.Rows, out)
		}
	}
	add(first.Result.Data)
	next := first.Result.NextIndex
	for n := 0; next != nil && n < first.Manifest.TotalChunks; n++ {
		var ch chunk
		if err := c.send(ctx, "GET", "/api/2.0/sql/statements/"+url.PathEscape(first.StatementID)+"/result/chunks/"+strconv.Itoa(*next), nil, &ch); err != nil {
			return pgexport.QueryResult{}, err
		}
		add(ch.Data)
		next = ch.NextIndex
	}
	if len(res.Rows) > max {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: fmt.Errorf("the query returned more than %d rows: add a LIMIT or a WHERE", max)}
	}
	return res, nil
}

// manyStatements is whether sql has a ; outside quotes and comments.
func manyStatements(sql string) bool {
	var quote rune
	for _, r := range sql {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '\'' || r == '"' || r == '`':
			quote = r
		case r == ';':
			return true
		}
	}
	return false
}

var queryStart = regexp.MustCompile(`(?i)^(select|with|from|values)\b`)

// isQuery is whether sql starts, after comments and opening parentheses, with SELECT, WITH, FROM or
// VALUES: a check before anything is sent (Databricks then compiles it as a subquery to be sure).
func isQuery(sql string) bool {
	s := sql
	for {
		s = strings.TrimLeft(s, " \t\r\n(")
		switch {
		case strings.HasPrefix(s, "--"):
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
