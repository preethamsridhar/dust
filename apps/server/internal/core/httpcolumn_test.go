package core

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type httpCall struct {
	url    string
	method string
	header http.Header
	body   string
}

func httpCtx(handler func(url string) *http.Response) (*HTTPRunContext, *[]httpCall) {
	calls := &[]httpCall{}
	zero := time.Duration(0)
	return &HTTPRunContext{
		ProviderContext: ProviderContext{
			ResolveHost: func(_ context.Context, h string) ([]string, error) {
				if strings.HasSuffix(h, ".internal.example") {
					return []string{"10.0.0.5"}, nil
				}
				return []string{"93.184.215.14"}, nil
			},
			Fetch: func(req *http.Request) (*http.Response, error) {
				b := ""
				if req.Body != nil {
					raw, _ := io.ReadAll(req.Body)
					b = string(raw)
				}
				*calls = append(*calls, httpCall{req.URL.String(), req.Method, req.Header, b})
				return handler(req.URL.String()), nil
			},
		},
		Secret:    func(name string) string { return map[string]string{"API_TOKEN": "s3cret-token"}[name] },
		RetryBase: &zero,
	}, calls
}

func jsonResp(v string) *http.Response {
	return resp(200, v, map[string]string{"content-type": "application/json"})
}

func getCfg(url string, mods ...func(*ColumnConfig)) ColumnConfig {
	c := ColumnConfig{Type: "http", Method: "GET", URL: url}
	for _, m := range mods {
		m(&c)
	}
	return c
}

func describeNode(n *JNode) string {
	if n == nil {
		return "undefined"
	}
	return string(n.Kind) + ":" + n.Text()
}

func TestHTTPColumn(t *testing.T) {
	data, _ := ParseJSON([]byte(`{"data":{"company":{"name":"Acme","tags":["b2b","saas"]}},"items":[{"id":1},{"id":2}],"n":0,"ok":false}`))
	for _, c := range [][2]string{
		{"data.company.name", "s:Acme"}, {"$.data.company.name", "s:Acme"}, {"items[1].id", "n:2"}, {"data.company.tags[0]", "s:b2b"},
		{"items.0.id", "n:1"}, {"n", "n:0"}, {"ok", "f:false"}, {"data.missing.deep", "undefined"}, {"items[9].id", "undefined"},
	} {
		t.Run("extractPath > "+c[0], func(t *testing.T) {
			got, d := testutil.Fastest(3, func() string { return describeNode(ExtractPath(data, c[0])) })
			equal(t, got, c[1])
			testutil.Within(t, "path lookup", d, time.Millisecond)
		})
	}

	ctx := context.Background()
	t.Run("runHttpRequest > fills the URL from the row (encoded), extracts a field, and is quick", func(t *testing.T) {
		rc, calls := httpCtx(func(string) *http.Response { return jsonResp(`{"data":{"company":{"name":"Acme Rockets"}}}`) })
		start := time.Now()
		res, err := RunHTTPRequest(ctx, getCfg("https://api.example.com/lookup?q={{Company}}&d={{domain}}", func(c *ColumnConfig) { c.Extract = "data.company.name" }),
			map[string]string{"Company": "Acme & Co", "Domain": "acme.io"}, rc)
		testutil.Within(t, "request overhead with an instant server", time.Since(start), testutil.ColdCall)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, *res.Value, "Acme Rockets")
		equal(t, res.Status, 200)
		equal(t, (*calls)[0].url, "https://api.example.com/lookup?q=Acme%20%26%20Co&d=acme.io")
	})
	t.Run("runHttpRequest > returns compact JSON for objects, plain text for text, and nothing for an empty match", func(t *testing.T) {
		rc, _ := httpCtx(func(string) *http.Response { return jsonResp(`{ "a": 1, "b": [true] }`) })
		res, _ := RunHTTPRequest(ctx, getCfg("https://api.example.com/x"), nil, rc)
		equal(t, *res.Value, `{"a":1,"b":[true]}`)
		rc, _ = httpCtx(func(string) *http.Response {
			return resp(200, "  hello world \n", map[string]string{"content-type": "text/plain"})
		})
		res, _ = RunHTTPRequest(ctx, getCfg("https://api.example.com/x"), nil, rc)
		equal(t, *res.Value, "hello world")
		rc, _ = httpCtx(func(string) *http.Response { return jsonResp(`{"data":null}`) })
		res, _ = RunHTTPRequest(ctx, getCfg("https://api.example.com/x", func(c *ColumnConfig) { c.Extract = "data.name" }), nil, rc)
		if res.Value != nil {
			t.Fatalf("want no value, got %q", *res.Value)
		}
	})
	t.Run("runHttpRequest > sends a JSON body with values safely escaped, defaulting the content type", func(t *testing.T) {
		rc, calls := httpCtx(func(string) *http.Response { return jsonResp(`{"ok":true}`) })
		body := `{"name": "{{Name}}", "note": "{{Note}}"}`
		_, err := RunHTTPRequest(ctx, ColumnConfig{Type: "http", Method: "POST", URL: "https://hooks.example.com/in", Body: &body},
			map[string]string{"Name": `Ada "The Countess"`, "Note": "line1\nline2"}, rc)
		if err != nil {
			t.Fatal(err)
		}
		c := (*calls)[0]
		equal(t, c.method, "POST")
		equal(t, c.header.Get("content-type"), "application/json")
		var got map[string]string
		if err := json.Unmarshal([]byte(c.body), &got); err != nil {
			t.Fatal(err)
		}
		equal(t, got, map[string]string{"name": `Ada "The Countess"`, "note": "line1\nline2"})
	})
	t.Run("runHttpRequest > puts secrets in headers server-side and never echoes them back", func(t *testing.T) {
		rc, calls := httpCtx(func(string) *http.Response { return jsonResp(`{"ok":true}`) })
		res, err := RunHTTPRequest(ctx, getCfg("https://api.example.com/x?key={{secret:API_TOKEN}}", func(c *ColumnConfig) {
			c.Headers = []HTTPHeader{{Name: "Authorization", Value: "Bearer {{secret:API_TOKEN}}"}, {Name: "X-Evil", Value: "a\r\nInjected: 1"}}
		}), nil, rc)
		if err != nil {
			t.Fatal(err)
		}
		h := (*calls)[0].header
		equal(t, h.Get("authorization"), "Bearer s3cret-token")
		equal(t, h.Get("x-evil"), "a  Injected: 1")
		if !strings.Contains((*calls)[0].url, "key=s3cret-token") || strings.Contains(res.URL, "s3cret-token") {
			t.Fatalf("called %s, reported %s", (*calls)[0].url, res.URL)
		}
		if !strings.Contains(res.URL, "key=%E2%80%A2%E2%80%A2%E2%80%A2") {
			t.Fatal(res.URL)
		}
	})
	t.Run("httpColumn > a network failure doesn't echo a secret from the URL into the cell", func(t *testing.T) {
		rc, _ := httpCtx(nil)
		rc.Fetch = func(req *http.Request) (*http.Response, error) {
			return nil, &url.Error{Op: "Get", URL: req.URL.String(), Err: errors.New("dial tcp 93.184.215.14:443: connect: connection refused")}
		}
		start := time.Now()
		_, err := RunHTTPRequest(ctx, getCfg("https://api.example.com/x?key={{secret:API_TOKEN}}"), nil, rc)
		testutil.Within(t, "a refused request", time.Since(start), testutil.ColdCall)
		if err == nil || strings.Contains(err.Error(), "s3cret-token") || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("%v", err)
		}
	})
	t.Run("runHttpRequest > fails clearly when a secret isn't set", func(t *testing.T) {
		rc, calls := httpCtx(func(string) *http.Response { return jsonResp(`{}`) })
		_, err := RunHTTPRequest(ctx, getCfg("https://api.example.com/x", func(c *ColumnConfig) {
			c.Headers = []HTTPHeader{{Name: "X-Key", Value: "{{secret:NOPE}}"}}
		}), nil, rc)
		if err == nil || !strings.Contains(err.Error(), "DUST_SECRET_NOPE is not set") {
			t.Fatal(err)
		}
		equal(t, len(*calls), 0)
	})
	t.Run("runHttpRequest > reports missing inputs without calling anything", func(t *testing.T) {
		rc, calls := httpCtx(func(string) *http.Response { return jsonResp(`{}`) })
		res, _ := RunHTTPRequest(ctx, getCfg("https://api.example.com/{{Domain}}?n={{Name}}"), map[string]string{"Domain": "", "Name": "Ada"}, rc)
		if res.Value != nil {
			t.Fatal("value")
		}
		equal(t, res.Missing, []string{"Domain"})
		equal(t, len(*calls), 0)
	})
	for _, u := range []string{"http://127.0.0.1/admin", "http://localhost:8787/api/settings", "http://169.254.169.254/latest/meta-data/",
		"http://db.internal.example/", "file:///etc/passwd", "ftp://files.example.com/x"} {
		t.Run("runHttpRequest > refuses "+u, func(t *testing.T) {
			rc, calls := httpCtx(func(string) *http.Response { return jsonResp(`{}`) })
			start := time.Now()
			_, err := RunHTTPRequest(ctx, getCfg(u), nil, rc)
			testutil.Within(t, "refusal", time.Since(start), 5*time.Millisecond)
			var pe *ProviderError
			if !errors.As(err, &pe) {
				t.Fatalf("want a provider error, got %v", err)
			}
			equal(t, len(*calls), 0)
		})
	}
	t.Run("runHttpRequest > refuses a redirect into a private network", func(t *testing.T) {
		rc, calls := httpCtx(func(u string) *http.Response {
			if strings.HasPrefix(u, "https://api.example.com") {
				return resp(302, "", map[string]string{"location": "http://10.1.2.3/secret"})
			}
			return jsonResp(`{"leaked":true}`)
		})
		_, err := RunHTTPRequest(ctx, getCfg("https://api.example.com/x"), nil, rc)
		if err == nil || !strings.Contains(err.Error(), "private") {
			t.Fatal(err)
		}
		equal(t, len(*calls), 1)
	})
	t.Run("runHttpRequest > turns error statuses into readable errors, and retries rate limits", func(t *testing.T) {
		rc, _ := httpCtx(func(string) *http.Response { return resp(404, `{"error":"no such company"}`, nil) })
		_, err := RunHTTPRequest(ctx, getCfg("https://api.example.com/x"), nil, rc)
		if err == nil || !strings.HasPrefix(err.Error(), "HTTP 404") || !strings.Contains(err.Error(), "no such company") {
			t.Fatal(err)
		}
		n := 0
		rc, calls := httpCtx(func(string) *http.Response {
			n++
			if n < 2 {
				return resp(429, "slow down", map[string]string{"retry-after": "0"})
			}
			return jsonResp(`{"v":"ok"}`)
		})
		start := time.Now()
		res, err := RunHTTPRequest(ctx, getCfg("https://api.example.com/x", func(c *ColumnConfig) { c.Extract = "v" }), nil, rc)
		testutil.Within(t, "a retry with Retry-After: 0", time.Since(start), 20*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, *res.Value, "ok")
		equal(t, len(*calls), 2)
	})
	t.Run("runHttpRequest > caps very long values", func(t *testing.T) {
		rc, _ := httpCtx(func(string) *http.Response {
			return resp(200, strings.Repeat("x", 50_000), map[string]string{"content-type": "text/plain"})
		})
		res, _ := RunHTTPRequest(ctx, getCfg("https://api.example.com/x"), nil, rc)
		if len([]rune(*res.Value)) > 10_000 {
			t.Fatal(len(*res.Value))
		}
	})
}
