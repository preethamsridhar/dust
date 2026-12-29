package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// countingReader hands out 1,000 bytes per read, forever, and counts the reads.
type countingReader struct{ reads int }

func (c *countingReader) Read(p []byte) (int, error) {
	c.reads++
	n := min(len(p), 1000)
	for i := range p[:n] {
		p[i] = 'x'
	}
	return n, nil
}

type fakeWeb struct {
	ips       map[string][]string
	responses map[string]func() *http.Response
	fetched   []string
	all       func() *http.Response
}

func (f *fakeWeb) pc() *ProviderContext {
	return &ProviderContext{
		ResolveHost: func(_ context.Context, h string) ([]string, error) { return f.ips[h], nil },
		Fetch: func(req *http.Request) (*http.Response, error) {
			u := req.URL.String()
			f.fetched = append(f.fetched, u)
			if f.all != nil {
				return f.all(), nil
			}
			if r, ok := f.responses[u]; ok {
				return r(), nil
			}
			return resp(404, "", nil), nil
		},
	}
}

func resp(status int, body string, header map[string]string) *http.Response {
	h := http.Header{}
	for k, v := range header {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func TestNet(t *testing.T) {
	for _, c := range []struct {
		ip   string
		want bool
	}{
		{"127.0.0.1", true}, {"10.1.2.3", true}, {"172.16.0.1", true}, {"172.31.255.255", true}, {"172.32.0.1", false},
		{"192.168.1.1", true}, {"169.254.169.254", true}, {"100.64.0.1", true}, {"0.0.0.0", true}, {"224.0.0.1", true},
		{"8.8.8.8", false}, {"93.184.215.14", false}, {"::1", true}, {"::", true}, {"fd00::1", true}, {"fe80::1", true},
		{"::ffff:10.0.0.1", true}, {"::ffff:8.8.8.8", false}, {"2606:4700::1111", false}, {"not-an-ip", true},
	} {
		t.Run(fmt.Sprintf("isPrivateIp > %s -> %v", c.ip, c.want), func(t *testing.T) {
			got, d := testutil.Fastest(3, func() bool { return IsPrivateIP(c.ip) })
			equal(t, got, c.want)
			testutil.Within(t, "check", d, time.Millisecond)
		})
	}
	t.Run("parseRetryAfter > reads seconds and HTTP dates", func(t *testing.T) {
		equal(t, ParseRetryAfter("7", time.Now()), 7*time.Second)
		now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
		equal(t, ParseRetryAfter("Sun, 20 Dec 2026 10:00:30 GMT", now), 30*time.Second)
		equal(t, ParseRetryAfter("", now), time.Duration(0))
		equal(t, ParseRetryAfter("soon", now), time.Duration(0))
	})
	t.Run("readTextLimited > stops reading a huge body at the limit", func(t *testing.T) {
		r := &countingReader{}
		start := time.Now()
		text := ReadTextLimited(r, 2500)
		testutil.Within(t, "read", time.Since(start), 5*time.Millisecond)
		equal(t, len(text), 2500)
		if r.reads >= 10 {
			t.Fatalf("read %d chunks", r.reads)
		}
	})

	page := "<title>Acme</title>"
	html := map[string]string{"content-type": "text/html"}
	website := Providers["website"]
	run := func(f *fakeWeb) (ProviderResult, error) {
		return website.Run(context.Background(), "company_profile", map[string]string{"domain": f.domain()}, f.pc())
	}
	t.Run("website provider SSRF guard > refuses a public-looking name that resolves to a private address", func(t *testing.T) {
		f := &fakeWeb{ips: map[string][]string{"evil.example": {"10.0.0.5"}}}
		f.ips["_domain"] = []string{"evil.example"}
		_, err := run(f)
		if err == nil || !strings.Contains(err.Error(), "private address") {
			t.Fatal(err)
		}
		equal(t, len(f.fetched), 0)
	})
	t.Run("website provider SSRF guard > refuses a redirect into the private network", func(t *testing.T) {
		f := &fakeWeb{ips: map[string][]string{"acme.io": {"93.184.215.14"}, "_domain": {"acme.io"}}, responses: map[string]func() *http.Response{
			"https://acme.io/": func() *http.Response {
				return resp(302, "", map[string]string{"location": "http://169.254.169.254/latest/meta-data"})
			},
		}}
		_, err := run(f)
		if err == nil || !strings.Contains(err.Error(), "private address") {
			t.Fatal(err)
		}
		equal(t, f.fetched, []string{"https://acme.io/"})
	})
	t.Run("website provider SSRF guard > follows safe redirects and reads the final page", func(t *testing.T) {
		f := &fakeWeb{ips: map[string][]string{"acme.io": {"93.184.215.14"}, "www.acme.io": {"93.184.215.15"}, "_domain": {"acme.io"}}, responses: map[string]func() *http.Response{
			"https://acme.io/":         func() *http.Response { return resp(301, "", map[string]string{"location": "https://www.acme.io/home"}) },
			"https://www.acme.io/home": func() *http.Response { return resp(200, page, html) },
		}}
		start := time.Now()
		res, err := run(f)
		testutil.Within(t, "two hops against a fake site", time.Since(start), 20*time.Millisecond)
		if err != nil {
			t.Fatal(err)
		}
		equal(t, res.Fields["name"], "Acme")
	})
	t.Run("website provider SSRF guard > gives up after too many redirects", func(t *testing.T) {
		f := &fakeWeb{ips: map[string][]string{"acme.io": {"93.184.215.14"}, "_domain": {"acme.io"}},
			all: func() *http.Response { return resp(302, "", map[string]string{"location": "https://acme.io/"}) }}
		res, _ := run(f)
		equal(t, len(res.Fields), 0)
		equal(t, len(f.fetched), 5)
	})
}

func (f *fakeWeb) domain() string { return f.ips["_domain"][0] }
