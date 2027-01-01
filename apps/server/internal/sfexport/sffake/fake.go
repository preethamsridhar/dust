// Package sffake is a stand-in for Snowflake's SQL API (POST /api/v2/statements) for tests. It
// checks key-pair JWTs like Snowflake does and runs the statements Dust's export sends, keeping
// tables in memory. It understands only those statement shapes, and fails any other.
package sffake

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Account and User are who the stand-in lets in.
const (
	Account  = "acme-analytics"
	User     = "DUST_EXPORT"
	Database = "ANALYTICS"
)

// Table is a table: its column names in order and its rows by DUST_ROW_ID.
type Table struct {
	Columns []string
	Rows    map[string]map[string]*string
}

// Snowflake is the stand-in.
type Snowflake struct {
	Mu      sync.Mutex
	Schemas map[string]bool   // "DB.SCHEMA"
	Tables  map[string]*Table // "DB.SCHEMA.TABLE"
	// Statements is every statement run, in order.
	Statements []string
	// Async answers every statement with 202 first, as Snowflake does for slow ones.
	Async bool
	// Denied refuses to create anything, as a role without the grants would be.
	Denied bool
	// NoWarehouse answers DML as Snowflake does when the user has no default warehouse.
	NoWarehouse bool
	// Unavailable answers the next that many statement requests 503, as a busy service does.
	Unavailable int
	// Queries is the query string of every statement request, in order.
	Queries []string
	// Results are what a query returns, by its text; PartitionSize splits them into partitions
	// (0: one).
	Results       map[string]*QueryResult
	PartitionSize int
	partitions    map[string][][][]*string

	key     *rsa.PrivateKey
	results map[string]result
	pending map[string]bool
	n       int
	srv     *httptest.Server
}

type result struct {
	Status int
	Body   map[string]any
}

// New starts a stand-in for the test.
func New(t testing.TB) *Snowflake {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &Snowflake{Schemas: map[string]bool{}, Tables: map[string]*Table{}, key: key, results: map[string]result{}, pending: map[string]bool{}}
	f.srv = httptest.NewServer(f)
	t.Cleanup(f.srv.Close)
	return f
}

// URL is the stand-in's base URL (in place of https://<account>.snowflakecomputing.com).
func (f *Snowflake) URL() string { return f.srv.URL }

// KeyPEM is the user's private key, PKCS#8.
func (f *Snowflake) KeyPEM() string {
	der, _ := x509.MarshalPKCS8PrivateKey(f.key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// ConnURL is a connection to the stand-in's database.
func (f *Snowflake) ConnURL() string {
	return "snowflake://" + User + "@" + Account + "/" + Database + "?warehouse=EXPORT_WH"
}

// Fingerprint is the public key's SHA256 fingerprint, as DESC USER shows it.
func (f *Snowflake) Fingerprint() string {
	der, _ := x509.MarshalPKIXPublicKey(&f.key.PublicKey)
	sum := sha256.Sum256(der)
	return "SHA256:" + base64.StdEncoding.EncodeToString(sum[:])
}

func (f *Snowflake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(status int, body map[string]any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if !f.authorized(r) {
		reply(401, map[string]any{"code": "390144", "message": "JWT token is invalid."})
		return
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	switch {
	case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v2/statements/"):
		h := strings.TrimPrefix(r.URL.Path, "/api/v2/statements/")
		delete(f.pending, h) // done by the first time it is asked about
		if p := r.URL.Query().Get("partition"); p != "" && p != "0" {
			n, _ := strconv.Atoi(p)
			parts := f.partitions[h]
			if n < 1 || n >= len(parts) {
				reply(422, f.fail("partition out of range"))
				return
			}
			reply(200, map[string]any{"data": parts[n]})
			return
		}
		res, ok := f.results[h]
		if !ok {
			reply(404, map[string]any{"code": "000709", "message": "Statement not found"})
			return
		}
		reply(res.Status, res.Body)
	case r.Method == "POST" && r.URL.Path == "/api/v2/statements":
		f.Queries = append(f.Queries, r.URL.RawQuery)
		if f.Unavailable > 0 {
			f.Unavailable--
			reply(503, map[string]any{"code": "390400", "message": "Service unavailable"})
			return
		}
		var body struct {
			Statement  string                                  `json:"statement"`
			Database   string                                  `json:"database"`
			Warehouse  string                                  `json:"warehouse"`
			Bindings   map[string]struct{ Type, Value string } `json:"bindings"`
			Parameters map[string]string                       `json:"parameters"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			reply(400, map[string]any{"code": "391903", "message": "Unable to parse JSON request: " + err.Error()})
			return
		}
		var binds []string
		for i := 1; i <= len(body.Bindings); i++ {
			b, ok := body.Bindings[strconv.Itoa(i)]
			if !ok || b.Type != "TEXT" {
				reply(422, f.fail("bind variable "+strconv.Itoa(i)+" is missing or not TEXT"))
				return
			}
			binds = append(binds, b.Value)
		}
		stmts := splitStatements(body.Statement)
		var res result
		if len(stmts) > 1 {
			if body.Parameters["MULTI_STATEMENT_COUNT"] != strconv.Itoa(len(stmts)) {
				res = result{422, f.fail("Actual statement count " + strconv.Itoa(len(stmts)) + " did not match the desired statement count 1.")}
			} else {
				res = f.multi(stmts)
			}
		} else {
			res = f.exec(body.Statement, binds, body.Warehouse)
		}
		h := f.handle()
		res.Body["statementHandle"] = h
		f.results[h] = res
		if f.Async && res.Status == 200 {
			f.pending[h] = true
			reply(202, map[string]any{"code": "333334", "message": "Asynchronous execution in progress.", "statementHandle": h, "statementStatusUrl": "/api/v2/statements/" + h})
			return
		}
		reply(res.Status, res.Body)
	default:
		reply(404, map[string]any{"message": "not found"})
	}
}

func (f *Snowflake) authorized(r *http.Request) bool {
	if r.Header.Get("X-Snowflake-Authorization-Token-Type") != "KEYPAIR_JWT" {
		return false
	}
	raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return false
	}
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return false
	}
	var head struct{ Alg, Typ string }
	var claims struct {
		Iss, Sub string
		Iat, Exp int64
	}
	if decode(parts[0], &head) != nil || decode(parts[1], &claims) != nil || head.Alg != "RS256" {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&f.key.PublicKey, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	now := time.Now().Unix()
	who := strings.ToUpper(Account) + "." + strings.ToUpper(User)
	if claims.Sub != who || claims.Iss != who+"."+f.Fingerprint() || claims.Exp <= now || claims.Iat > now+60 {
		return false
	}
	return claims.Exp-claims.Iat <= 3600
}

func decode(part string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (f *Snowflake) handle() string {
	f.n++
	return fmt.Sprintf("01b2c3d4-0000-0000-0000-%012d", f.n)
}

func (f *Snowflake) fail(msg string) map[string]any {
	return map[string]any{"code": "002003", "sqlState": "02000", "message": msg}
}

func ok(extra map[string]any) result {
	body := map[string]any{"code": "090001", "sqlState": "00000", "message": "Statement executed successfully."}
	for k, v := range extra {
		body[k] = v
	}
	return result{200, body}
}

func stats(ins, upd, del int) map[string]any {
	return map[string]any{"stats": map[string]any{"numRowsInserted": ins, "numRowsUpdated": upd, "numRowsDeleted": del}}
}

// splitStatements splits on semicolons outside quotes.
func splitStatements(sql string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	for _, r := range sql {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == ';':
			if s := strings.TrimSpace(cur.String()); s != "" {
				out = append(out, s)
			}
			cur.Reset()
			continue
		}
		cur.WriteRune(r)
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

const id = `"(?:[^"]|"")+"`

var (
	reSchema  = regexp.MustCompile(`^CREATE SCHEMA IF NOT EXISTS (` + id + `)\.(` + id + `)$`)
	reColumns = regexp.MustCompile(`^SELECT "COLUMN_NAME" FROM (` + id + `)\."INFORMATION_SCHEMA"\."COLUMNS" WHERE "TABLE_SCHEMA" = \? AND "TABLE_NAME" = \? ORDER BY "ORDINAL_POSITION"$`)
	reCreate  = regexp.MustCompile(`^CREATE (TRANSIENT )?TABLE (` + id + `\.` + id + `\.` + id + `) \((.*)\)( DATA_RETENTION_TIME_IN_DAYS = 0)?$`)
	reAlter   = regexp.MustCompile(`^ALTER TABLE (` + id + `\.` + id + `\.` + id + `) ADD COLUMN (` + id + `) VARCHAR$`)
	reInsert  = regexp.MustCompile(`^INSERT INTO (` + id + `\.` + id + `\.` + id + `) \((.*)\) SELECT (.*) FROM TABLE\(FLATTEN\(INPUT => PARSE_JSON\(\?\)\)\) f$`)
	reMerge   = regexp.MustCompile(`^MERGE INTO (` + id + `\.` + id + `\.` + id + `) t USING (` + id + `\.` + id + `\.` + id + `) s ON t\."DUST_ROW_ID" = s\."DUST_ROW_ID"(?: WHEN MATCHED AND \((.*)\) THEN UPDATE SET (.*))? WHEN NOT MATCHED THEN INSERT \((.*)\) VALUES \((.*)\)$`)
	reDelete  = regexp.MustCompile(`^DELETE FROM (` + id + `\.` + id + `\.` + id + `) WHERE "DUST_ROW_ID" NOT IN \(SELECT "DUST_ROW_ID" FROM (` + id + `\.` + id + `\.` + id + `)\)$`)
	reDrop    = regexp.MustCompile(`^DROP TABLE IF EXISTS (` + id + `\.` + id + `\.` + id + `)$`)
	reIdent   = regexp.MustCompile(id)
	// Unquoted words where Snowflake wants identifiers: reserved ones fail.
	reBare = regexp.MustCompile(`(?i)\b(?:t|s)\.(order|select|from|where|group|table)\b`)
)

// unquote turns "A"."B" into A.B.
func unquote(fq string) string {
	parts := reIdent.FindAllString(fq, -1)
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(p[1:len(p)-1], `""`, `"`)
	}
	return strings.Join(parts, ".")
}

func names(list string) []string {
	var out []string
	for _, m := range reIdent.FindAllString(list, -1) {
		out = append(out, unquote(m))
	}
	return out
}

func (f *Snowflake) exec(sql string, binds []string, warehouse string) result {
	f.Statements = append(f.Statements, sql)
	if res, ok := f.query(sql); ok {
		return res
	}
	if reBare.MatchString(sql) {
		return result{422, f.fail("SQL compilation error: syntax error: unexpected reserved word")}
	}
	if m := reSchema.FindStringSubmatch(sql); m != nil {
		key := unquote(m[1]) + "." + unquote(m[2])
		if f.Denied && !f.Schemas[key] {
			return result{422, f.fail("SQL access control error: Insufficient privileges to operate on database '" + unquote(m[1]) + "'")}
		}
		f.Schemas[key] = true
		return ok(nil)
	}
	if m := reColumns.FindStringSubmatch(sql); m != nil {
		if len(binds) != 2 {
			return result{422, f.fail("missing bind variables")}
		}
		var data [][]string
		if t := f.Tables[unquote(m[1])+"."+binds[0]+"."+binds[1]]; t != nil {
			for _, c := range t.Columns {
				data = append(data, []string{c})
			}
		}
		return ok(map[string]any{"data": data})
	}
	if m := reCreate.FindStringSubmatch(sql); m != nil {
		key := unquote(m[2])
		if f.Denied {
			return result{422, f.fail("SQL access control error: Insufficient privileges to operate on schema")}
		}
		if f.Tables[key] != nil {
			return result{422, f.fail("SQL compilation error: Object '" + key + "' already exists.")}
		}
		if !f.Schemas[key[:strings.LastIndex(key, ".")]] {
			return result{422, f.fail("SQL compilation error: Schema does not exist or not authorized.")}
		}
		f.Tables[key] = &Table{Columns: names(m[3]), Rows: map[string]map[string]*string{}}
		return ok(nil)
	}
	if m := reAlter.FindStringSubmatch(sql); m != nil {
		t := f.Tables[unquote(m[1])]
		if t == nil {
			return result{422, f.fail("Table does not exist")}
		}
		t.Columns = append(t.Columns, unquote(m[2]))
		return ok(nil)
	}
	if m := reInsert.FindStringSubmatch(sql); m != nil {
		if f.NoWarehouse || warehouse == "" {
			return result{422, f.fail("No active warehouse selected in the current session.  Select an active warehouse with the 'use warehouse' command.")}
		}
		t := f.Tables[unquote(m[1])]
		if t == nil || len(binds) != 1 {
			return result{422, f.fail("Table does not exist")}
		}
		cols := names(m[2])
		var rows [][]*string
		if err := json.Unmarshal([]byte(binds[0]), &rows); err != nil {
			return result{422, f.fail("Error parsing JSON: " + err.Error())}
		}
		for i, c := range strings.Split(m[3], ", ") {
			if c != fmt.Sprintf("f.value[%d]::VARCHAR", i) {
				return result{422, f.fail("unexpected select list " + m[3])}
			}
		}
		for _, r := range rows {
			if len(r) != len(cols) || r[0] == nil {
				return result{422, f.fail("bad row")}
			}
			row := map[string]*string{}
			for i, c := range cols {
				row[c] = r[i]
			}
			t.Rows[*r[0]] = row
		}
		return ok(stats(len(rows), 0, 0))
	}
	if m := reDrop.FindStringSubmatch(sql); m != nil {
		delete(f.Tables, unquote(m[1]))
		return ok(nil)
	}
	return result{422, f.fail("the stand-in doesn't know this statement: " + sql)}
}

// multi runs BEGIN; MERGE ...; DELETE ...; COMMIT as one transaction.
func (f *Snowflake) multi(stmts []string) result {
	f.Statements = append(f.Statements, strings.Join(stmts, "; "))
	if len(stmts) != 4 || stmts[0] != "BEGIN" || stmts[3] != "COMMIT" {
		return result{422, f.fail("the stand-in runs only BEGIN; MERGE; DELETE; COMMIT")}
	}
	for _, s := range stmts {
		if reBare.MatchString(s) {
			return result{422, f.fail("SQL compilation error: syntax error: unexpected reserved word")}
		}
	}
	mm := reMerge.FindStringSubmatch(stmts[1])
	dm := reDelete.FindStringSubmatch(stmts[2])
	if mm == nil || dm == nil || unquote(mm[1]) != unquote(dm[1]) || unquote(mm[2]) != unquote(dm[2]) {
		return result{422, f.fail("unexpected MERGE or DELETE: " + stmts[1] + " / " + stmts[2])}
	}
	target, stage := f.Tables[unquote(mm[1])], f.Tables[unquote(mm[2])]
	if target == nil || stage == nil {
		return result{422, f.fail("Table does not exist")}
	}
	insertCols := names(mm[5])
	have := map[string]bool{}
	for _, c := range target.Columns {
		have[c] = true
	}
	for _, c := range insertCols {
		if !have[c] {
			return result{422, f.fail("invalid identifier '" + c + "'")}
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	ins, upd, del := 0, 0, 0
	for rid, srow := range stage.Rows {
		trow := target.Rows[rid]
		if trow == nil {
			row := map[string]*string{}
			for _, c := range insertCols {
				if c == "DUST_EXPORTED_AT" {
					row[c] = &now
				} else {
					row[c] = srow[c]
				}
			}
			target.Rows[rid] = row
			ins++
			continue
		}
		if mm[3] == "" {
			continue
		}
		changed := false
		for _, c := range names(mm[4]) {
			if c == "DUST_EXPORTED_AT" {
				continue
			}
			a, b := trow[c], srow[c]
			if (a == nil) != (b == nil) || (a != nil && *a != *b) {
				changed = true
			}
		}
		if changed {
			for _, c := range names(mm[4]) {
				if c == "DUST_EXPORTED_AT" {
					trow[c] = &now
				} else {
					trow[c] = srow[c]
				}
			}
			upd++
		}
	}
	for rid := range target.Rows {
		if stage.Rows[rid] == nil {
			delete(target.Rows, rid)
			del++
		}
	}
	handles := make([]string, 4)
	for i, r := range []result{ok(nil), ok(stats(ins, upd, 0)), ok(stats(0, 0, del)), ok(nil)} {
		handles[i] = f.handle()
		r.Body["statementHandle"] = handles[i]
		f.results[handles[i]] = r
	}
	return ok(map[string]any{"statementHandles": handles})
}

// Column is a query result's column: its name and Snowflake type (text, fixed, boolean, date,
// timestamp_ntz, ...).
type Column struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// QueryResult is what a query returns.
type QueryResult struct {
	Columns []Column
	Rows    [][]*string
}

var reExplain = regexp.MustCompile(`(?s)^EXPLAIN SELECT \* FROM \(\n(.*)\n\)$`)

// query answers EXPLAIN SELECT * FROM (q), which compiles only when q is a query, and a query in
// Results, its first partition with the metadata of all of them.
func (f *Snowflake) query(sql string) (result, bool) {
	if m := reExplain.FindStringSubmatch(sql); m != nil {
		q := strings.TrimSpace(m[1])
		word := strings.ToUpper(strings.Fields(q + " x")[0])
		switch {
		case len(splitStatements(q)) > 1:
			return result{422, f.fail("SQL compilation error: syntax error line 1 at position 30 unexpected ';'.")}, true
		case word != "SELECT" && word != "WITH":
			return result{422, f.fail("SQL compilation error: syntax error line 1 at position 22 unexpected '" + word + "'.")}, true
		case f.Results[q] == nil:
			return result{422, f.fail("SQL compilation error: error line 1 at position 7 invalid identifier 'NOPE'")}, true
		}
		return ok(map[string]any{"data": [][]string{{"GlobalStats", "", "", "1", "1", "1024"}}}), true
	}
	res := f.Results[sql]
	if res == nil {
		return result{}, false
	}
	size := f.PartitionSize
	if size <= 0 {
		size = max(len(res.Rows), 1)
	}
	var parts [][][]*string
	var info []map[string]any
	for start := 0; start < len(res.Rows) || start == 0; start += size {
		part := res.Rows[start:min(start+size, len(res.Rows))]
		parts = append(parts, part)
		info = append(info, map[string]any{"rowCount": len(part)})
		if len(res.Rows) == 0 {
			break
		}
	}
	if f.partitions == nil {
		f.partitions = map[string][][][]*string{}
	}
	f.partitions[fmt.Sprintf("01b2c3d4-0000-0000-0000-%012d", f.n+1)] = parts // the handle this statement gets
	return ok(map[string]any{
		"resultSetMetaData": map[string]any{"numRows": len(res.Rows), "format": "jsonv2", "rowType": res.Columns, "partitionInfo": info},
		"data":              parts[0],
	}), true
}
