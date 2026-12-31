// Package dbxfake is a stand-in Databricks SQL warehouse for tests: it answers the Statement
// Execution API for the statements Dust sends, keeping tables in memory.
package dbxfake

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
)

// Token is the access token the fake accepts.
const Token = "dapi-fake-token"

// Warehouse is the warehouse id the fake answers for.
const Warehouse = "abc123def456"

type table struct {
	cols []string
	rows map[string][]*string // by the first column's value
}

// Databricks is the fake. Lock Mu to read its fields while it serves.
type Databricks struct {
	Mu sync.Mutex
	// Statements are the statements run, in order.
	Statements []string
	// Pending makes each statement answer PENDING first, to be asked about again.
	Pending bool
	// Fail makes a statement containing the key fail with the value as its message.
	Fail map[string]string

	srv     *httptest.Server
	tables  map[string]*table
	pending map[string]map[string]any
	n       int
}

// New starts the fake; it stops when the test ends.
func New(t testing.TB) *Databricks {
	f := &Databricks{tables: map[string]*table{}, pending: map[string]map[string]any{}, Fail: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// URL is the fake's base URL.
func (f *Databricks) URL() string { return f.srv.URL }

// ConnURL is a connection for the fake's warehouse, in the catalog given.
func (f *Databricks) ConnURL(catalog string) string {
	return "https://dbc-fake.cloud.databricks.example/sql/1.0/warehouses/" + Warehouse + "?catalog=" + catalog
}

// Table is a table's columns and rows (sorted by the first column), or nil.
func (f *Databricks) Table(name string) ([]string, [][]*string) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	t := f.tables[strings.ToLower(name)]
	if t == nil {
		return nil, nil
	}
	var ids []string
	for id := range t.rows {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := [][]*string{}
	for _, id := range ids {
		out = append(out, t.rows[id])
	}
	return append([]string{}, t.cols...), out
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *Databricks) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+Token {
		write(w, 401, map[string]any{"error_code": "UNAUTHENTICATED", "message": "Invalid access token."})
		return
	}
	f.Mu.Lock()
	defer f.Mu.Unlock()
	if r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/2.0/sql/statements/") {
		id := strings.TrimPrefix(r.URL.Path, "/api/2.0/sql/statements/")
		if res, ok := f.pending[id]; ok {
			delete(f.pending, id)
			write(w, 200, res)
			return
		}
		write(w, 404, map[string]any{"error_code": "NOT_FOUND", "message": "statement not found"})
		return
	}
	if r.Method != "POST" || r.URL.Path != "/api/2.0/sql/statements" {
		write(w, 404, map[string]any{"error_code": "ENDPOINT_NOT_FOUND", "message": "no such endpoint"})
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Statement   string `json:"statement"`
		WarehouseID string `json:"warehouse_id"`
		Parameters  []struct {
			Name  string  `json:"name"`
			Value *string `json:"value"`
		} `json:"parameters"`
	}
	if json.Unmarshal(raw, &req) != nil || req.WarehouseID != Warehouse {
		write(w, 400, map[string]any{"error_code": "INVALID_PARAMETER_VALUE", "message": "no such warehouse"})
		return
	}
	params := map[string]string{}
	for _, p := range req.Parameters {
		if p.Value != nil {
			params[p.Name] = *p.Value
		}
	}
	f.Statements = append(f.Statements, req.Statement)
	f.n++
	id := fmt.Sprintf("stmt-%d", f.n)
	res := f.run(req.Statement, params)
	res["statement_id"] = id
	if f.Pending {
		f.pending[id] = res
		write(w, 200, map[string]any{"statement_id": id, "status": map[string]any{"state": "PENDING"}})
		return
	}
	write(w, 200, res)
}

var (
	ident     = "`(?:[^`]|``)+`"
	name      = "(" + ident + "(?:\\." + ident + ")*)"
	reCreate  = regexp.MustCompile(`^CREATE TABLE ` + name + ` \((.*)\)$`)
	reAlter   = regexp.MustCompile(`^ALTER TABLE ` + name + ` ADD COLUMNS \((.*)\)$`)
	reInsert  = regexp.MustCompile(`^INSERT INTO ` + name + ` \((.*?)\) SELECT .* FROM \(SELECT explode\(from_json\(:rows, 'ARRAY<ARRAY<STRING>>'\)\) AS r\)$`)
	reMerge   = regexp.MustCompile(`^MERGE INTO ` + name + ` t USING ` + name + ` s ON `)
	reDrop    = regexp.MustCompile(`^DROP TABLE IF EXISTS ` + name + `$`)
	reColumns = regexp.MustCompile("^SELECT column_name FROM " + ident + "\\.information_schema\\.columns WHERE table_schema = :schema AND table_name = :table ORDER BY ordinal_position$")
	reCatalog = regexp.MustCompile("^SELECT column_name FROM (" + ident + ")\\.information_schema")
	reIdent   = regexp.MustCompile(ident)
)

func unquote(s string) string {
	parts := reIdent.FindAllString(s, -1)
	for i, p := range parts {
		parts[i] = strings.ToLower(strings.ReplaceAll(p[1:len(p)-1], "``", "`"))
	}
	return strings.Join(parts, ".")
}

func colsOf(defs string) []string {
	var out []string
	for _, d := range strings.Split(defs, ", ") {
		out = append(out, unquote(reIdent.FindString(d)))
	}
	return out
}

func failed(msg string) map[string]any {
	return map[string]any{"status": map[string]any{"state": "FAILED", "error": map[string]any{"error_code": "BAD_REQUEST", "message": msg}}}
}

func done(cols []string, rows [][]*string) map[string]any {
	cs := []map[string]any{}
	for i, c := range cols {
		cs = append(cs, map[string]any{"name": c, "type_name": "STRING", "position": i})
	}
	if rows == nil {
		rows = [][]*string{}
	}
	return map[string]any{"status": map[string]any{"state": "SUCCEEDED"},
		"manifest": map[string]any{"format": "JSON_ARRAY", "schema": map[string]any{"column_count": len(cols), "columns": cs}, "total_row_count": len(rows), "total_chunk_count": 1},
		"result":   map[string]any{"chunk_index": 0, "row_offset": 0, "row_count": len(rows), "data_array": rows}}
}

func str(v string) *string { return &v }

func (f *Databricks) run(sql string, params map[string]string) map[string]any {
	for k, msg := range f.Fail {
		if strings.Contains(sql, k) {
			return failed(msg)
		}
	}
	switch {
	case strings.HasPrefix(sql, "CREATE SCHEMA IF NOT EXISTS "):
		return done(nil, nil)
	case reColumns.MatchString(sql):
		cat := unquote(reCatalog.FindStringSubmatch(sql)[1])
		t := f.tables[cat+"."+strings.ToLower(params["schema"])+"."+strings.ToLower(params["table"])]
		var rows [][]*string
		if t != nil {
			for _, c := range t.cols {
				rows = append(rows, []*string{str(c)})
			}
		}
		return done([]string{"column_name"}, rows)
	case reCreate.MatchString(sql):
		m := reCreate.FindStringSubmatch(sql)
		n := unquote(m[1])
		if f.tables[n] != nil {
			return failed("[TABLE_OR_VIEW_ALREADY_EXISTS] Cannot create table " + n)
		}
		f.tables[n] = &table{cols: colsOf(m[2]), rows: map[string][]*string{}}
		return done(nil, nil)
	case reAlter.MatchString(sql):
		m := reAlter.FindStringSubmatch(sql)
		t := f.tables[unquote(m[1])]
		t.cols = append(t.cols, colsOf(m[2])...)
		for id, r := range t.rows {
			t.rows[id] = append(r, make([]*string, len(colsOf(m[2])))...)
		}
		return done(nil, nil)
	case reInsert.MatchString(sql):
		m := reInsert.FindStringSubmatch(sql)
		t := f.tables[unquote(m[1])]
		var rows [][]*string
		if err := json.Unmarshal([]byte(params["rows"]), &rows); err != nil {
			return failed("[INVALID_JSON] " + err.Error())
		}
		for _, r := range rows {
			t.rows[*r[0]] = r
		}
		return done([]string{"num_affected_rows", "num_inserted_rows"}, [][]*string{{str(fmt.Sprint(len(rows))), str(fmt.Sprint(len(rows)))}})
	case reMerge.MatchString(sql):
		m := reMerge.FindStringSubmatch(sql)
		dst, src := f.tables[unquote(m[1])], f.tables[unquote(m[2])]
		var ins, upd, del int
		at := map[string]int{}
		for i, c := range src.cols {
			at[c] = i
		}
		for id, s := range src.rows {
			next := make([]*string, len(dst.cols))
			for i, c := range dst.cols {
				if j, ok := at[c]; ok {
					next[i] = s[j]
				}
			}
			next[len(dst.cols)-1] = str("2026-12-31T00:00:00Z")
			old, ok := dst.rows[id]
			if !ok {
				ins++
				dst.rows[id] = next
				continue
			}
			changed := false
			for i := range dst.cols[:len(dst.cols)-1] {
				if (old[i] == nil) != (next[i] == nil) || (old[i] != nil && *old[i] != *next[i]) {
					changed = true
				}
			}
			if changed {
				upd++
				dst.rows[id] = next
			}
		}
		for id := range dst.rows {
			if _, ok := src.rows[id]; !ok {
				del++
				delete(dst.rows, id)
			}
		}
		n := func(v int) *string { return str(fmt.Sprint(v)) }
		return done([]string{"num_affected_rows", "num_updated_rows", "num_deleted_rows", "num_inserted_rows"}, [][]*string{{n(ins + upd + del), n(upd), n(del), n(ins)}})
	case reDrop.MatchString(sql):
		delete(f.tables, unquote(reDrop.FindStringSubmatch(sql)[1]))
		return done(nil, nil)
	}
	return failed("[PARSE_SYNTAX_ERROR] the fake doesn't know: " + sql)
}
