// Package gsheets reads and writes Google Sheets: a sheet shared with anyone with the link is read
// through its CSV export with no key, and a Google service account (its JSON key) reads any tab
// shared with it and writes tables into a tab through the Sheets API.
package gsheets

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Scope is the OAuth scope a service account asks for: read and write spreadsheets.
const Scope = "https://www.googleapis.com/auth/spreadsheets"

// MaxBytes bounds what one read takes in (a CSV export or a values response).
const MaxBytes = 64 << 20

// SheetRef is a spreadsheet and, from its link, the tab that was open (gid), if any.
type SheetRef struct {
	ID  string
	Gid string
}

var (
	bareID    = regexp.MustCompile(`^[A-Za-z0-9_-]{25,}$`)
	pathID    = regexp.MustCompile(`^/spreadsheets(?:/u/\d+)?/d/([A-Za-z0-9_-]+)(?:/|$)`)
	gidInFrag = regexp.MustCompile(`(?:^|&)gid=(\d+)`)
)

var errLink = errors.New(`paste the Google Sheet's link, like https://docs.google.com/spreadsheets/d/…/edit`)

// ParseSheetURL reads a Google Sheets link (or a bare spreadsheet id).
func ParseSheetURL(s string) (SheetRef, error) {
	s = strings.TrimSpace(s)
	if bareID.MatchString(s) {
		return SheetRef{ID: s}, nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() != "docs.google.com" {
		return SheetRef{}, errLink
	}
	m := pathID.FindStringSubmatch(u.Path)
	if m == nil {
		return SheetRef{}, errLink
	}
	ref := SheetRef{ID: m[1], Gid: u.Query().Get("gid")}
	if f := gidInFrag.FindStringSubmatch(u.Fragment); f != nil {
		ref.Gid = f[1]
	}
	if _, err := strconv.Atoi(ref.Gid); ref.Gid != "" && err != nil {
		ref.Gid = ""
	}
	return ref, nil
}

// ServiceKey is a Google service account's key.
type ServiceKey struct {
	Email    string
	TokenURI string
	key      *rsa.PrivateKey
}

// ParseKey reads the JSON key file Google gives for a service account.
func ParseKey(raw string) (*ServiceKey, error) {
	var f struct {
		Type        string `json:"type"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
		TokenURI    string `json:"token_uri"`
	}
	if json.Unmarshal([]byte(raw), &f) != nil || f.Type != "service_account" || f.ClientEmail == "" {
		return nil, errors.New(`a service account key is the JSON file Google gives you (Google Cloud → IAM → Service accounts → Keys → Add key → JSON), with "type": "service_account"`)
	}
	block, _ := pem.Decode([]byte(f.PrivateKey))
	if block == nil {
		return nil, errors.New("that service account key is damaged: its private_key isn't a PEM key")
	}
	var key *rsa.PrivateKey
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		key, _ = k.(*rsa.PrivateKey)
	} else if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		key = k
	}
	if key == nil {
		return nil, errors.New("that service account key is damaged: its private_key isn't an RSA key")
	}
	if f.TokenURI == "" {
		f.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return &ServiceKey{Email: f.ClientEmail, TokenURI: f.TokenURI, key: key}, nil
}

// Client talks to Google. The zero value with Key set works against the real Google; the URLs are
// for tests.
type Client struct {
	Key       *ServiceKey
	SheetsURL string // default https://sheets.googleapis.com
	DocsURL   string // default https://docs.google.com
	HTTP      *http.Client

	mu      sync.Mutex
	token   string
	expires time.Time
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (c *Client) sheetsURL() string {
	if c.SheetsURL != "" {
		return strings.TrimRight(c.SheetsURL, "/")
	}
	return "https://sheets.googleapis.com"
}

func (c *Client) docsURL() string {
	if c.DocsURL != "" {
		return strings.TrimRight(c.DocsURL, "/")
	}
	return "https://docs.google.com"
}

// accessToken signs a JWT with the service account's key and trades it for an access token, kept
// until a minute before it expires.
func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Now().Before(c.expires) {
		return c.token, nil
	}
	now := time.Now()
	enc := base64.RawURLEncoding
	head := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iss": c.Key.Email, "scope": Scope, "aud": c.Key.TokenURI, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
	unsigned := head + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.Key.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {unsigned + "." + enc.EncodeToString(sig)}}
	req, err := http.NewRequestWithContext(ctx, "POST", c.Key.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := c.http().Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't reach Google to sign in: %w", err)
	}
	defer res.Body.Close()
	var body struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body)
	if res.StatusCode != 200 || body.AccessToken == "" {
		why := strings.TrimSpace(body.Error + " " + body.Description)
		if why == "" {
			why = res.Status
		}
		return "", fmt.Errorf("Google refused the service account key (%s): check it hasn't been deleted or disabled", why)
	}
	c.token = body.AccessToken
	c.expires = now.Add(time.Duration(max(body.ExpiresIn, 120))*time.Second - time.Minute)
	return c.token, nil
}

// api calls the Sheets API and decodes its JSON answer into out (when not nil).
func (c *Client) api(ctx context.Context, method, path string, query url.Values, in, out any) error {
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	u := c.sheetsURL() + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("couldn't reach Google Sheets: %w", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, MaxBytes+1))
	if err != nil {
		return fmt.Errorf("reading Google Sheets' answer: %w", err)
	}
	if len(raw) > MaxBytes {
		return errors.New("the sheet is too big to read (64 MB at most)")
	}
	switch {
	case res.StatusCode == 403:
		return fmt.Errorf("Google Sheets refused: share the sheet with %s (Share → add that address as an editor), then try again", c.Key.Email)
	case res.StatusCode == 404:
		return errors.New("there's no Google Sheet at that link: check the link")
	case res.StatusCode == 429:
		return errors.New("Google Sheets is limiting requests right now: try again in a minute")
	case res.StatusCode >= 300:
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error.Message == "" {
			e.Error.Message = res.Status
		}
		return fmt.Errorf("Google Sheets: %s", e.Error.Message)
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

type tab struct {
	Title string
	ID    int64
}

func (c *Client) tabs(ctx context.Context, id string) ([]tab, error) {
	var meta struct {
		Sheets []struct {
			Properties struct {
				Title   string `json:"title"`
				SheetID int64  `json:"sheetId"`
			} `json:"properties"`
		} `json:"sheets"`
	}
	if err := c.api(ctx, "GET", "/v4/spreadsheets/"+url.PathEscape(id), url.Values{"fields": {"sheets.properties(title,sheetId)"}}, nil, &meta); err != nil {
		return nil, err
	}
	out := make([]tab, len(meta.Sheets))
	for i, s := range meta.Sheets {
		out[i] = tab{Title: s.Properties.Title, ID: s.Properties.SheetID}
	}
	return out, nil
}

// a1 is a whole tab in A1 notation: its title, quoted.
func a1(title string) string {
	return "'" + strings.ReplaceAll(title, "'", "''") + "'"
}

func valuesPath(id, rng string) string {
	return "/v4/spreadsheets/" + url.PathEscape(id) + "/values/" + url.PathEscape(rng)
}

// Read gives a tab's rows (the first is the header) and, with a service account, its title. The
// tab is the one named (any case), else the link's gid, else the first.
func (c *Client) Read(ctx context.Context, ref SheetRef, tabName string) ([][]string, string, error) {
	if c.Key == nil {
		if strings.TrimSpace(tabName) != "" {
			return nil, "", errors.New("picking a tab by name needs a Google service account: without one, open that tab and copy its link")
		}
		rows, err := c.readPublic(ctx, ref)
		return rows, "", err
	}
	tabs, err := c.tabs(ctx, ref.ID)
	if err != nil {
		return nil, "", err
	}
	if len(tabs) == 0 {
		return nil, "", errors.New("the spreadsheet has no tabs")
	}
	chosen := tabs[0]
	switch {
	case strings.TrimSpace(tabName) != "":
		found := false
		names := make([]string, len(tabs))
		for i, t := range tabs {
			names[i] = t.Title
			if !found && strings.EqualFold(strings.TrimSpace(t.Title), strings.TrimSpace(tabName)) {
				chosen, found = t, true
			}
		}
		if !found {
			return nil, "", fmt.Errorf("the spreadsheet has no tab named %q (tabs: %s)", tabName, strings.Join(names, ", "))
		}
	case ref.Gid != "":
		for _, t := range tabs {
			if strconv.FormatInt(t.ID, 10) == ref.Gid {
				chosen = t
			}
		}
	}
	var vr struct {
		Values [][]any `json:"values"`
	}
	if err := c.api(ctx, "GET", valuesPath(ref.ID, a1(chosen.Title)), nil, nil, &vr); err != nil {
		return nil, "", err
	}
	rows := make([][]string, len(vr.Values))
	for i, row := range vr.Values {
		rows[i] = make([]string, len(row))
		for j, v := range row {
			switch v := v.(type) {
			case string:
				rows[i][j] = v
			case nil:
			case float64:
				rows[i][j] = strconv.FormatFloat(v, 'f', -1, 64)
			default:
				rows[i][j] = fmt.Sprint(v)
			}
		}
	}
	return rows, chosen.Title, nil
}

// readPublic reads a sheet shared with anyone with the link, through its CSV export.
func (c *Client) readPublic(ctx context.Context, ref SheetRef) ([][]string, error) {
	q := url.Values{"format": {"csv"}}
	if ref.Gid != "" {
		q.Set("gid", ref.Gid)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.docsURL()+"/spreadsheets/d/"+url.PathEscape(ref.ID)+"/export?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.http().Do(req)
	if err != nil {
		return nil, fmt.Errorf("couldn't reach Google Sheets: %w", err)
	}
	defer res.Body.Close()
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if res.StatusCode == 404 {
		return nil, errors.New("there's no Google Sheet at that link: check the link")
	}
	if res.StatusCode != 200 || kind != "text/csv" {
		return nil, errors.New("that sheet isn't shared with anyone with the link: share it that way (Share → General access → Anyone with the link), or add a Google service account in Settings and share the sheet with it")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, MaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading the sheet: %w", err)
	}
	if len(raw) > MaxBytes {
		return nil, errors.New("the sheet is too big to read (64 MB at most)")
	}
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("reading the sheet: %w", err)
	}
	return rows, nil
}

// WriteResult is what a write did.
type WriteResult struct {
	Tab     string `json:"tab"`
	Rows    int    `json:"rows"`
	Created bool   `json:"created"`
}

// Write puts a header and rows into a tab, creating the tab when it doesn't exist and replacing
// what was in it when it does. Values are written as they are (RAW): a "=" value stays text, so a
// cell can never become a formula.
func (c *Client) Write(ctx context.Context, ref SheetRef, tabName string, header []string, rows [][]string) (WriteResult, error) {
	if c.Key == nil {
		return WriteResult{}, errors.New("writing to Google Sheets needs a Google service account: add its JSON key in Settings")
	}
	tabName = strings.TrimSpace(tabName)
	if tabName == "" {
		return WriteResult{}, errors.New("name the tab to write to")
	}
	tabs, err := c.tabs(ctx, ref.ID)
	if err != nil {
		return WriteResult{}, err
	}
	res := WriteResult{Tab: tabName, Rows: len(rows), Created: true}
	for _, t := range tabs {
		if strings.EqualFold(t.Title, tabName) {
			res.Tab, res.Created = t.Title, false
		}
	}
	if res.Created {
		add := map[string]any{"requests": []any{map[string]any{"addSheet": map[string]any{"properties": map[string]any{"title": tabName}}}}}
		if err := c.api(ctx, "POST", "/v4/spreadsheets/"+url.PathEscape(ref.ID)+":batchUpdate", nil, add, nil); err != nil {
			return WriteResult{}, err
		}
	} else if err := c.api(ctx, "POST", valuesPath(ref.ID, a1(res.Tab))+":clear", nil, struct{}{}, nil); err != nil {
		return WriteResult{}, err
	}
	values := make([][]string, 0, len(rows)+1)
	values = append(values, header)
	values = append(values, rows...)
	body := map[string]any{"range": a1(res.Tab) + "!A1", "majorDimension": "ROWS", "values": values}
	if err := c.api(ctx, "PUT", valuesPath(ref.ID, a1(res.Tab)+"!A1"), url.Values{"valueInputOption": {"RAW"}}, body, nil); err != nil {
		return WriteResult{}, err
	}
	return res, nil
}
