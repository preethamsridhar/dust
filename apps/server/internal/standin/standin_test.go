package standin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestStandIn(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI()+" key="+r.Header.Get("X-API-KEY"))
		if r.URL.Path == "/_mx" {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"exchange": "mx." + r.URL.Query().Get("domain"), "priority": 10}})
			return
		}
		_, _ = w.Write([]byte(`{"ok": true}`))
	}))
	defer srv.Close()
	s, err := New(srv.URL)
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	for range 100 {
		req, _ := http.NewRequest("GET", "https://api.hunter.io/v2/email-finder?domain=acme.example", nil)
		req.Header.Set("X-API-KEY", "k")
		res, err := s.Fetch(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	testutil.Within(t, "100 provider calls through the stand-in", time.Since(start), 500*time.Millisecond)
	if seen[0] != "GET /api.hunter.io/v2/email-finder?domain=acme.example key=k" {
		t.Fatal(seen[0])
	}

	addrs, err := s.ResolveHost(context.Background(), "pricing.example")
	if err != nil || len(addrs) != 1 || core.IsPrivateIP(addrs[0]) {
		t.Fatal("a stand-in host should look public, so HTTP columns may call it:", addrs, err)
	}
	mx, err := s.ResolveMx(context.Background(), "acme.example")
	if err != nil || len(mx) != 1 || mx[0].Exchange != "mx.acme.example" {
		t.Fatal(mx, err)
	}

	if _, err := New("not a url"); err == nil {
		t.Fatal("a bad URL should be refused")
	}
}
