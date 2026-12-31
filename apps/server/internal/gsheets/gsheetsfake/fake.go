// Package gsheetsfake is a stand-in Google for tests: the OAuth token endpoint (checking the
// service account's signed JWT), the Sheets API calls Dust makes, and the public CSV export. Its
// one spreadsheet has the id "sheet123".
package gsheetsfake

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
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Email is the fake service account's address.
const Email = "dust@proj.iam.gserviceaccount.example"

// Scope must match gsheets.Scope (not imported, so gsheets' own tests can use this package);
// BigQueryScope is what a BigQuery export asks for.
const (
	Scope            = "https://www.googleapis.com/auth/spreadsheets"
	BigQueryScope    = "https://www.googleapis.com/auth/bigquery"
	DataManagerScope = "https://www.googleapis.com/auth/datamanager"
)

// Project is the fake key's Google Cloud project.
const Project = "proj-123"

var (
	keyOnce sync.Once
	rsaKey  *rsa.PrivateKey
)

func testKey() *rsa.PrivateKey {
	keyOnce.Do(func() {
		var err error
		if rsaKey, err = rsa.GenerateKey(rand.Reader, 2048); err != nil {
			panic(err)
		}
	})
	return rsaKey
}

// Google is the fake. Lock Mu to read or change its fields while it serves.
type Google struct {
	URL    string
	Mu     sync.Mutex
	Tabs   map[string][][]string // tab title -> rows
	Order  []string
	Public bool // the CSV export answers (the sheet is shared with anyone with the link)
	Shared bool // the service account can open it
	Tokens int
	Calls  []string

	FailWrites  bool // writing values fails (as for a cell over Google's limit)
	DisabledAPI bool // the Sheets API is off on the key's project
	valid       map[string]bool

	// BigQuery: datasets (name -> location), tables ("dataset.table"), the queries run, and
	// whether the service account is refused.
	BQDatasets map[string]string
	BQTables   map[string]*BQTable
	BQQueries  []string
	BQDenied   bool
	// BQRateLimited answers as BigQuery does when a table is updated too often.
	BQRateLimited bool
	// BQResults are what a query returns, by its text (without a trailing ;); BQPageSize caps a page
	// of results (0: no cap); BQSlow makes a query still running at first, as a long one is.
	BQResults  map[string]*BQResult
	BQPageSize int
	BQSlow     bool
	// BQDryRuns and BQRan are the queries checked with a dry run, and those run.
	BQDryRuns   []string
	BQRan       []string
	bqQueryJobs map[string]*bqQueryJob
	bqJobs      map[string]*bqJob
	bqUploads   map[string][]byte
}

// Revoke makes every access token given so far invalid, as when Google revokes them early.
func (f *Google) Revoke() {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.valid = map[string]bool{}
}

// New starts a fake with two tabs: Leads (gid 1) and Notes (gid 2).
func New(t testing.TB) *Google {
	f := &Google{Tabs: map[string][][]string{}, Public: true, Shared: true, valid: map[string]bool{}}
	f.AddTab("Leads", [][]string{{"Name", "Email"}, {"Ada", "ada@acme.example"}, {"Grace", ""}})
	f.AddTab("Notes", [][]string{{"Note"}, {"hello"}})
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.URL = srv.URL
	return f
}

// AddTab adds a tab at the end.
func (f *Google) AddTab(title string, rows [][]string) {
	f.Tabs[title] = rows
	f.Order = append(f.Order, title)
}

// Tab is a tab's rows, read safely.
func (f *Google) Tab(title string) [][]string {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	return f.Tabs[title]
}

// KeyJSON is a service account key file for the fake.
func (f *Google) KeyJSON() string {
	der, _ := x509.MarshalPKCS8PrivateKey(testKey())
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	b, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": Email, "private_key": string(pemKey), "token_uri": f.URL + "/token", "project_id": Project})
	return string(b)
}

// SheetsURL and DocsURL are where the client should point.
func (f *Google) SheetsURL() string { return f.URL + "/sheets" }
func (f *Google) DocsURL() string   { return f.URL + "/docs" }

func (f *Google) serve(w http.ResponseWriter, r *http.Request) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	f.Calls = append(f.Calls, r.Method+" "+r.URL.EscapedPath())
	w.Header().Set("Content-Type", "application/json")
	if strings.HasPrefix(r.URL.Path, "/bigquery/") {
		f.bigquery(w, r)
		return
	}
	switch {
	case r.URL.Path == "/token":
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || !f.validJWT(r.Form.Get("assertion")) {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
			return
		}
		f.Tokens++
		token := fmt.Sprintf("ya29.fake-%d", f.Tokens)
		f.valid[token] = true
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": token, "expires_in": 3600, "token_type": "Bearer"})
	case strings.HasPrefix(r.URL.Path, "/docs/spreadsheets/d/sheet123/export"):
		if !f.Public {
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "<html>Sign in</html>")
			return
		}
		w.Header().Set("Content-Type", "text/csv")
		title := f.Order[0]
		if r.URL.Query().Get("gid") == "2" {
			title = f.Order[1]
		}
		var b strings.Builder
		for _, row := range f.Tabs[title] {
			b.WriteString(strings.Join(row, ",") + "\n")
		}
		_, _ = io.WriteString(w, b.String())
	case strings.HasPrefix(r.URL.Path, "/sheets/v4/spreadsheets/"):
		if !f.valid[strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")] {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":{"code":401,"message":"Request had invalid authentication credentials.","status":"UNAUTHENTICATED"}}`)
			return
		}
		if f.DisabledAPI {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":{"code":403,"message":"Google Sheets API has not been used in project 123 before or it is disabled. Enable it by visiting https://console.developers.google.com/apis/api/sheets.googleapis.com/overview?project=123 then retry.","status":"PERMISSION_DENIED","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"SERVICE_DISABLED"}]}}`)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/sheets/v4/spreadsheets/sheet123") {
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"error":{"code":404,"message":"Requested entity was not found.","status":"NOT_FOUND"}}`)
			return
		}
		if !f.Shared {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":{"code":403,"message":"The caller does not have permission","status":"PERMISSION_DENIED"}}`)
			return
		}
		f.sheetsAPI(w, r)
	default:
		w.WriteHeader(404)
	}
}

func (f *Google) sheetsAPI(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/sheets/v4/spreadsheets/sheet123")
	tabOf := func(a1 string) string {
		name := strings.SplitN(a1, "!", 2)[0]
		return strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(name, "'"), "'"), "''", "'")
	}
	switch {
	case rest == "" && r.Method == "GET":
		var sheets []any
		for i, title := range f.Order {
			sheets = append(sheets, map[string]any{"properties": map[string]any{"title": title, "sheetId": i + 1}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sheets": sheets})
	case rest == ":batchUpdate" && r.Method == "POST":
		var body struct {
			Requests []struct {
				AddSheet struct {
					Properties struct{ Title string } `json:"properties"`
				} `json:"addSheet"`
			} `json:"requests"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.AddTab(body.Requests[0].AddSheet.Properties.Title, nil)
		_, _ = io.WriteString(w, `{}`)
	case rest == "/values:batchClear" && r.Method == "POST":
		var body struct{ Ranges []string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		for _, rng := range body.Ranges {
			f.clearRange(rng)
		}
		_, _ = io.WriteString(w, `{}`)
	case strings.HasPrefix(rest, "/values/"):
		a1, _ := url.PathUnescape(strings.TrimPrefix(rest, "/values/"))
		clear := strings.HasSuffix(a1, ":clear")
		a1 = strings.TrimSuffix(a1, ":clear")
		tab := tabOf(a1)
		if _, ok := f.Tabs[tab]; !ok {
			w.WriteHeader(400)
			_, _ = fmt.Fprintf(w, `{"error":{"code":400,"message":"Unable to parse range: %s"}}`, a1)
			return
		}
		switch {
		case clear && r.Method == "POST":
			f.Tabs[tab] = nil
			_, _ = io.WriteString(w, `{}`)
		case r.Method == "GET":
			_ = json.NewEncoder(w).Encode(map[string]any{"range": a1, "values": f.Tabs[tab]})
		case r.Method == "PUT":
			if r.URL.Query().Get("valueInputOption") != "RAW" {
				w.WriteHeader(400)
				return
			}
			if f.FailWrites {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":{"code":400,"message":"Your input contains more than the maximum of 50000 characters in a single cell."}}`)
				return
			}
			var body struct{ Values [][]string }
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.Tabs[tab] = overlay(f.Tabs[tab], body.Values)
			_ = json.NewEncoder(w).Encode(map[string]any{"updatedRows": len(body.Values)})
		}
	default:
		w.WriteHeader(404)
	}
}

// validJWT checks the assertion is an RS256 JWT signed with the test key, for the Sheets scope.
func (f *Google) validJWT(token string) bool {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(&testKey().PublicKey, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	_ = json.Unmarshal(raw, &claims)
	return claims["iss"] == Email && (claims["scope"] == Scope || claims["scope"] == BigQueryScope || claims["scope"] == DataManagerScope) && claims["aud"] == f.URL+"/token"
}

// overlay writes values over a tab from A1, keeping whatever lies outside them, as Google does.
func overlay(grid, values [][]string) [][]string {
	for i, row := range values {
		for len(grid) <= i {
			grid = append(grid, nil)
		}
		for j, v := range row {
			for len(grid[i]) <= j {
				grid[i] = append(grid[i], "")
			}
			grid[i][j] = v
		}
	}
	return grid
}

var (
	rowsBelow = regexp.MustCompile(`^A(\d+):ZZZ$`)
	colsRight = regexp.MustCompile(`^([A-Z]+)1:ZZZ$`)
)

// clearRange clears 'Tab'!A<n>:ZZZ (rows from n down) or 'Tab'!<col>1:ZZZ (columns from col on).
func (f *Google) clearRange(rng string) {
	parts := strings.SplitN(rng, "!", 2)
	tab := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(parts[0], "'"), "'"), "''", "'")
	grid := f.Tabs[tab]
	if m := rowsBelow.FindStringSubmatch(parts[1]); m != nil {
		n, _ := strconv.Atoi(m[1])
		if len(grid) > n-1 {
			grid = grid[:n-1]
		}
	} else if m := colsRight.FindStringSubmatch(parts[1]); m != nil {
		col := 0
		for _, c := range m[1] {
			col = col*26 + int(c-'A'+1)
		}
		for i := range grid {
			if len(grid[i]) > col-1 {
				grid[i] = grid[i][:col-1]
			}
		}
	}
	f.Tabs[tab] = grid
}
