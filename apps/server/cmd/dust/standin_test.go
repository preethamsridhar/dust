package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// With DUST_STANDIN_URL, enrichment calls go to the stand-in, and the server says so loudly.
func TestStandInMode(t *testing.T) {
	var hits []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data": {"email": "ada@acme.example", "score": 92, "verification": {"status": "valid"}}}`))
	}))
	defer fake.Close()
	dir := t.TempDir()
	url, log, stop := start(t, map[string]string{"PORT": "0", "DUST_DB": filepath.Join(dir, "d.db"), "DUST_WEB_DIR": dir,
		"DUST_STANDIN_URL": fake.URL, "HUNTER_API_KEY": "demo"})
	defer func() { _ = stop() }()
	if !strings.Contains(log.String(), "stand-in mode: every provider, HTTP column and signal call goes to "+fake.URL) {
		t.Fatal(log.String())
	}
	env := map[string]string{"DUST_URL": url}
	id := strings.TrimSpace(dust(env, "First name,Last name,Domain\nAda,Lovelace,acme.example\n", "import", "-", "--name", "Leads").out)
	snap := apiJSON(t, "GET", url+"/api/tables/"+id, nil)
	apiJSON(t, "POST", url+"/api/tables/"+id+"/columns", map[string]any{"name": "Email", "config": map[string]any{"type": "enrich", "recipe": "work_email", "output": "email",
		"providers": []string{"hunter"}, "inputs": map[string]string{"first_name": columnID(snap, "First name"), "last_name": columnID(snap, "Last name"), "domain": columnID(snap, "Domain")}}})
	r := dust(env, "", "run", "Leads", "Email")
	testutil.Within(t, "a one-row run against the stand-in", r.took, 2*time.Second)
	if strings.TrimSpace(r.out) != "Email: ran 1 row · 1 filled, 0 empty, 0 failed · 1 credit (hunter 1)" || len(hits) != 1 || hits[0] != "/api.hunter.io/v2/email-finder" {
		t.Fatalf("%q %q %v", r.out, r.err, hits)
	}

	// A bad stand-in URL stops the server from starting.
	err := run(context.Background(), map[string]string{"PORT": "0", "DUST_DB": filepath.Join(dir, "e.db"), "DUST_WEB_DIR": dir, "DUST_STANDIN_URL": "nope"}, &strings.Builder{}, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "DUST_STANDIN_URL") {
		t.Fatal(err)
	}
}
