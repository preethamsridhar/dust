package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// dust export-fivetran sends a table to a Fivetran webhook (here a stand-in), then again to the same place.
func TestCLIExportFivetran(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	var secrets []string
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/webhooks.fivetran.com/webhooks/ft_cli" {
			w.WriteHeader(404)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		var rows []map[string]any
		_ = json.Unmarshal(raw, &rows)
		mu.Lock()
		got = append(got, rows...)
		secrets = append(secrets, r.Header.Get("X-Dust-Secret"))
		mu.Unlock()
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer fake.Close()
	env, _ := serveDust(t, map[string]string{"DUST_STANDIN_URL": fake.URL})
	file := filepath.Join(t.TempDir(), "leads.csv")
	if err := os.WriteFile(file, []byte("Name,Email\nAda,ada@acme.example\nGrace,grace@initech.example\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := dust(env, "", "import", file, "--name", "Leads"); r.code != 0 {
		t.Fatal(r.err)
	}

	r := dust(env, "", "export-fivetran", "Leads", "--url", "https://webhooks.fivetran.com/webhooks/ft_cli", "--header", "X-Dust-Secret", "--secret", "s3cret")
	testutil.Within(t, "dust export-fivetran to a local stand-in", r.took, 500*time.Millisecond)
	if r.code != 0 || strings.TrimSpace(r.out) != "Sent 2 rows to Fivetran (webhooks/ft_cli)" {
		t.Fatalf("%d %q %q", r.code, r.out, r.err)
	}
	// Again, with nothing but the table: same webhook, same secret.
	if r := dust(env, "", "export-fivetran", "Leads"); r.code != 0 {
		t.Fatalf("%d %q", r.code, r.err)
	}
	mu.Lock()
	n, last := len(got), secrets[len(secrets)-1]
	first := got[0]
	mu.Unlock()
	if n != 4 || last != "s3cret" || first["Email"] != "ada@acme.example" || first["_dust_table"] != "Leads" {
		t.Fatal(n, last, first)
	}

	for _, c := range []struct {
		args []string
		code int
		err  string
	}{
		{[]string{"export-fivetran"}, 2, "usage: dust export-fivetran <table> [--url URL] [--header NAME --secret S]"},
		{[]string{"export-fivetran", "Leads", "--url", "https://example.com/x"}, 1, "a Fivetran webhook URL looks like"},
	} {
		if r := dust(env, "", c.args...); r.code != c.code || !strings.Contains(r.err, c.err) {
			t.Errorf("%v: %d %q", c.args, r.code, r.err)
		}
	}
}
