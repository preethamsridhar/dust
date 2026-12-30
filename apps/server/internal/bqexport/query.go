package bqexport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// pageSize is how many rows one page of results asks for (BigQuery also caps a page at 10 MB).
const pageSize = 10_000

type bqField struct {
	Name   string    `json:"name"`
	Type   string    `json:"type"`
	Mode   string    `json:"mode"`
	Fields []bqField `json:"fields"`
}

type queryPage struct {
	Ref struct {
		JobID    string `json:"jobId"`
		Location string `json:"location"`
	} `json:"jobReference"`
	Complete bool `json:"jobComplete"`
	Schema   struct {
		Fields []bqField `json:"fields"`
	} `json:"schema"`
	TotalRows string `json:"totalRows"`
	PageToken string `json:"pageToken"`
	Rows      []struct {
		F []struct {
			V any `json:"v"`
		} `json:"f"`
	} `json:"rows"`
}

// Query runs one GoogleSQL SELECT in project ("" is the service account's) and returns at most max
// rows; more is an error. A dry run checks it is a SELECT first, so nothing else ever runs.
func (c *Client) Query(ctx context.Context, project, sql string, max int) (pgexport.QueryResult, error) {
	sql = strings.TrimSpace(sql)
	for strings.HasSuffix(sql, ";") {
		sql = strings.TrimSpace(strings.TrimSuffix(sql, ";"))
	}
	if sql == "" {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("write a query, such as SELECT name, domain FROM `dataset.accounts`")}
	}
	if project == "" {
		project = c.Key.ProjectID
	}
	if project == "" {
		return pgexport.QueryResult{}, errors.New("the service account key names no project")
	}
	res, err := c.query(ctx, project, sql, max)
	if err != nil {
		return pgexport.QueryResult{}, c.explainQuery(err)
	}
	return res, nil
}

func (c *Client) query(ctx context.Context, project, sql string, max int) (pgexport.QueryResult, error) {
	api := c.base() + "/bigquery/v2/projects/" + url.PathEscape(project)
	var dry struct {
		Statistics struct {
			Query struct {
				StatementType string `json:"statementType"`
			} `json:"query"`
		} `json:"statistics"`
	}
	if err := c.call(ctx, "POST", api+"/jobs", map[string]any{"configuration": map[string]any{"dryRun": true, "query": map[string]any{"query": sql, "useLegacySql": false}}}, "", &dry); err != nil {
		return pgexport.QueryResult{}, err
	}
	switch kind := dry.Statistics.Query.StatementType; kind {
	case "SELECT":
	case "SCRIPT":
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("an import runs one statement: remove everything after the first ;")}
	default:
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: fmt.Errorf("the query would change data (%s): an import only reads, so use a SELECT", strings.ReplaceAll(kind, "_", " "))}
	}

	var page queryPage
	if err := c.call(ctx, "POST", api+"/queries", map[string]any{
		"query": sql, "useLegacySql": false, "maxResults": pageSize, "timeoutMs": 10_000,
		"jobTimeoutMs": strconv.Itoa(int(pgexport.QueryTimeout.Milliseconds())), "formatOptions": map[string]any{"useInt64Timestamp": true},
	}, "", &page); err != nil {
		return pgexport.QueryResult{}, err
	}
	var res pgexport.QueryResult
	every := c.PollEvery
	if every <= 0 {
		every = 100 * time.Millisecond
	}
	for first := true; ; first = false {
		if page.Complete {
			if first || res.Columns == nil {
				for _, f := range page.Schema.Fields {
					res.Columns = append(res.Columns, f.Name)
				}
				if total, _ := strconv.Atoi(page.TotalRows); total > max {
					return pgexport.QueryResult{}, pgexport.BadQuery{Err: fmt.Errorf("the query returned more than %d rows: add a LIMIT or a WHERE", max)}
				}
			}
			for _, row := range page.Rows {
				out := make([]string, len(row.F))
				for i, cell := range row.F {
					if i < len(page.Schema.Fields) {
						out[i] = text(cell.V, page.Schema.Fields[i])
					}
				}
				res.Rows = append(res.Rows, out)
			}
			if len(res.Rows) > max {
				return pgexport.QueryResult{}, pgexport.BadQuery{Err: fmt.Errorf("the query returned more than %d rows: add a LIMIT or a WHERE", max)}
			}
			if page.PageToken == "" {
				break
			}
		} else {
			select {
			case <-ctx.Done():
				return pgexport.QueryResult{}, ctx.Err()
			case <-time.After(every):
			}
			every = min(every*2, 2*time.Second)
		}
		q := url.Values{"maxResults": {strconv.Itoa(pageSize)}, "timeoutMs": {"10000"}, "formatOptions.useInt64Timestamp": {"true"}}
		if page.Ref.Location != "" {
			q.Set("location", page.Ref.Location)
		}
		if page.Complete {
			q.Set("pageToken", page.PageToken)
		} else if len(res.Rows) > 0 {
			return pgexport.QueryResult{}, errors.New("BigQuery stopped answering partway through the results: try again")
		}
		ref := page.Ref
		page = queryPage{}
		if err := c.call(ctx, "GET", api+"/queries/"+url.PathEscape(ref.JobID)+"?"+q.Encode(), nil, "", &page); err != nil {
			return pgexport.QueryResult{}, err
		}
		if page.Ref.JobID == "" {
			page.Ref = ref
		}
	}
	if len(res.Columns) == 0 {
		return pgexport.QueryResult{}, pgexport.BadQuery{Err: errors.New("the query returned no columns: name the columns to import after SELECT")}
	}
	return res, nil
}

// text is a value as a cell shows it: timestamps in RFC 3339 (UTC), repeated values joined with
// ", ", records as JSON.
func text(v any, f bqField) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		if f.Type == "TIMESTAMP" {
			if micros, err := strconv.ParseInt(x, 10, 64); err == nil {
				return time.UnixMicro(micros).UTC().Format(time.RFC3339Nano)
			}
		}
		return x
	case []any:
		parts := make([]string, 0, len(x))
		inner := f
		inner.Mode = ""
		for _, item := range x {
			if m, ok := item.(map[string]any); ok {
				item = m["v"]
			}
			parts = append(parts, text(item, inner))
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		// A RECORD: {"f": [{"v": ...}, ...]} in its fields' order.
		obj := map[string]any{}
		cells, _ := x["f"].([]any)
		for i, cell := range cells {
			if i >= len(f.Fields) {
				break
			}
			if m, ok := cell.(map[string]any); ok {
				obj[f.Fields[i].Name] = text(m["v"], f.Fields[i])
			}
		}
		b, _ := json.Marshal(obj)
		return string(b)
	}
	return fmt.Sprint(v)
}

// explainQuery is explain for an import: a query BigQuery refuses is a BadQuery, and a refused
// service account needs read roles, not the export's.
func (c *Client) explainQuery(err error) error {
	var bad pgexport.BadQuery
	if errors.As(err, &bad) {
		return err
	}
	var e *apiErr
	if errors.As(err, &e) {
		switch {
		case e.status == 400 && !e.limited():
			return pgexport.BadQuery{Err: fmt.Errorf("BigQuery: %s", e.msg)}
		case e.status == 403 && !e.limited() && !strings.Contains(e.msg, "has not been used") && !strings.Contains(e.msg, "is disabled"):
			return fmt.Errorf("BigQuery refused: give %s the BigQuery Data Viewer and BigQuery Job User roles on the project (IAM → Grant access), then try again. BigQuery said: %s", c.Key.Email, e.msg)
		}
	}
	return c.explain(err)
}
