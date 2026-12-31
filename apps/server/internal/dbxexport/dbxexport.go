// Package dbxexport copies Dust tables into Databricks and reads query results back, through a SQL
// warehouse's Statement Execution API with a personal access token: no driver.
//
// A table goes up in a staging Delta table (rows sent as one JSON parameter per statement and
// unpacked with from_json), then one MERGE mirrors it: new rows inserted, changed ones updated,
// rows gone from Dust deleted (WHEN NOT MATCHED BY SOURCE), so a reader never sees half an export.
//
// From Databricks' API reference. Unconfirmed there: the MERGE result's column names
// (num_inserted_rows, num_updated_rows, num_deleted_rows), which Dust reads by name and counts as 0
// when missing.
package dbxexport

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
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// Conn is a SQL warehouse and the catalog tables go to.
type Conn struct {
	Host      string
	Warehouse string
	Catalog   string
}

var (
	identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	hostName   = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)
	warehouse  = regexp.MustCompile(`^[A-Za-z0-9]+$`)
)

const connShape = "https://HOST/sql/1.0/warehouses/WAREHOUSE_ID?catalog=CATALOG (the warehouse's HTTP path from its Connection details, with ?catalog= added)"

// ParseURL reads a connection: https://HOST/sql/1.0/warehouses/ID?catalog=NAME.
func ParseURL(raw string) (Conn, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return Conn{}, fmt.Errorf("a Databricks connection looks like %s, starting https://", connShape)
	}
	if u.User != nil {
		return Conn{}, errors.New("a Databricks connection has no password in it: the access token goes in its own setting")
	}
	if !hostName.MatchString(u.Host) {
		return Conn{}, fmt.Errorf("the Databricks host %q isn't valid", u.Host)
	}
	id, ok := strings.CutPrefix(strings.TrimRight(u.Path, "/"), "/sql/1.0/warehouses/")
	if !ok {
		return Conn{}, fmt.Errorf("a Databricks connection names a SQL warehouse: %s", connShape)
	}
	if !warehouse.MatchString(id) {
		return Conn{}, fmt.Errorf("the warehouse id %q isn't valid: copy it from the warehouse's HTTP path", id)
	}
	catalog := u.Query().Get("catalog")
	if catalog == "" {
		return Conn{}, fmt.Errorf("add the catalog tables go to: %s", connShape)
	}
	if !identifier.MatchString(catalog) {
		return Conn{}, fmt.Errorf("the catalog name %q isn't valid: use letters, digits and _", catalog)
	}
	return Conn{Host: strings.ToLower(u.Host), Warehouse: id, Catalog: strings.ToLower(catalog)}, nil
}

// String is the connection as typed (it has nothing secret in it).
func (c Conn) String() string {
	return "https://" + c.Host + "/sql/1.0/warehouses/" + c.Warehouse + "?catalog=" + c.Catalog
}

// Target is the table a Dust table goes to. Databricks keeps names lower case.
type Target struct {
	Catalog string `json:"catalog,omitempty"`
	Schema  string `json:"schema"`
	Table   string `json:"table"`
}

// Check checks the names someone typed. Catalog may be empty: the connection's.
func (t Target) Check() error {
	for _, p := range []struct{ what, v string }{{"catalog", t.Catalog}, {"schema", t.Schema}, {"table", t.Table}} {
		if p.what == "catalog" && p.v == "" {
			continue
		}
		if !identifier.MatchString(p.v) || len(p.v) > 255 {
			return fmt.Errorf("the Databricks %s name %q isn't valid: use letters, digits and _, starting with a letter or _", p.what, p.v)
		}
	}
	return nil
}

func (t Target) lower() Target {
	return Target{strings.ToLower(t.Catalog), strings.ToLower(t.Schema), strings.ToLower(t.Table)}
}

// Client runs statements on one warehouse as the token's user.
type Client struct {
	Conn  Conn
	Token string
	// BaseURL replaces https://<host> (tests).
	BaseURL string
	HTTP    *http.Client
	// PollEvery is the first wait before asking about a statement still running (default 100 ms,
	// doubling up to 2 s).
	PollEvery time.Duration
	// ChunkBytes is about how much row data each load statement carries (default 4 MiB).
	ChunkBytes int
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return "https://" + c.Conn.Host
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

// apiErr is a request or statement Databricks refused.
type apiErr struct {
	status int
	code   string
	msg    string
}

func (e *apiErr) Error() string { return e.msg }

// result is a statement's outcome.
type result struct {
	StatementID string `json:"statement_id"`
	Status      struct {
		State string `json:"state"`
		Error struct {
			Code    string `json:"error_code"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"status"`
	Manifest struct {
		Schema struct {
			Columns []struct {
				Name string `json:"name"`
			} `json:"columns"`
		} `json:"schema"`
		TotalRows   int  `json:"total_row_count"`
		TotalChunks int  `json:"total_chunk_count"`
		Truncated   bool `json:"truncated"`
	} `json:"manifest"`
	Result chunk `json:"result"`
}

type chunk struct {
	Data      [][]*string `json:"data_array"`
	NextIndex *int        `json:"next_chunk_index"`
}

// Columns are the result's column names.
func (r *result) columns() []string {
	out := make([]string, len(r.Manifest.Schema.Columns))
	for i, c := range r.Manifest.Schema.Columns {
		out[i] = c.Name
	}
	return out
}

// count is a number in the first row's column name, or 0.
func (r *result) count(name string) int {
	for i, c := range r.Manifest.Schema.Columns {
		if c.Name == name && len(r.Result.Data) > 0 && i < len(r.Result.Data[0]) && r.Result.Data[0][i] != nil {
			n, _ := strconv.Atoi(*r.Result.Data[0][i])
			return n
		}
	}
	return 0
}

// send sends one request, sending again (three tries in all) while Databricks answers 503.
func (c *Client) send(ctx context.Context, method, path string, body any, out any) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	wait := 500 * time.Millisecond
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.base()+path, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.Token)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "dust/1.0")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := c.http().Do(req)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		res.Body.Close()
		if err != nil {
			return err
		}
		if res.StatusCode == 503 && attempt < 2 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
			wait *= 2
			continue
		}
		if res.StatusCode != 200 {
			var e struct {
				Code    string `json:"error_code"`
				Message string `json:"message"`
			}
			_ = json.Unmarshal(data, &e)
			msg := e.Message
			if msg == "" {
				msg = strings.TrimSpace(string(data))
				if len(msg) > 300 {
					msg = msg[:300]
				}
				if msg == "" {
					msg = res.Status
				}
			}
			return &apiErr{status: res.StatusCode, code: e.Code, msg: msg}
		}
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("unexpected answer from Databricks: %w", err)
		}
		return nil
	}
}

// run runs one statement with STRING :name parameters, waiting while it runs.
func (c *Client) run(ctx context.Context, sql string, params map[string]string) (*result, error) {
	return c.runLimit(ctx, sql, params, 0)
}

// runLimit is run returning at most limit rows (0: no limit).
func (c *Client) runLimit(ctx context.Context, sql string, params map[string]string, limit int) (*result, error) {
	body := map[string]any{"statement": sql, "warehouse_id": c.Conn.Warehouse, "wait_timeout": "30s", "on_wait_timeout": "CONTINUE",
		"disposition": "INLINE", "format": "JSON_ARRAY"}
	if limit > 0 {
		body["row_limit"] = limit
	}
	if len(params) > 0 {
		ps := []map[string]string{}
		for k, v := range params {
			ps = append(ps, map[string]string{"name": k, "value": v, "type": "STRING"})
		}
		body["parameters"] = ps
	}
	var r result
	if err := c.send(ctx, "POST", "/api/2.0/sql/statements", body, &r); err != nil {
		return nil, err
	}
	delay := c.PollEvery
	if delay <= 0 {
		delay = 100 * time.Millisecond
	}
	for r.Status.State == "PENDING" || r.Status.State == "RUNNING" {
		if r.StatementID == "" {
			return nil, errors.New("Databricks is running the statement but gave no id to follow it")
		}
		select {
		case <-ctx.Done():
			c.cancel(ctx, r.StatementID)
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		delay = min(delay*2, 2*time.Second)
		id := r.StatementID
		r = result{}
		if err := c.send(ctx, "GET", "/api/2.0/sql/statements/"+url.PathEscape(id), nil, &r); err != nil {
			if ctx.Err() != nil {
				c.cancel(ctx, id)
			}
			return nil, err
		}
		if r.StatementID == "" {
			r.StatementID = id
		}
	}
	switch r.Status.State {
	case "SUCCEEDED":
		return &r, nil
	case "FAILED":
		return nil, &apiErr{status: 200, code: r.Status.Error.Code, msg: r.Status.Error.Message}
	}
	return nil, fmt.Errorf("Databricks stopped the statement (%s)", strings.ToLower(r.Status.State))
}

// cancel asks Databricks to stop a statement Dust no longer waits for, so the warehouse doesn't keep
// running (and billing) it. Best effort, with its own short deadline.
func (c *Client) cancel(ctx context.Context, id string) {
	if id == "" {
		return
	}
	stop, done := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer done()
	var out map[string]any
	_ = c.send(stop, "POST", "/api/2.0/sql/statements/"+url.PathEscape(id)+"/cancel", map[string]any{}, &out)
}

// explain turns what Databricks said into what to do about it.
func (c *Client) explain(err error) error {
	var e *apiErr
	if !errors.As(err, &e) {
		return err
	}
	upper := strings.ToUpper(e.msg)
	switch {
	case e.status == 401 || e.code == "UNAUTHENTICATED":
		return fmt.Errorf("Databricks didn't accept the access token: make one under Settings, Developer, Access tokens in the workspace and paste it in Dust's Settings. Databricks said: %s", e.msg)
	case e.status == 403 || e.code == "PERMISSION_DENIED":
		return fmt.Errorf("Databricks: %s. The token's user needs CAN USE on the SQL warehouse", strings.TrimRight(e.msg, "."))
	case e.status == 429:
		return errors.New("Databricks is limiting requests right now: try again later")
	case e.status >= 500:
		return fmt.Errorf("Databricks is unavailable right now: try again in a minute (%s)", e.msg)
	case strings.Contains(upper, "INSUFFICIENT_PERMISSIONS") || strings.Contains(upper, "PERMISSION_DENIED"):
		return fmt.Errorf("Databricks: %s To fix it, grant the token's user USE CATALOG on %s, and USE SCHEMA and CREATE TABLE on the schema (or CREATE SCHEMA on the catalog)", strings.TrimSpace(e.msg), c.Conn.Catalog)
	}
	return fmt.Errorf("Databricks: %s", e.msg)
}

// quote is a quoted identifier.
func quote(name string) string { return "`" + strings.ReplaceAll(name, "`", "``") + "`" }

// Export mirrors rows into target: made if missing (with any new columns added when not), rows
// matched on dust_row_id, changed ones updated and rows gone from Dust deleted, in one MERGE.
func (c *Client) Export(ctx context.Context, target Target, header []pgexport.Column, rows []pgexport.Row) (pgexport.Result, error) {
	started := time.Now()
	if target.Catalog == "" {
		target.Catalog = c.Conn.Catalog
	}
	if err := target.Check(); err != nil {
		return pgexport.Result{}, err
	}
	target = target.lower()
	columns := pgexport.ColumnNames(header)
	res := pgexport.Result{Name: target.Catalog + "." + target.Schema + "." + target.Table, Rows: len(rows), Columns: columns}
	if err := c.export(ctx, target, columns, rows, &res); err != nil {
		return res, c.explain(err)
	}
	res.Ms = float64(time.Since(started).Microseconds()) / 1000
	return res, nil
}

func (c *Client) export(ctx context.Context, target Target, columns []string, rows []pgexport.Row, res *pgexport.Result) error {
	rowID, exportedAt := pgexport.RowIDColumn, pgexport.ExportedAtColumn
	schema := quote(target.Catalog) + "." + quote(target.Schema)
	fq := schema + "." + quote(target.Table)
	if _, err := c.run(ctx, "CREATE SCHEMA IF NOT EXISTS "+schema, nil); err != nil {
		return err
	}

	// The table: made with the columns, or checked to be Dust's and given any new ones.
	have, err := c.run(ctx, "SELECT column_name FROM "+quote(target.Catalog)+".information_schema.columns WHERE table_schema = :schema AND table_name = :table ORDER BY ordinal_position",
		map[string]string{"schema": target.Schema, "table": target.Table})
	if err != nil {
		return err
	}
	if len(have.Result.Data) == 0 {
		defs := []string{quote(rowID) + " STRING NOT NULL"}
		for _, col := range columns {
			defs = append(defs, quote(col)+" STRING")
		}
		defs = append(defs, quote(exportedAt)+" TIMESTAMP")
		if _, err := c.run(ctx, "CREATE TABLE "+fq+" ("+strings.Join(defs, ", ")+")", nil); err != nil {
			return err
		}
	} else {
		existing := map[string]bool{}
		for _, r := range have.Result.Data {
			if len(r) > 0 && r[0] != nil {
				existing[strings.ToLower(*r[0])] = true
			}
		}
		if !existing[rowID] {
			return fmt.Errorf("%s already exists and wasn't made by Dust (it has no %s column): pick another table name", res.Name, rowID)
		}
		var add []string
		for _, col := range columns {
			if !existing[col] {
				add = append(add, quote(col)+" STRING")
				res.Added = append(res.Added, col)
			}
		}
		if len(add) > 0 {
			if _, err := c.run(ctx, "ALTER TABLE "+fq+" ADD COLUMNS ("+strings.Join(add, ", ")+")", nil); err != nil {
				return err
			}
		}
	}

	// A staging table with this export's rows, dropped however the export ends.
	suffix := make([]byte, 8)
	_, _ = rand.Read(suffix)
	stage := schema + "." + quote("dust_stage_"+hex.EncodeToString(suffix))
	all := append([]string{rowID}, columns...)
	quoted := make([]string, len(all))
	defs := make([]string, len(all))
	for i, col := range all {
		quoted[i] = quote(col)
		defs[i] = quote(col) + " STRING"
	}
	if _, err := c.run(ctx, "CREATE TABLE "+stage+" ("+strings.Join(defs, ", ")+")", nil); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = c.run(cleanup, "DROP TABLE IF EXISTS "+stage, nil)
	}()
	if err := c.load(ctx, stage, quoted, rows); err != nil {
		return err
	}

	// One MERGE: insert new rows, update changed ones, delete the ones gone from Dust.
	var sets, diffs []string
	for _, col := range columns {
		sets = append(sets, "t."+quote(col)+" = s."+quote(col))
		diffs = append(diffs, "t."+quote(col)+" IS DISTINCT FROM s."+quote(col))
	}
	merge := "MERGE INTO " + fq + " t USING " + stage + " s ON t." + quote(rowID) + " = s." + quote(rowID)
	if len(columns) > 0 {
		merge += " WHEN MATCHED AND (" + strings.Join(diffs, " OR ") + ") THEN UPDATE SET " + strings.Join(append(sets, "t."+quote(exportedAt)+" = current_timestamp()"), ", ")
	}
	values := make([]string, len(all))
	for i, col := range all {
		values[i] = "s." + quote(col)
	}
	merge += " WHEN NOT MATCHED THEN INSERT (" + strings.Join(append(quoted, quote(exportedAt)), ", ") + ") VALUES (" + strings.Join(append(values, "current_timestamp()"), ", ") + ")"
	merge += " WHEN NOT MATCHED BY SOURCE THEN DELETE"
	done, err := c.run(ctx, merge, nil)
	if err != nil {
		return err
	}
	res.Inserted, res.Updated, res.Deleted = done.count("num_inserted_rows"), done.count("num_updated_rows"), done.count("num_deleted_rows")
	return nil
}

// load inserts rows into the stage, each statement carrying one JSON array of rows as a parameter.
func (c *Client) load(ctx context.Context, stage string, quoted []string, rows []pgexport.Row) error {
	limit := c.ChunkBytes
	if limit <= 0 {
		limit = 4 << 20
	}
	pick := make([]string, len(quoted))
	for i := range quoted {
		pick[i] = fmt.Sprintf("r[%d]", i)
	}
	sql := "INSERT INTO " + stage + " (" + strings.Join(quoted, ", ") + ") SELECT " + strings.Join(pick, ", ") + " FROM (SELECT explode(from_json(:rows, 'ARRAY<ARRAY<STRING>>')) AS r)"
	var buf bytes.Buffer
	n := 0
	flush := func() error {
		if n == 0 {
			return nil
		}
		buf.WriteByte(']')
		_, err := c.run(ctx, sql, map[string]string{"rows": buf.String()})
		buf.Reset()
		n = 0
		return err
	}
	for _, r := range rows {
		line := make([]*string, 0, len(r.Values)+1)
		id := r.ID
		line = append(append(line, &id), r.Values...)
		b, err := json.Marshal(line)
		if err != nil {
			return err
		}
		if n > 0 && buf.Len()+len(b)+2 > limit {
			if err := flush(); err != nil {
				return err
			}
		}
		if n == 0 {
			buf.WriteByte('[')
		} else {
			buf.WriteByte(',')
		}
		buf.Write(b)
		n++
	}
	return flush()
}
