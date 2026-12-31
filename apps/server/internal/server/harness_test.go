package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// response is one answer from the app under test.
type response struct {
	status int
	text   string
	json   any
	header http.Header
}

// obj and list read the JSON answer.
func (r response) obj() map[string]any { m, _ := r.json.(map[string]any); return m }
func (r response) list() []any         { l, _ := r.json.([]any); return l }

// caller sends requests straight to a handler, as Hono's app.request did: no network.
type caller struct {
	t       testing.TB
	handler http.Handler
}

// call sends method path (under /api) with a body: a string is sent as CSV, anything else as JSON.
func (c caller) call(method, path string, body any, headers ...string) response {
	c.t.Helper()
	var rd io.Reader
	ctype := ""
	switch b := body.(type) {
	case nil:
	case string:
		rd, ctype = strings.NewReader(b), "text/csv"
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			c.t.Fatal(err)
		}
		rd, ctype = bytes.NewReader(raw), "application/json"
	}
	req := httptest.NewRequest(method, "/api"+path, rd)
	// As the browser at http://localhost sends it (a test can pass another Host).
	req.Host = "localhost"
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
			continue
		}
		if headers[i+1] != "" {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	rec := httptest.NewRecorder()
	c.handler.ServeHTTP(rec, req)
	res := response{status: rec.Code, text: rec.Body.String(), header: rec.Header()}
	if res.text != "" {
		_ = json.Unmarshal([]byte(res.text), &res.json)
	}
	return res
}

func memStore(t testing.TB) *store.Store {
	t.Helper()
	s, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func sp(s string) *string { return &s }

// path reads a nested JSON value: path(v, "rows", 0, "cells").
func path(v any, keys ...any) any {
	for _, k := range keys {
		switch k := k.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			l, _ := v.([]any)
			if k < 0 || k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}
