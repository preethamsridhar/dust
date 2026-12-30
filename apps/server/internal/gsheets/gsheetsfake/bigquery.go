package gsheetsfake

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// BQField is a BigQuery column.
type BQField struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Mode string `json:"mode,omitempty"`
}

// BQTable is a BigQuery table in the fake: its schema and rows by dust_row_id.
type BQTable struct {
	Fields     []BQField
	Rows       map[string]map[string]any
	Expiration string
}

// keywords are a few of BigQuery's reserved words.
var keywords = map[string]bool{"order": true, "from": true, "select": true, "group": true, "by": true, "limit": true, "to": true, "end": true}

// unquotedKeyword is a stage column named after a keyword and used unquoted in q, or "".
func unquotedKeyword(q string, fields []BQField) string {
	for _, fl := range fields {
		if keywords[fl.Name] && regexp.MustCompile(`(?i)\b`+fl.Name+`\b`).MatchString(strings.ReplaceAll(q, "`"+fl.Name+"`", "")) {
			return fl.Name
		}
	}
	return ""
}

type bqJob struct {
	done     bool
	gets     int
	errorMsg string
	dml      map[string]string
}

// BigQueryURL is where a BigQuery client should point.
func (f *Google) BigQueryURL() string { return f.URL + "/bigquery" }

// BQ is the fake's BigQuery: datasets (name -> location) and tables ("dataset.table").
func (f *Google) bq() {
	if f.BQTables == nil {
		f.BQTables = map[string]*BQTable{}
		f.BQDatasets = map[string]string{}
		f.bqJobs = map[string]*bqJob{}
	}
}

var (
	bqPath  = regexp.MustCompile(`^/bigquery(/upload)?/bigquery/v2/projects/([^/]+)(/.*)?$`)
	bqMerge = regexp.MustCompile("(?s)^MERGE `([^`]+)` T USING `([^`]+)` S ON T\\.dust_row_id = S\\.dust_row_id")
)

func bqError(w http.ResponseWriter, status int, msg string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": status, "message": msg}})
}

// bigquery serves the BigQuery API calls an export makes. f.Mu is held.
func (f *Google) bigquery(w http.ResponseWriter, r *http.Request) {
	f.bq()
	auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !f.valid[auth] {
		bqError(w, 401, "Request had invalid authentication credentials.")
		return
	}
	if f.BQRateLimited {
		w.WriteHeader(403)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": 403, "message": "Too many table update operations for this table.",
			"errors": []any{map[string]any{"reason": "rateLimitExceeded"}}}})
		return
	}
	if f.BQDenied {
		bqError(w, 403, "Access Denied: Project "+Project+": User does not have bigquery.jobs.create permission in project "+Project+".")
		return
	}
	m := bqPath.FindStringSubmatch(r.URL.Path)
	if m == nil || m[2] != Project {
		bqError(w, 404, "Not found: Project "+m[2])
		return
	}
	upload, rest := m[1] != "", m[3]
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	switch {
	case upload && rest == "/jobs" && r.Method == "POST":
		f.bqStartUpload(w, r)
	case upload && strings.HasPrefix(rest, "/sessions/") && r.Method == "PUT":
		f.bqLoad(w, r, strings.TrimPrefix(rest, "/sessions/"))
	case rest == "/jobs" && r.Method == "POST":
		f.bqQuery(w, r)
	case rest == "/queries" && r.Method == "POST":
		f.bqRunQuery(w, r)
	case len(parts) == 2 && parts[0] == "queries" && r.Method == "GET":
		f.bqQueryResults(w, r, parts[1])
	case len(parts) == 2 && parts[0] == "jobs" && r.Method == "GET":
		j, ok := f.bqJobs[parts[1]]
		if !ok {
			bqError(w, 404, "Not found: Job "+parts[1])
			return
		}
		j.gets++
		if j.gets >= 1 {
			j.done = true
		}
		f.writeJob(w, parts[1], j)
	case len(parts) == 2 && parts[0] == "datasets" && r.Method == "GET":
		loc, ok := f.BQDatasets[parts[1]]
		if !ok {
			bqError(w, 404, "Not found: Dataset "+Project+":"+parts[1])
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"datasetReference": map[string]any{"projectId": Project, "datasetId": parts[1]}, "location": loc})
	case len(parts) == 1 && parts[0] == "datasets" && r.Method == "POST":
		var body struct {
			Ref struct {
				DatasetID string `json:"datasetId"`
			} `json:"datasetReference"`
			Location string `json:"location"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Location == "" {
			body.Location = "US"
		}
		f.BQDatasets[body.Ref.DatasetID] = body.Location
		_ = json.NewEncoder(w).Encode(map[string]any{"location": body.Location})
	case len(parts) == 3 && parts[0] == "datasets" && parts[2] == "tables" && r.Method == "POST":
		var body struct {
			Ref struct {
				TableID string `json:"tableId"`
			} `json:"tableReference"`
			Schema struct {
				Fields []BQField `json:"fields"`
			} `json:"schema"`
			Expiration string `json:"expirationTime"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		key := parts[1] + "." + body.Ref.TableID
		if _, ok := f.BQDatasets[parts[1]]; !ok {
			bqError(w, 404, "Not found: Dataset "+parts[1])
			return
		}
		if _, ok := f.BQTables[key]; ok {
			bqError(w, 409, "Already Exists: Table "+key)
			return
		}
		f.BQTables[key] = &BQTable{Fields: body.Schema.Fields, Rows: map[string]map[string]any{}, Expiration: body.Expiration}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": key})
	case len(parts) == 4 && parts[0] == "datasets" && parts[2] == "tables":
		key := parts[1] + "." + parts[3]
		t, ok := f.BQTables[key]
		if !ok {
			bqError(w, 404, "Not found: Table "+Project+":"+key)
			return
		}
		switch r.Method {
		case "GET":
			_ = json.NewEncoder(w).Encode(map[string]any{"schema": map[string]any{"fields": t.Fields}})
		case "DELETE":
			delete(f.BQTables, key)
			w.WriteHeader(204)
		case "PATCH":
			var body struct {
				Schema struct {
					Fields []BQField `json:"fields"`
				} `json:"schema"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			// Like BigQuery: columns can be added, never dropped or changed.
			if len(body.Schema.Fields) < len(t.Fields) {
				bqError(w, 400, "Provided Schema does not match Table: field missing")
				return
			}
			for i, fl := range t.Fields {
				if body.Schema.Fields[i] != fl {
					bqError(w, 400, "Provided Schema does not match Table: field "+fl.Name+" changed")
					return
				}
			}
			t.Fields = body.Schema.Fields
			_ = json.NewEncoder(w).Encode(map[string]any{"schema": map[string]any{"fields": t.Fields}})
		default:
			bqError(w, 405, "no")
		}
	default:
		bqError(w, 404, "no route "+r.Method+" "+r.URL.Path)
	}
}

func (f *Google) newJob(j *bqJob) string {
	id := "job_" + strconv.Itoa(len(f.bqJobs)+1)
	f.bqJobs[id] = j
	return id
}

func (f *Google) writeJob(w http.ResponseWriter, id string, j *bqJob) {
	state := "RUNNING"
	status := map[string]any{"state": state}
	if j.done {
		status["state"] = "DONE"
		if j.errorMsg != "" {
			status["errorResult"] = map[string]any{"reason": "invalidQuery", "message": j.errorMsg}
		}
	}
	out := map[string]any{"jobReference": map[string]any{"projectId": Project, "jobId": id, "location": "US"}, "status": status}
	if j.done && j.dml != nil {
		out["statistics"] = map[string]any{"query": map[string]any{"dmlStats": j.dml}}
	}
	_ = json.NewEncoder(w).Encode(out)
}

// bqStartUpload starts a resumable upload of a load job: its configuration now, its data later
// (PUT to the session the Location header names).
func (f *Google) bqStartUpload(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("uploadType") != "resumable" {
		bqError(w, 400, "uploadType must be resumable")
		return
	}
	raw, _ := io.ReadAll(r.Body)
	if f.bqUploads == nil {
		f.bqUploads = map[string][]byte{}
	}
	id := strconv.Itoa(len(f.bqUploads) + 1)
	f.bqUploads[id] = raw
	w.Header().Set("Location", f.URL+"/bigquery/upload/bigquery/v2/projects/"+Project+"/sessions/"+id)
	w.WriteHeader(200)
}

// bqLoad takes a load job's data, newline-delimited JSON rows, for the session it was started in.
func (f *Google) bqLoad(w http.ResponseWriter, r *http.Request, session string) {
	meta, ok := f.bqUploads[session]
	if !ok {
		bqError(w, 404, "no such upload session")
		return
	}
	delete(f.bqUploads, session)
	var job struct {
		Configuration struct {
			Load struct {
				Dest struct {
					DatasetID string `json:"datasetId"`
					TableID   string `json:"tableId"`
				} `json:"destinationTable"`
				SourceFormat string `json:"sourceFormat"`
				Write        string `json:"writeDisposition"`
			} `json:"load"`
		} `json:"configuration"`
	}
	_ = json.Unmarshal(meta, &job)
	load := job.Configuration.Load
	t, ok := f.BQTables[load.Dest.DatasetID+"."+load.Dest.TableID]
	if !ok || load.SourceFormat != "NEWLINE_DELIMITED_JSON" || load.Write != "WRITE_TRUNCATE" {
		bqError(w, 400, fmt.Sprintf("bad load: %+v", load))
		return
	}
	t.Rows = map[string]map[string]any{}
	sc := bufio.NewScanner(io.LimitReader(r.Body, 64<<20))
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		var row map[string]any
		if json.Unmarshal(sc.Bytes(), &row) != nil {
			bqError(w, 400, "bad JSON row")
			return
		}
		id, _ := row["dust_row_id"].(string)
		t.Rows[id] = row
	}
	f.writeJob(w, f.newJob(&bqJob{done: true}), &bqJob{done: true})
}

// bqQuery runs the MERGE an export sends: update matched rows, insert new ones, delete the rest.
func (f *Google) bqQuery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Configuration struct {
			DryRun bool `json:"dryRun"`
			Query  struct {
				Query  string `json:"query"`
				Legacy bool   `json:"useLegacySql"`
			} `json:"query"`
		} `json:"configuration"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	q := body.Configuration.Query.Query
	if body.Configuration.DryRun {
		f.bqDryRun(w, q)
		return
	}
	f.BQQueries = append(f.BQQueries, q)
	m := bqMerge.FindStringSubmatch(q)
	j := &bqJob{}
	switch {
	case body.Configuration.Query.Legacy:
		j.errorMsg = "legacy SQL"
	case m == nil || !strings.Contains(q, "WHEN NOT MATCHED BY SOURCE THEN DELETE"):
		j.errorMsg = "not the MERGE an export sends"
	default:
		target, stage := f.BQTables[strings.TrimPrefix(m[1], Project+".")], f.BQTables[strings.TrimPrefix(m[2], Project+".")]
		if target == nil || stage == nil {
			j.errorMsg = "Not found: Table " + m[1]
			break
		}
		// Like BigQuery's parser: a column named after a keyword is only a column when quoted.
		if bad := unquotedKeyword(q, stage.Fields); bad != "" {
			j.errorMsg = "Syntax error: Unexpected keyword " + strings.ToUpper(bad)
			break
		}
		ins, upd, del := 0, 0, 0
		for id, row := range stage.Rows {
			out := map[string]any{"dust_exported_at": "now"}
			for k, v := range row {
				out[k] = v
			}
			if _, ok := target.Rows[id]; ok {
				upd++
			} else {
				ins++
			}
			target.Rows[id] = out
		}
		for id := range target.Rows {
			if _, ok := stage.Rows[id]; !ok {
				delete(target.Rows, id)
				del++
			}
		}
		j.dml = map[string]string{"insertedRowCount": strconv.Itoa(ins), "updatedRowCount": strconv.Itoa(upd), "deletedRowCount": strconv.Itoa(del)}
	}
	f.writeJob(w, f.newJob(j), j)
}

// BQResult is a query's answer: its columns and rows (a value is a string, nil, or for a
// REPEATED column a list of {"v": ...}).
type BQResult struct {
	Fields []BQField
	Rows   [][]any
}

type bqQueryJob struct {
	res  *BQResult
	gets int
}

// bqText is a query as BigQuery sees one statement: without a trailing ;.
func bqText(q string) string {
	return strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(q), ";"))
}

// bqStatementType is what a dry run says a query is.
func bqStatementType(q string) string {
	q = bqText(q)
	if strings.Contains(q, ";") {
		return "SCRIPT"
	}
	word := strings.ToUpper(strings.Fields(q + " x")[0])
	if word == "CREATE" && strings.Contains(strings.ToUpper(q), " AS SELECT") {
		return "CREATE_TABLE_AS_SELECT"
	}
	return word
}

func (f *Google) bqUnrecognized(w http.ResponseWriter, q string) {
	w.WriteHeader(400)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": 400, "message": "Unrecognized name: " + q,
		"errors": []any{map[string]any{"reason": "invalidQuery"}}}})
}

// bqDryRun checks a query without running it, as a dry-run job does.
func (f *Google) bqDryRun(w http.ResponseWriter, q string) {
	q = bqText(q)
	f.BQDryRuns = append(f.BQDryRuns, q)
	kind := bqStatementType(q)
	if kind == "SELECT" && f.BQResults[q] == nil {
		f.bqUnrecognized(w, q)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"configuration": map[string]any{"dryRun": true},
		"status":        map[string]any{"state": "DONE"},
		"statistics":    map[string]any{"totalBytesProcessed": "1024", "query": map[string]any{"statementType": kind, "totalBytesProcessed": "1024"}},
	})
}

// bqRunQuery is jobs.query: the first page of results, or a job still running when BQSlow.
func (f *Google) bqRunQuery(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Query         string `json:"query"`
		Legacy        *bool  `json:"useLegacySql"`
		MaxResults    int    `json:"maxResults"`
		FormatOptions struct {
			Int64Timestamp bool `json:"useInt64Timestamp"`
		} `json:"formatOptions"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	q := bqText(body.Query)
	if body.Legacy == nil || *body.Legacy {
		bqError(w, 400, "legacy SQL")
		return
	}
	res := f.BQResults[q]
	if res == nil {
		f.bqUnrecognized(w, q)
		return
	}
	f.BQRan = append(f.BQRan, q)
	if f.bqQueryJobs == nil {
		f.bqQueryJobs = map[string]*bqQueryJob{}
	}
	id := "query_" + strconv.Itoa(len(f.bqQueryJobs)+1)
	f.bqQueryJobs[id] = &bqQueryJob{res: res}
	if f.BQSlow {
		_ = json.NewEncoder(w).Encode(map[string]any{"jobReference": map[string]any{"projectId": Project, "jobId": id, "location": "US"}, "jobComplete": false})
		return
	}
	f.bqPage(w, id, res, 0, body.MaxResults, body.FormatOptions.Int64Timestamp)
}

// bqQueryResults is jobs.getQueryResults: the page after pageToken.
func (f *Google) bqQueryResults(w http.ResponseWriter, r *http.Request, id string) {
	j := f.bqQueryJobs[id]
	if j == nil {
		bqError(w, 404, "Not found: Job "+id)
		return
	}
	j.gets++
	if f.BQSlow && j.gets < 2 {
		_ = json.NewEncoder(w).Encode(map[string]any{"jobReference": map[string]any{"projectId": Project, "jobId": id, "location": "US"}, "jobComplete": false})
		return
	}
	start, _ := strconv.Atoi(r.URL.Query().Get("pageToken"))
	max, _ := strconv.Atoi(r.URL.Query().Get("maxResults"))
	f.bqPage(w, id, j.res, start, max, r.URL.Query().Get("formatOptions.useInt64Timestamp") == "true")
}

func (f *Google) bqPage(w http.ResponseWriter, id string, res *BQResult, start, max int, int64Timestamps bool) {
	size := len(res.Rows)
	if max > 0 {
		size = max
	}
	if f.BQPageSize > 0 && f.BQPageSize < size {
		size = f.BQPageSize
	}
	end := min(start+size, len(res.Rows))
	rows := []any{}
	for _, row := range res.Rows[start:end] {
		cells := make([]any, len(row))
		for i, v := range row {
			if s, ok := v.(string); ok && res.Fields[i].Type == "TIMESTAMP" && !int64Timestamps {
				micros, _ := strconv.ParseFloat(s, 64)
				v = strconv.FormatFloat(micros/1e6, 'E', -1, 64)
			}
			cells[i] = map[string]any{"v": v}
		}
		rows = append(rows, map[string]any{"f": cells})
	}
	out := map[string]any{
		"jobReference": map[string]any{"projectId": Project, "jobId": id, "location": "US"},
		"jobComplete":  true,
		"schema":       map[string]any{"fields": res.Fields},
		"totalRows":    strconv.Itoa(len(res.Rows)),
		"rows":         rows,
	}
	if end < len(res.Rows) {
		out["pageToken"] = strconv.Itoa(end)
	}
	_ = json.NewEncoder(w).Encode(out)
}
