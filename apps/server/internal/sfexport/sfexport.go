package sfexport

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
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

	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
)

// Target is the table a Dust table goes to. Names are kept upper case, as Snowflake folds unquoted
// ones, so they can be queried without quotes.
type Target struct {
	Database string `json:"database,omitempty"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*$`)

// Check checks the names someone typed. Database may be empty: the connection's.
func (t Target) Check() error {
	for _, p := range []struct{ what, v string }{{"database", t.Database}, {"schema", t.Schema}, {"table", t.Table}} {
		if p.what == "database" && p.v == "" {
			continue
		}
		if !identifier.MatchString(p.v) || len(p.v) > 255 {
			return fmt.Errorf("the Snowflake %s name %q isn't valid: use letters, digits and _, starting with a letter or _", p.what, p.v)
		}
	}
	return nil
}

func (t Target) upper() Target {
	return Target{strings.ToUpper(t.Database), strings.ToUpper(t.Schema), strings.ToUpper(t.Table)}
}

// Client runs statements as one user.
type Client struct {
	Conn Conn
	Key  *rsa.PrivateKey
	// BaseURL replaces https://<account>.snowflakecomputing.com (tests).
	BaseURL string
	HTTP    *http.Client
	// PollEvery is the first wait before asking about a statement still running (default 100 ms,
	// doubling up to 2 s).
	PollEvery time.Duration
	// ChunkBytes is about how much row data each load statement carries (default 4 MiB).
	ChunkBytes int
	// RetryAfter is the first wait before sending again a request Snowflake answered 429 or 5xx
	// (default 1 s, doubling; three tries in all).
	RetryAfter time.Duration

	mu       sync.Mutex
	tok      string
	tokUntil time.Time
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return c.Conn.host()
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 2 * time.Minute}
}

// token is a key-pair JWT, signed once and reused for most of its hour.
func (c *Client) token() (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.tok != "" && now.Before(c.tokUntil) {
		return c.tok, nil
	}
	who := c.Conn.jwtAccount() + "." + strings.ToUpper(c.Conn.User)
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	exp := now.Add(59 * time.Minute)
	signing := enc(map[string]string{"alg": "RS256", "typ": "JWT"}) + "." +
		enc(map[string]any{"iss": who + "." + Fingerprint(c.Key), "sub": who, "iat": now.Unix(), "exp": exp.Unix()})
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.Key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	c.tok, c.tokUntil = signing+"."+base64.RawURLEncoding.EncodeToString(sig), exp.Add(-5*time.Minute)
	return c.tok, nil
}

// apiErr is a statement or request Snowflake refused.
type apiErr struct {
	status int
	code   string
	msg    string
}

func (e *apiErr) Error() string { return e.msg }

// transient is a refusal Snowflake asks clients to retry.
func (e *apiErr) transient() bool {
	return e.status == 429 || e.status == 500 || e.status == 502 || e.status == 503 || e.status == 504
}

// retrying sends a request up to three times while Snowflake answers 429 or 5xx. try gets the attempt
// number, from 0.
func (c *Client) retrying(ctx context.Context, try func(attempt int) (int, *resultSet, error)) (int, *resultSet, error) {
	wait := c.RetryAfter
	if wait <= 0 {
		wait = time.Second
	}
	for attempt := 0; ; attempt++ {
		status, rs, err := try(attempt)
		var e *apiErr
		if attempt == 2 || !errors.As(err, &e) || !e.transient() {
			return status, rs, err
		}
		select {
		case <-ctx.Done():
			return 0, nil, ctx.Err()
		case <-time.After(wait):
		}
		wait *= 2
	}
}

// newRequestID is a random UUID: sent again with retry=true, Snowflake runs the statement only once.
func newRequestID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type resultSet struct {
	Code             string      `json:"code"`
	Message          string      `json:"message"`
	StatementHandle  string      `json:"statementHandle"`
	StatementHandles []string    `json:"statementHandles"`
	Data             [][]*string `json:"data"`
	Stats            struct {
		Inserted int `json:"numRowsInserted"`
		Updated  int `json:"numRowsUpdated"`
		Deleted  int `json:"numRowsDeleted"`
	} `json:"stats"`
}

// request sends one request and reads its result set; a 202 is returned as is, to be waited on.
func (c *Client) request(ctx context.Context, method, path string, body any) (int, *resultSet, error) {
	status, raw, err := c.send(ctx, method, path, body)
	if err != nil {
		return status, nil, err
	}
	var rs resultSet
	_ = json.Unmarshal(raw, &rs)
	return status, &rs, nil
}

// raw GETs path and returns the answer as it came.
func (c *Client) raw(ctx context.Context, path string) ([]byte, int, error) {
	status, raw, err := c.send(ctx, "GET", path, nil)
	return raw, status, err
}

// send sends one request; an answer other than 200 or 202 is an apiErr.
func (c *Client) send(ctx context.Context, method, path string, body any) (int, []byte, error) {
	tok, err := c.token()
	if err != nil {
		return 0, nil, err
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, rd)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("X-Snowflake-Authorization-Token-Type", "KEYPAIR_JWT")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "dust/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return 0, nil, err
	}
	var rs resultSet
	_ = json.Unmarshal(raw, &rs)
	if res.StatusCode != 200 && res.StatusCode != 202 {
		msg := rs.Message
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
			if len(msg) > 300 {
				msg = msg[:300]
			}
			if msg == "" {
				msg = res.Status
			}
		}
		return res.StatusCode, nil, &apiErr{status: res.StatusCode, code: rs.Code, msg: msg}
	}
	return res.StatusCode, raw, nil
}

// run runs a statement (or count of them, separated by ;) with TEXT bind variables, waiting while
// it runs.
func (c *Client) run(ctx context.Context, sql string, count int, binds ...string) (*resultSet, error) {
	body := map[string]any{"statement": sql, "timeout": 600, "database": c.Conn.Database}
	if c.Conn.Warehouse != "" {
		body["warehouse"] = c.Conn.Warehouse
	}
	if c.Conn.Role != "" {
		body["role"] = c.Conn.Role
	}
	if len(binds) > 0 {
		b := map[string]any{}
		for i, v := range binds {
			b[strconv.Itoa(i+1)] = map[string]string{"type": "TEXT", "value": v}
		}
		body["bindings"] = b
	}
	if count > 1 {
		body["parameters"] = map[string]string{"MULTI_STATEMENT_COUNT": strconv.Itoa(count)}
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
	if status == 200 {
		return rs, nil
	}
	return c.wait(ctx, rs.StatementHandle)
}

// result is the result set of a statement that has run (or is running).
func (c *Client) result(ctx context.Context, handle string) (*resultSet, error) {
	status, rs, err := c.status(ctx, handle)
	if err != nil || status == 200 {
		return rs, err
	}
	return c.wait(ctx, handle)
}

// status asks how a statement is doing (asking runs nothing, so it is always safe to ask again).
func (c *Client) status(ctx context.Context, handle string) (int, *resultSet, error) {
	return c.retrying(ctx, func(int) (int, *resultSet, error) {
		return c.request(ctx, "GET", "/api/v2/statements/"+url.PathEscape(handle), nil)
	})
}

func (c *Client) wait(ctx context.Context, handle string) (*resultSet, error) {
	if handle == "" {
		return nil, errors.New("Snowflake is running the statement but gave no handle to follow it")
	}
	delay := c.PollEvery
	if delay <= 0 {
		delay = 100 * time.Millisecond
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		status, rs, err := c.status(ctx, handle)
		if err != nil || status == 200 {
			return rs, err
		}
		delay = min(delay*2, 2*time.Second)
	}
}

// explain turns what Snowflake said into what to do about it.
func (c *Client) explain(err error) error {
	var e *apiErr
	if !errors.As(err, &e) {
		return err
	}
	lower := strings.ToLower(e.msg)
	switch {
	case e.status == 401 || e.code == "390144" || e.code == "390318":
		return fmt.Errorf("Snowflake didn't accept the key: give the user its public key (ALTER USER %s SET RSA_PUBLIC_KEY='%s'), then check DESC USER shows RSA_PUBLIC_KEY_FP = %s. Snowflake said: %s",
			sqlUser(c.Conn.User), PublicKey(c.Key), Fingerprint(c.Key), e.msg)
	case e.status == 429:
		return errors.New("Snowflake is limiting requests right now: try again in a minute")
	case e.transient():
		return fmt.Errorf("Snowflake is unavailable right now: try again in a minute (%s)", e.msg)
	case strings.Contains(lower, "no active warehouse"):
		return fmt.Errorf("Snowflake has no warehouse to run the export on: add ?warehouse=NAME to the Snowflake connection, or give %s a default warehouse", strings.ToUpper(c.Conn.User))
	case strings.Contains(lower, "insufficient privileges") || strings.Contains(lower, "does not exist or not authorized"):
		role := "the user's role"
		if c.Conn.Role != "" {
			role = "role " + c.Conn.Role
		}
		return fmt.Errorf("Snowflake: %s. To fix it, grant %s USAGE on the warehouse and database %s, and CREATE SCHEMA on it (or USAGE and CREATE TABLE on the schema)", strings.TrimRight(e.msg, "."), role, c.Conn.Database)
	}
	return fmt.Errorf("Snowflake: %s", e.msg)
}

// sqlUser is a user name as a statement names it: plain names upper case, others quoted.
func sqlUser(name string) string {
	if identifier.MatchString(name) {
		return strings.ToUpper(name)
	}
	return quote(name)
}

// quote is a quoted identifier.
func quote(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// Export mirrors rows into target: made if missing (with any new columns added when not), rows
// matched on DUST_ROW_ID, changed ones updated and rows gone from Dust deleted, in one transaction.
func (c *Client) Export(ctx context.Context, target Target, header []pgexport.Column, rows []pgexport.Row) (pgexport.Result, error) {
	started := time.Now()
	if target.Database == "" {
		target.Database = c.Conn.Database
	}
	if err := target.Check(); err != nil {
		return pgexport.Result{}, err
	}
	target = target.upper()
	columns := pgexport.ColumnNames(header)
	for i, col := range columns {
		columns[i] = strings.ToUpper(col)
	}
	res := pgexport.Result{Name: target.Database + "." + target.Schema + "." + target.Table, Rows: len(rows), Columns: columns}
	if err := c.export(ctx, target, columns, rows, &res); err != nil {
		return res, c.explain(err)
	}
	res.Ms = float64(time.Since(started).Microseconds()) / 1000
	return res, nil
}

var (
	rowID      = strings.ToUpper(pgexport.RowIDColumn)
	exportedAt = strings.ToUpper(pgexport.ExportedAtColumn)
)

func (c *Client) export(ctx context.Context, target Target, columns []string, rows []pgexport.Row, res *pgexport.Result) error {
	db, schema := quote(target.Database), quote(target.Database)+"."+quote(target.Schema)
	fq := schema + "." + quote(target.Table)
	if _, err := c.run(ctx, "CREATE SCHEMA IF NOT EXISTS "+schema, 1); err != nil {
		return err
	}

	// The table: made with the columns, or checked to be Dust's and given any new ones.
	have, err := c.run(ctx, `SELECT "COLUMN_NAME" FROM `+db+`."INFORMATION_SCHEMA"."COLUMNS" WHERE "TABLE_SCHEMA" = ? AND "TABLE_NAME" = ? ORDER BY "ORDINAL_POSITION"`, 1, target.Schema, target.Table)
	if err != nil {
		return err
	}
	if len(have.Data) == 0 {
		defs := []string{quote(rowID) + " VARCHAR NOT NULL PRIMARY KEY"}
		for _, col := range columns {
			defs = append(defs, quote(col)+" VARCHAR")
		}
		defs = append(defs, quote(exportedAt)+" TIMESTAMP_TZ")
		if _, err := c.run(ctx, "CREATE TABLE "+fq+" ("+strings.Join(defs, ", ")+")", 1); err != nil {
			return err
		}
	} else {
		existing := map[string]bool{}
		for _, r := range have.Data {
			if len(r) > 0 && r[0] != nil {
				existing[*r[0]] = true
			}
		}
		if !existing[rowID] {
			return fmt.Errorf("%s already exists and wasn't made by Dust (it has no %s column): pick another table name", res.Name, rowID)
		}
		for _, col := range columns {
			if !existing[col] {
				if _, err := c.run(ctx, "ALTER TABLE "+fq+" ADD COLUMN "+quote(col)+" VARCHAR", 1); err != nil {
					return err
				}
				res.Added = append(res.Added, col)
			}
		}
	}

	// A staging table with this export's rows, dropped however the export ends.
	suffix := make([]byte, 8)
	_, _ = rand.Read(suffix)
	stage := schema + "." + quote("DUST_STAGE_"+strings.ToUpper(hex.EncodeToString(suffix)))
	all := append([]string{rowID}, columns...)
	quoted := make([]string, len(all))
	defs := make([]string, len(all))
	for i, col := range all {
		quoted[i] = quote(col)
		defs[i] = quote(col) + " VARCHAR"
	}
	if _, err := c.run(ctx, "CREATE TRANSIENT TABLE "+stage+" ("+strings.Join(defs, ", ")+") DATA_RETENTION_TIME_IN_DAYS = 0", 1); err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, _ = c.run(cleanup, "DROP TABLE IF EXISTS "+stage, 1)
	}()
	if err := c.load(ctx, stage, quoted, rows); err != nil {
		return err
	}

	// One transaction: insert new rows, update changed ones, delete the ones gone from Dust.
	var sets, diffs []string
	for _, col := range columns {
		sets = append(sets, quote(col)+" = s."+quote(col))
		diffs = append(diffs, "t."+quote(col)+" IS DISTINCT FROM s."+quote(col))
	}
	merge := "MERGE INTO " + fq + " t USING " + stage + " s ON t." + quote(rowID) + " = s." + quote(rowID)
	if len(columns) > 0 {
		merge += " WHEN MATCHED AND (" + strings.Join(diffs, " OR ") + ") THEN UPDATE SET " + strings.Join(append(sets, quote(exportedAt)+" = CURRENT_TIMESTAMP()"), ", ")
	}
	values := make([]string, len(all))
	for i, col := range all {
		values[i] = "s." + quote(col)
	}
	merge += " WHEN NOT MATCHED THEN INSERT (" + strings.Join(append(quoted, quote(exportedAt)), ", ") + ") VALUES (" + strings.Join(append(values, "CURRENT_TIMESTAMP()"), ", ") + ")"
	del := "DELETE FROM " + fq + " WHERE " + quote(rowID) + " NOT IN (SELECT " + quote(rowID) + " FROM " + stage + ")"
	done, err := c.run(ctx, "BEGIN; "+merge+"; "+del+"; COMMIT", 4)
	if err != nil {
		return err
	}
	if len(done.StatementHandles) != 4 {
		return errors.New("Snowflake didn't run all four statements of the export")
	}
	m, err := c.result(ctx, done.StatementHandles[1])
	if err != nil {
		return err
	}
	d, err := c.result(ctx, done.StatementHandles[2])
	if err != nil {
		return err
	}
	res.Inserted, res.Updated, res.Deleted = m.Stats.Inserted, m.Stats.Updated, d.Stats.Deleted
	return nil
}

// load inserts rows into the stage, each statement carrying one JSON array of rows as a single bind.
func (c *Client) load(ctx context.Context, stage string, quoted []string, rows []pgexport.Row) error {
	limit := c.ChunkBytes
	if limit <= 0 {
		limit = 4 << 20
	}
	pick := make([]string, len(quoted))
	for i := range quoted {
		pick[i] = fmt.Sprintf("f.value[%d]::VARCHAR", i)
	}
	sql := "INSERT INTO " + stage + " (" + strings.Join(quoted, ", ") + ") SELECT " + strings.Join(pick, ", ") + " FROM TABLE(FLATTEN(INPUT => PARSE_JSON(?))) f"
	var buf bytes.Buffer
	n := 0
	flush := func() error {
		if n == 0 {
			return nil
		}
		buf.WriteByte(']')
		_, err := c.run(ctx, sql, 1, buf.String())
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
