// Package bqexport mirrors a Dust table into a BigQuery table, the way pgexport does for Postgres:
// one STRING column per Dust column, keyed by Dust's row id. The rows are loaded into a staging
// table (a load job, which BigQuery doesn't charge for), then one MERGE updates changed rows, adds
// new ones and deletes rows no longer in Dust. New Dust columns are added to the table; columns
// added on the BigQuery side, and columns since deleted in Dust, are left alone.
package bqexport

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/gsheets"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// Scope is the OAuth scope an export asks for.
const Scope = "https://www.googleapis.com/auth/bigquery"

// Target is where a table goes. Project "" is the service account's own project.
type Target struct {
	Project string `json:"project,omitempty"`
	Dataset string `json:"dataset"`
	Table   string `json:"table"`
}

var (
	projectName = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
	plainName   = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
)

// Check checks names someone typed.
func (t Target) Check() error {
	if t.Project != "" && !projectName.MatchString(t.Project) {
		return errors.New("the project ID is 6 to 30 lowercase letters, digits and hyphens, starting with a letter")
	}
	if !plainName.MatchString(t.Dataset) || len(t.Dataset) > 1024 {
		return errors.New("the dataset name is letters, digits and _ only")
	}
	if !plainName.MatchString(t.Table) || len(t.Table) > 1024 {
		return errors.New("the table name is letters, digits and _ only")
	}
	return nil
}

// Client talks to BigQuery with a service account key.
type Client struct {
	Key *gsheets.ServiceKey
	// BaseURL is https://bigquery.googleapis.com unless a test says otherwise.
	BaseURL string
	HTTP    *http.Client
	// PollEvery is how long to wait before first checking a running job again (default 100 ms);
	// each later wait doubles, up to 2 s.
	PollEvery time.Duration

	mu      sync.Mutex
	token   string
	expires time.Time
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return "https://bigquery.googleapis.com"
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Now().Before(c.expires) {
		return c.token, nil
	}
	token, until, err := c.Key.AccessToken(ctx, c.http(), Scope)
	if err != nil {
		return "", err
	}
	c.token, c.expires = token, until
	return token, nil
}

// apiErr is a BigQuery error answer.
type apiErr struct {
	status  int
	msg     string
	reasons []string // e.g. rateLimitExceeded, accessDenied
}

// limited is whether BigQuery is refusing for a rate limit or quota, which no role would fix.
func (e *apiErr) limited() bool {
	for _, r := range e.reasons {
		if r == "rateLimitExceeded" || r == "quotaExceeded" {
			return true
		}
	}
	return e.status == 429 || strings.Contains(e.msg, "Exceeded rate limits") || strings.Contains(e.msg, "Quota exceeded")
}

func (e *apiErr) Error() string { return e.msg }

// call sends one request (body is JSON, or raw with its content type) and decodes the answer.
func (c *Client) call(ctx context.Context, method, u string, body any, contentType string, out any) error {
	_, err := c.send(ctx, method, u, body, contentType, nil, out)
	return err
}

// send is call with extra request headers, returning the answer's headers.
func (c *Client) send(ctx context.Context, method, u string, body any, contentType string, headers map[string]string, out any) (http.Header, error) {
	var payload []byte
	switch b := body.(type) {
	case nil:
	case []byte:
		payload = b
	default:
		var err error
		if payload, err = json.Marshal(b); err != nil {
			return nil, err
		}
		contentType = "application/json"
	}
	for try := 0; ; try++ {
		token, err := c.accessToken(ctx)
		if err != nil {
			return nil, err
		}
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		res, err := c.http().Do(req)
		if err != nil {
			return nil, fmt.Errorf("couldn't reach BigQuery: %w", err)
		}
		raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
		res.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("reading BigQuery's answer: %w", err)
		}
		if res.StatusCode == 401 && try == 0 {
			c.mu.Lock()
			if c.token == token {
				c.token = ""
			}
			c.mu.Unlock()
			continue
		}
		if res.StatusCode >= 300 {
			var e struct {
				Error struct {
					Message string `json:"message"`
					Errors  []struct {
						Reason string `json:"reason"`
					} `json:"errors"`
				} `json:"error"`
			}
			_ = json.Unmarshal(raw, &e)
			if e.Error.Message == "" {
				e.Error.Message = res.Status
			}
			ae := &apiErr{status: res.StatusCode, msg: e.Error.Message}
			for _, r := range e.Error.Errors {
				ae.reasons = append(ae.reasons, r.Reason)
			}
			return nil, ae
		}
		if out != nil && len(raw) > 0 {
			return res.Header, json.Unmarshal(raw, out)
		}
		return res.Header, nil
	}
}

// explain turns a BigQuery error into something to act on.
func (c *Client) explain(err error) error {
	var e *apiErr
	if !errors.As(err, &e) {
		return err
	}
	switch {
	case e.limited():
		return fmt.Errorf("BigQuery is limiting requests right now: try again in a minute (BigQuery said: %s)", e.msg)
	case e.status == 403 && (strings.Contains(e.msg, "has not been used") || strings.Contains(e.msg, "is disabled")):
		return errors.New("the BigQuery API is off on the project: enable it (APIs & Services → Library → BigQuery API), wait a minute, then try again")
	case e.status == 403:
		return fmt.Errorf("BigQuery refused: give %s the BigQuery Data Editor and BigQuery Job User roles on the project (IAM → Grant access), then try again. BigQuery said: %s", c.Key.Email, e.msg)
	case e.status == 401:
		return errors.New("Google no longer accepts the service account key: check it hasn't been deleted or disabled, or add a new one in Settings")
	}
	return fmt.Errorf("BigQuery: %s", e.msg)
}

type field struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Mode string `json:"mode,omitempty"`
}

func ident(project, dataset, table string) string {
	return "`" + project + "." + dataset + "." + table + "`"
}

// Export mirrors rows into target.
func (c *Client) Export(ctx context.Context, target Target, header []pgexport.Column, rows []pgexport.Row) (pgexport.Result, error) {
	started := time.Now()
	if target.Project == "" {
		target.Project = c.Key.ProjectID
	}
	if target.Project == "" {
		return pgexport.Result{}, errors.New("the service account key names no project: type the project ID")
	}
	if err := target.Check(); err != nil {
		return pgexport.Result{}, err
	}
	columns := pgexport.ColumnNames(header)
	res := pgexport.Result{Name: target.Project + "." + target.Dataset + "." + target.Table, Rows: len(rows), Columns: columns}
	if err := c.export(ctx, target, columns, rows, &res); err != nil {
		return res, c.explain(err)
	}
	res.Ms = float64(time.Since(started).Microseconds()) / 1000
	return res, nil
}

func (c *Client) export(ctx context.Context, target Target, columns []string, rows []pgexport.Row, res *pgexport.Result) error {
	api := c.base() + "/bigquery/v2/projects/" + url.PathEscape(target.Project)
	dsURL := api + "/datasets/" + url.PathEscape(target.Dataset)

	// The dataset, made if missing; jobs run where it lives.
	var ds struct {
		Location string `json:"location"`
	}
	err := c.call(ctx, "GET", dsURL, nil, "", &ds)
	var e *apiErr
	if errors.As(err, &e) && e.status == 404 {
		err = c.call(ctx, "POST", api+"/datasets", map[string]any{"datasetReference": map[string]any{"projectId": target.Project, "datasetId": target.Dataset}}, "", &ds)
	}
	if err != nil {
		return err
	}

	// The table: made with the columns, or checked to be Dust's and given any new ones.
	want := []field{{Name: pgexport.RowIDColumn, Type: "STRING", Mode: "REQUIRED"}}
	for _, col := range columns {
		want = append(want, field{Name: col, Type: "STRING", Mode: "NULLABLE"})
	}
	var tbl struct {
		Schema struct {
			Fields []field `json:"fields"`
		} `json:"schema"`
	}
	tblURL := dsURL + "/tables/" + url.PathEscape(target.Table)
	err = c.call(ctx, "GET", tblURL, nil, "", &tbl)
	switch {
	case errors.As(err, &e) && e.status == 404:
		fields := append(append([]field{}, want...), field{Name: pgexport.ExportedAtColumn, Type: "TIMESTAMP", Mode: "NULLABLE"})
		if err := c.call(ctx, "POST", dsURL+"/tables", map[string]any{
			"tableReference": map[string]any{"projectId": target.Project, "datasetId": target.Dataset, "tableId": target.Table},
			"schema":         map[string]any{"fields": fields},
		}, "", nil); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		have := map[string]bool{}
		for _, f := range tbl.Schema.Fields {
			have[strings.ToLower(f.Name)] = true
		}
		if !have[pgexport.RowIDColumn] {
			return fmt.Errorf("%s already exists and wasn't made by Dust (it has no %s column): pick another table name", res.Name, pgexport.RowIDColumn)
		}
		fields := tbl.Schema.Fields
		for _, f := range append(want[1:], field{Name: pgexport.ExportedAtColumn, Type: "TIMESTAMP", Mode: "NULLABLE"}) {
			if !have[strings.ToLower(f.Name)] {
				fields = append(fields, f)
				if f.Name != pgexport.ExportedAtColumn {
					res.Added = append(res.Added, f.Name)
				}
			}
		}
		if len(fields) > len(tbl.Schema.Fields) {
			if err := c.call(ctx, "PATCH", tblURL, map[string]any{"schema": map[string]any{"fields": fields}}, "", nil); err != nil {
				return err
			}
		}
	}

	// The staging table: gone after the merge, and in an hour if that fails.
	raw := make([]byte, 6)
	_, _ = rand.Read(raw)
	stage := "dust_stage_" + hex.EncodeToString(raw)
	if err := c.call(ctx, "POST", dsURL+"/tables", map[string]any{
		"tableReference": map[string]any{"projectId": target.Project, "datasetId": target.Dataset, "tableId": stage},
		"schema":         map[string]any{"fields": want},
		"expirationTime": strconv.FormatInt(time.Now().Add(time.Hour).UnixMilli(), 10),
	}, "", nil); err != nil {
		return err
	}
	defer func() {
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = c.call(dctx, "DELETE", dsURL+"/tables/"+stage, nil, "", nil)
	}()
	if len(rows) > 0 {
		if err := c.load(ctx, target, stage, want, columns, rows, ds.Location); err != nil {
			return err
		}
	}

	// One MERGE: update, insert, delete.
	sets := make([]string, 0, len(columns)+1)
	names := []string{pgexport.RowIDColumn}
	vals := []string{"S." + pgexport.RowIDColumn}
	for _, col := range columns {
		// Quoted: a column can be named after a keyword (order, from, group…).
		q := "`" + col + "`"
		sets = append(sets, q+" = S."+q)
		names = append(names, q)
		vals = append(vals, "S."+q)
	}
	sets = append(sets, pgexport.ExportedAtColumn+" = CURRENT_TIMESTAMP()")
	names = append(names, pgexport.ExportedAtColumn)
	vals = append(vals, "CURRENT_TIMESTAMP()")
	query := "MERGE " + ident(target.Project, target.Dataset, target.Table) + " T USING " + ident(target.Project, target.Dataset, stage) + " S ON T." +
		pgexport.RowIDColumn + " = S." + pgexport.RowIDColumn +
		"\nWHEN MATCHED THEN UPDATE SET " + strings.Join(sets, ", ") +
		"\nWHEN NOT MATCHED BY TARGET THEN INSERT (" + strings.Join(names, ", ") + ") VALUES (" + strings.Join(vals, ", ") + ")" +
		"\nWHEN NOT MATCHED BY SOURCE THEN DELETE"
	var job jobState
	err = c.call(ctx, "POST", api+"/jobs", map[string]any{"configuration": map[string]any{"query": map[string]any{"query": query, "useLegacySql": false}},
		"jobReference": map[string]any{"projectId": target.Project, "location": ds.Location}}, "", &job)
	if err == nil {
		err = c.wait(ctx, api, &job)
	}
	if err != nil {
		return err
	}
	dml := job.Statistics.Query.DMLStats
	res.Inserted, _ = strconv.Atoi(dml.Inserted)
	res.Updated, _ = strconv.Atoi(dml.Updated)
	res.Deleted, _ = strconv.Atoi(dml.Deleted)
	return nil
}

type jobState struct {
	Ref struct {
		JobID    string `json:"jobId"`
		Location string `json:"location"`
	} `json:"jobReference"`
	Status struct {
		State       string `json:"state"`
		ErrorResult *struct {
			Message string `json:"message"`
		} `json:"errorResult"`
	} `json:"status"`
	Statistics struct {
		Query struct {
			DMLStats struct {
				Inserted string `json:"insertedRowCount"`
				Updated  string `json:"updatedRowCount"`
				Deleted  string `json:"deletedRowCount"`
			} `json:"dmlStats"`
		} `json:"query"`
	} `json:"statistics"`
}

// wait checks a started job until it is done, and says why if it failed.
func (c *Client) wait(ctx context.Context, api string, st *jobState) error {
	every := c.PollEvery
	if every <= 0 {
		every = 100 * time.Millisecond
	}
	for st.Status.State != "DONE" {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
		every = min(every*2, 2*time.Second)
		q := url.Values{}
		if st.Ref.Location != "" {
			q.Set("location", st.Ref.Location)
		}
		if err := c.call(ctx, "GET", api+"/jobs/"+url.PathEscape(st.Ref.JobID)+"?"+q.Encode(), nil, "", st); err != nil {
			return err
		}
	}
	if st.Status.ErrorResult != nil {
		return &apiErr{status: 400, msg: st.Status.ErrorResult.Message}
	}
	return nil
}

// load replaces the staging table's rows with these, as newline-delimited JSON.
func (c *Client) load(ctx context.Context, target Target, stage string, fields []field, columns []string, rows []pgexport.Row, location string) error {
	var data bytes.Buffer
	enc := json.NewEncoder(&data)
	for _, r := range rows {
		row := map[string]any{pgexport.RowIDColumn: r.ID}
		for i, col := range columns {
			if i < len(r.Values) && r.Values[i] != nil {
				row[col] = *r.Values[i]
			}
		}
		if err := enc.Encode(row); err != nil {
			return err
		}
	}
	meta, _ := json.Marshal(map[string]any{
		"jobReference": map[string]any{"projectId": target.Project, "location": location},
		"configuration": map[string]any{"load": map[string]any{
			"destinationTable": map[string]any{"projectId": target.Project, "datasetId": target.Dataset, "tableId": stage},
			"sourceFormat":     "NEWLINE_DELIMITED_JSON",
			"writeDisposition": "WRITE_TRUNCATE",
			"schema":           map[string]any{"fields": fields},
		}},
	})
	// A resumable upload: the job's configuration starts a session, then the rows go to it in one
	// PUT. Unlike a multipart upload, it has no small size limit.
	api := c.base() + "/bigquery/v2/projects/" + url.PathEscape(target.Project)
	start := c.base() + "/upload/bigquery/v2/projects/" + url.PathEscape(target.Project) + "/jobs?uploadType=resumable"
	h, err := c.send(ctx, "POST", start, meta, "application/json; charset=UTF-8",
		map[string]string{"X-Upload-Content-Type": "application/octet-stream", "X-Upload-Content-Length": strconv.Itoa(data.Len())}, nil)
	if err != nil {
		return err
	}
	session := h.Get("Location")
	if session == "" {
		return errors.New("BigQuery didn't start the upload (no session in its answer): try again")
	}
	var st jobState
	if _, err := c.send(ctx, "PUT", session, data.Bytes(), "application/octet-stream", nil, &st); err != nil {
		return err
	}
	return c.wait(ctx, api, &st)
}
