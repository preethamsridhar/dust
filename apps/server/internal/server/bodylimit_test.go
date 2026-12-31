package server

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// No request body may be bigger than an import, signed in or not: an endless one used to be read
// into memory whole.
func TestBodyLimit(t *testing.T) {
	e := newAppEnv(t, "", nil)
	huge := strings.Repeat("a", importMaxBytes+1)
	start := time.Now()
	// (Sign-in already reads at most 64 KB.)
	for _, path := range []string{"/tables", "/settings"} {
		method := "POST"
		if path == "/settings" {
			method = "PUT"
		}
		if r := e.call(method, path, map[string]any{"name": huge}); r.status != 413 {
			t.Errorf("%s %s: %d %.200s", method, path, r.status, r.text)
		}
	}
	testutil.Within(t, "refusing two oversized bodies", time.Since(start), 2*time.Second)
	// A normal one still goes through.
	if r := e.call("POST", "/tables", map[string]any{"name": "Fine"}); r.status != 201 && r.status != 200 {
		t.Fatal(r.status, r.text)
	}
}
