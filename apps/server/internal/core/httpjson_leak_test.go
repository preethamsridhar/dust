package core

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// A provider that takes its key in the query string must not see it echoed into a cell's error when
// the network fails: Go's errors quote the whole URL.
func TestGetJSONKeepsKeysOutOfErrors(t *testing.T) {
	pc := &ProviderContext{Fetch: func(req *http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "Get", URL: req.URL.String(), Err: errors.New("dial tcp 203.0.113.9:443: connect: connection refused")}
	}}
	start := time.Now()
	_, err := GetJSON(context.Background(), pc, Request{URL: "https://gateway.datagma.net/api/ingress/v1/search?apiId=dg-secret-key&username=x"})
	testutil.Within(t, "a failed request", time.Since(start), 5*time.Millisecond)
	if err == nil || strings.Contains(err.Error(), "dg-secret-key") {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(err.Error(), "gateway.datagma.net") || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("says too little: %v", err)
	}
}
