package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// A name can resolve to a public address when checked and a private one when connected to (DNS
// rebinding), so DoPublic checks the address it actually connects to.
func TestDoPublic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("secret metadata")) }))
	defer srv.Close()
	pc := &ProviderContext{}
	req, _ := http.NewRequest("GET", srv.URL, nil)
	start := time.Now()
	res, err := pc.DoPublic(req)
	testutil.Within(t, "refusing a private address", time.Since(start), testutil.ColdCall)
	if err == nil {
		res.Body.Close()
		t.Fatal("connected to a loopback address")
	}
	if !strings.Contains(err.Error(), "private or local address") {
		t.Fatal(err)
	}
	// Do itself, used for providers' own APIs, is unchanged.
	req2, _ := http.NewRequest("GET", srv.URL, nil)
	res2, err := pc.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	// A test's Fetch still stands in for the network.
	called := false
	pc.Fetch = func(*http.Request) (*http.Response, error) {
		called = true
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	}
	req3, _ := http.NewRequest("GET", srv.URL, nil)
	if _, err := pc.DoPublic(req3); err != nil || !called {
		t.Fatal(err, called)
	}
}
