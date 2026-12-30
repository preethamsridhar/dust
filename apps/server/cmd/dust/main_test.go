package main

import (
	"context"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// start runs the server on a free port and returns its URL, its log and a stop function.
func start(t *testing.T, env map[string]string) (string, *strings.Builder, func() error) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	log := &strings.Builder{}
	addr := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- run(ctx, env, log, func(a string) { addr <- a }) }()
	select {
	case a := <-addr:
		return "http://" + a, log, func() error { cancel(); return <-done }
	case err := <-done:
		cancel()
		t.Fatal("server did not start: ", err)
	case <-time.After(5 * time.Second):
		cancel()
		t.Fatal("server did not start in 5s")
	}
	return "", nil, nil
}

func TestServer(t *testing.T) {
	t.Run("starts on a fresh database, answers, and shuts down cleanly", func(t *testing.T) {
		dir := t.TempDir()
		env := map[string]string{"PORT": "0", "DUST_DB": filepath.Join(dir, "sub", "dust.db"), "DUST_WEB_DIR": dir}
		began := time.Now()
		url, log, stop := start(t, env)
		testutil.Within(t, "start-up, migrations included", time.Since(began), 2*time.Second)

		_, d := testutil.Fastest(3, func() int {
			res, err := http.Get(url + "/api/health")
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				t.Fatal(res.StatusCode)
			}
			return res.StatusCode
		})
		testutil.Within(t, "health check over real HTTP", d, 50*time.Millisecond)
		if !strings.Contains(log.String(), "dust listening on http://127.0.0.1:") || !strings.Contains(log.String(), "MCP server:") {
			t.Fatal(log.String())
		}

		began = time.Now()
		if err := stop(); err != nil {
			t.Fatal(err)
		}
		testutil.Within(t, "shutdown", time.Since(began), time.Second)
	})

	t.Run("needs the token when one is set, and can turn MCP off", func(t *testing.T) {
		dir := t.TempDir()
		url, log, stop := start(t, map[string]string{"PORT": "0", "DUST_DB": filepath.Join(dir, "dust.db"), "DUST_WEB_DIR": dir, "DUST_TOKEN": "s3cret", "DUST_MCP": "off"})
		defer func() { _ = stop() }()
		began := time.Now()
		res, err := http.Get(url + "/api/tables")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		testutil.Within(t, "refusal", time.Since(began), testutil.ColdCall)
		if res.StatusCode != 401 {
			t.Fatal(res.StatusCode)
		}
		req, _ := http.NewRequest("GET", url+"/api/tables", nil)
		req.Header.Set("Authorization", "Bearer s3cret")
		if res, err = http.DefaultClient.Do(req); err != nil || res.StatusCode != 200 {
			t.Fatal(err, res.StatusCode)
		}
		res.Body.Close()
		if res, err = http.Post(url+"/mcp", "application/json", strings.NewReader("{}")); err != nil || res.StatusCode != 404 {
			t.Fatal(err, res.StatusCode)
		}
		res.Body.Close()
		if strings.Contains(log.String(), "MCP server:") {
			t.Fatal("MCP still announced")
		}
	})
}

func TestEnvFile(t *testing.T) {
	t.Run("reads a .env file without overriding the environment", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), ".env")
		body := "# keys\nANTHROPIC_API_KEY=\"sk-ant-file\"\nexport PORT=9000\nHOST = 0.0.0.0\nDUST_TOKEN='from file'\nnot a pair\n"
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		env, d := testutil.Fastest(5, func() map[string]string {
			env := map[string]string{"PORT": "8787"}
			if err := loadEnvFile(path, env); err != nil {
				t.Fatal(err)
			}
			return env
		})
		testutil.Within(t, "reading .env", d, 10*time.Millisecond)
		want := map[string]string{"ANTHROPIC_API_KEY": "sk-ant-file", "PORT": "8787", "HOST": "0.0.0.0", "DUST_TOKEN": "from file"}
		if !maps.Equal(env, want) {
			t.Fatal(env)
		}
		if err := loadEnvFile(filepath.Join(t.TempDir(), "missing"), env); err != nil {
			t.Fatal("a missing file should be fine: ", err)
		}
	})
}
