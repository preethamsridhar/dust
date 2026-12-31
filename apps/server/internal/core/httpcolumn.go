package core

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The HTTP request column: one call to any API per row, with {{Column}} values in the URL,
// headers and body, and a path that picks a field out of the answer. Secrets come from the
// server ({{secret:NAME}} -> DUST_SECRET_NAME), so they never sit in the table or reach the browser.

// HTTPMethods are the methods an HTTP column may use.
var HTTPMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// HTTPRunContext is what one HTTP column call may use.
type HTTPRunContext struct {
	ProviderContext
	// Secret looks up DUST_SECRET_<name>.
	Secret    func(name string) string
	Retries   *int
	RetryBase *time.Duration
}

// HTTPRunResult is one row's call.
type HTTPRunResult struct {
	Value  *string
	Status int
	// URL is the URL that was called, with secrets masked.
	URL string
	// Missing lists columns the request needs but the row doesn't have; nothing was called.
	Missing []string
	// Raw is the start of the response, to help pick an extract path.
	Raw string
}

var (
	secretRef = regexp.MustCompile(`^secret:([A-Za-z0-9_]+)$`)
	jsonStart = regexp.MustCompile(`^\s*[\[{]`)
)

const (
	httpMaxRedirects = 4
	maxResponseBytes = 1_000_000
	maxValueChars    = 10_000
	mask             = "•••"
)

// HTTPRefs lists the column names (as written) and secret names a config refers to.
func HTTPRefs(cfg ColumnConfig) (columns, secrets []string) {
	seenC, seenS := map[string]bool{}, map[string]bool{}
	texts := []string{cfg.URL}
	if cfg.Body != nil {
		texts = append(texts, *cfg.Body)
	}
	for _, h := range cfg.Headers {
		texts = append(texts, h.Name, h.Value)
	}
	for _, t := range texts {
		for _, m := range placeholder.FindAllStringSubmatch(t, -1) {
			if s := secretRef.FindStringSubmatch(m[1]); s != nil {
				if !seenS[s[1]] {
					seenS[s[1]] = true
					secrets = append(secrets, s[1])
				}
			} else if !seenC[m[1]] {
				seenC[m[1]] = true
				columns = append(columns, m[1])
			}
		}
	}
	return columns, secrets
}

var pathIndex = regexp.MustCompile(`\[(\d+)\]`)
var allDigits = regexp.MustCompile(`^\d+$`)

// ExtractPath reads "a.b[0].c", "$.a.b" or "items.0.id" out of parsed JSON; nil when absent.
func ExtractPath(data *JNode, path string) *JNode {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "$")
	p = strings.TrimPrefix(p, ".")
	p = pathIndex.ReplaceAllString(p, ".$1")
	cur := data
	for _, part := range strings.Split(p, ".") {
		if part == "" {
			continue
		}
		if cur == nil || cur.Kind == 'z' {
			return nil
		}
		switch cur.Kind {
		case 'a':
			if !allDigits.MatchString(part) {
				return nil
			}
			i, err := strconv.Atoi(part)
			if err != nil || i >= len(cur.Vals) {
				return nil
			}
			cur = cur.Vals[i]
		case 'o':
			cur = cur.Get(part)
		default:
			return nil
		}
	}
	return cur
}

// EncodeURIComponent escapes like JavaScript's encodeURIComponent: spaces as %20, and
// A-Z a-z 0-9 - _ . ! ~ * ' ( ) left alone.
func EncodeURIComponent(s string) string {
	const keep = "-_.!~*'()"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.IndexByte(keep, c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func renderHTTP(template string, values map[string]string, secretOf func(string) (string, error), escape func(string) string) (string, error) {
	var firstErr error
	out := placeholder.ReplaceAllStringFunc(template, func(m string) string {
		ref := placeholder.FindStringSubmatch(m)[1]
		if s := secretRef.FindStringSubmatch(ref); s != nil {
			v, err := secretOf(s[1])
			if err != nil && firstErr == nil {
				firstErr = err
			}
			return escape(v)
		}
		return escape(values[strings.ToLower(ref)])
	})
	return out, firstErr
}

func truncRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

var lineBreaks = strings.NewReplacer("\r", " ", "\n", " ")

// RunHTTPRequest makes one row's request. Anything the user should see as an error (a blocked
// address, an HTTP error, an unset secret) comes back as a *ProviderError.
func RunHTTPRequest(ctx context.Context, cfg ColumnConfig, rowValues map[string]string, rc *HTTPRunContext) (HTTPRunResult, error) {
	values := make(map[string]string, len(rowValues))
	for k, v := range rowValues {
		values[strings.ToLower(k)] = v
	}
	cols, secrets := HTTPRefs(cfg)
	masked := func() string {
		u, _ := renderHTTP(cfg.URL, values, func(string) (string, error) { return mask, nil }, EncodeURIComponent)
		return u
	}
	var missing []string
	for _, c := range cols {
		if strings.TrimSpace(values[strings.ToLower(c)]) == "" {
			missing = append(missing, c)
		}
	}
	if len(missing) > 0 {
		return HTTPRunResult{URL: masked(), Missing: missing}, nil
	}
	secretOf := func(name string) (string, error) {
		v := ""
		if rc.Secret != nil {
			v = rc.Secret(name)
		}
		if v == "" {
			return "", &ProviderError{Message: "secret DUST_SECRET_" + name + " is not set on the server"}
		}
		return v, nil
	}
	for _, s := range secrets {
		if _, err := secretOf(s); err != nil {
			return HTTPRunResult{}, err
		}
	}
	target, _ := renderHTTP(cfg.URL, values, secretOf, EncodeURIComponent)
	header := http.Header{}
	clean := func(v string) string { return lineBreaks.Replace(v) }
	for _, h := range cfg.Headers {
		name := strings.TrimSpace(h.Name)
		if name == "" {
			continue
		}
		// Line breaks would split the header (header injection): flatten them, wherever they came from.
		v, _ := renderHTTP(h.Value, values, secretOf, clean)
		header.Set(clean(name), clean(v))
	}
	var body *string
	if cfg.Body != nil && *cfg.Body != "" && cfg.Method != "GET" && cfg.Method != "DELETE" {
		isJSON := jsonStart.MatchString(*cfg.Body)
		escape := func(s string) string { return s }
		if isJSON {
			escape = func(s string) string { j := JSONString(s); return j[1 : len(j)-1] }
		}
		b, _ := renderHTTP(*cfg.Body, values, secretOf, escape)
		body = &b
		if isJSON && header.Get("content-type") == "" {
			header.Set("content-type", "application/json")
		}
	}
	if header.Get("user-agent") == "" {
		header.Set("user-agent", "dust-enrichment/0.1 (+https://github.com/preethamsridhar/dust)")
	}
	if header.Get("accept") == "" {
		header.Set("accept", "application/json, text/plain;q=0.9, */*;q=0.5")
	}

	attempts := 3
	if rc.Retries != nil {
		attempts = *rc.Retries + 1
	}
	base := 500 * time.Millisecond
	if rc.RetryBase != nil {
		base = *rc.RetryBase
	}
	for i := 0; ; i++ {
		res, err := httpOnce(ctx, target, cfg.Method, header, body, cfg.Extract, rc)
		if err == nil {
			res.URL = masked()
			return res, nil
		}
		var pe *ProviderError
		if !errors.As(err, &pe) || !pe.Retryable || i+1 >= attempts || ctx.Err() != nil {
			return HTTPRunResult{}, err
		}
		wait := pe.RetryAfter
		if wait == 0 {
			wait = base * time.Duration(math.Pow(2, float64(i)))
		}
		_ = SleepCtx(ctx, min(wait, 15*time.Second))
		if ctx.Err() != nil {
			return HTTPRunResult{}, err
		}
	}
}

func httpOnce(ctx context.Context, start, method string, header http.Header, body *string, extract string, rc *HTTPRunContext) (HTTPRunResult, error) {
	timeout := rc.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	u, err := url.Parse(start)
	if err != nil || u.Scheme == "" {
		return HTTPRunResult{}, &ProviderError{Message: "the URL isn't valid once the row's values are filled in"}
	}
	m, b := method, body
	var res *http.Response
	// Redirects are followed by hand so every hop is checked against private networks.
	for hop := 0; hop <= httpMaxRedirects; hop++ {
		if u.Scheme != "https" && u.Scheme != "http" {
			return HTTPRunResult{}, &ProviderError{Message: "only http and https URLs can be called"}
		}
		if !IsSafeHost(tctx, &rc.ProviderContext, u.Hostname()) {
			return HTTPRunResult{}, &ProviderError{Message: "refusing to call a private or local address"}
		}
		var rd *strings.Reader
		if b != nil {
			rd = strings.NewReader(*b)
		}
		var req *http.Request
		if rd != nil {
			req, err = http.NewRequestWithContext(tctx, m, u.String(), rd)
		} else {
			req, err = http.NewRequestWithContext(tctx, m, u.String(), nil)
		}
		if err != nil {
			return HTTPRunResult{}, &ProviderError{Message: "the URL isn't valid once the row's values are filled in"}
		}
		req.Header = header.Clone()
		res, err = rc.DoPublic(req)
		if err != nil {
			if ctx.Err() != nil {
				return HTTPRunResult{}, &ProviderError{Message: "stopped"}
			}
			why := NetErrorText(err) // the URL has the secrets filled in
			if tctx.Err() != nil {
				why = "timed out"
			}
			return HTTPRunResult{}, &ProviderError{Message: "couldn't reach " + u.Hostname() + ": " + why, Retryable: true}
		}
		loc := ""
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			loc = res.Header.Get("location")
		}
		if loc == "" {
			break
		}
		res.Body.Close()
		if hop == httpMaxRedirects {
			return HTTPRunResult{}, &ProviderError{Message: "too many redirects"}
		}
		if res.StatusCode != 307 && res.StatusCode != 308 {
			m, b = "GET", nil
		}
		next, err := u.Parse(loc)
		if err != nil {
			return HTTPRunResult{}, &ProviderError{Message: "bad redirect"}
		}
		u = next
	}
	defer res.Body.Close()
	text := ReadTextLimited(res.Body, maxResponseBytes)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		snippet := truncRunes(strings.TrimSpace(spaces.ReplaceAllString(text, " ")), 200)
		msg := fmt.Sprintf("HTTP %d", res.StatusCode)
		if snippet != "" {
			msg += ": " + snippet
		}
		return HTTPRunResult{}, &ProviderError{Message: msg, Status: res.StatusCode, Retryable: res.StatusCode == 429 || res.StatusCode >= 500,
			RetryAfter: ParseRetryAfter(res.Header.Get("retry-after"), time.Now())}
	}
	var parsed *JNode
	if strings.Contains(res.Header.Get("content-type"), "json") || jsonStart.MatchString(text) {
		parsed, _ = ParseJSON([]byte(text))
	}
	var out *JNode
	plain := ""
	if strings.TrimSpace(extract) != "" {
		if parsed == nil {
			return HTTPRunResult{}, &ProviderError{Message: "the response isn't JSON, so the extract path can't be applied"}
		}
		out = ExtractPath(parsed, extract)
	} else if parsed != nil {
		out = parsed
	} else {
		plain = strings.TrimSpace(text)
	}
	var value *string
	switch {
	case out != nil && out.Kind != 'z' && !(out.Kind == 's' && out.Str == ""):
		v := truncRunes(out.Text(), maxValueChars)
		value = &v
	case out == nil && plain != "":
		v := truncRunes(plain, maxValueChars)
		value = &v
	}
	return HTTPRunResult{Value: value, Status: res.StatusCode, Raw: truncRunes(text, 2000)}, nil
}
