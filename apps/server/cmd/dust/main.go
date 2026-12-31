// Command dust is the Dust server: the web app, the HTTP API, inbound webhooks and the MCP
// server, in one process over one SQLite file. With a command (dust tables, dust import, dust run,
// dust export…) it is the command line instead, talking to a running server: see internal/cli.
//
// Settings come from the environment: PORT (8787), HOST (127.0.0.1), DUST_DB (data/dust.db),
// DUST_WEB_DIR (the built web app), DUST_TOKEN, DUST_MCP (off to turn /mcp off),
// DUST_ALLOWED_HOSTS, provider keys such as ANTHROPIC_API_KEY, and DUST_HUBSPOT_API_URL /
// DUST_SALESFORCE_API_URL / DUST_PIPEDRIVE_API_URL / DUST_ATTIO_API_URL (stand-in CRMs for the browser tests), and DUST_STANDIN_URL (one
// stand-in for every provider, HTTP column and signal call, for demos and tests).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/cli"
	"github.com/preethamsridhar/dust/apps/server/internal/server"
	"github.com/preethamsridhar/dust/apps/server/internal/standin"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

func main() {
	args := os.Args[1:]
	if cli.IsCommand(args) {
		// dust tables, dust import …: the command line, against a running server.
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		code := cli.Run(ctx, args, server.EnvMap(), os.Stdin, os.Stdout, os.Stderr)
		stop()
		os.Exit(code)
	}
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}
	envFile := flag.String("env-file", "", "read KEY=VALUE settings from this file if it exists (the environment wins)")
	if err := flag.CommandLine.Parse(args); err != nil {
		log.Fatal(err)
	}
	env := server.EnvMap()
	if *envFile != "" {
		if err := loadEnvFile(*envFile, env); err != nil {
			log.Fatal(err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, env, os.Stdout, nil); err != nil {
		log.Fatal(err)
	}
}

// loadEnvFile adds a .env file's KEY=VALUE lines to env, never replacing what is already set.
// A missing file is fine. Blank lines and # comments are skipped; one pair of quotes is removed.
func loadEnvFile(path string, env map[string]string) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export "))
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || strings.HasPrefix(k, "#") {
			continue
		}
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		if _, set := env[k]; !set {
			env[k] = v
		}
	}
	return nil
}

var mcpOff = regexp.MustCompile(`(?i)^(0|off|false|no)$`)

// run serves until ctx ends, then shuts down cleanly. ready, if set, gets the address it listens on.
func run(ctx context.Context, env map[string]string, out io.Writer, ready func(addr string)) error {
	get := func(k, fallback string) string {
		if v := env[k]; v != "" {
			return v
		}
		return fallback
	}
	host, port := get("HOST", "127.0.0.1"), get("PORT", "8787")
	dbPath, err := filepath.Abs(get("DUST_DB", filepath.Join("data", "dust.db")))
	if err != nil {
		return err
	}
	webDir := get("DUST_WEB_DIR", defaultWebDir())
	token := env["DUST_TOKEN"]
	if host != "127.0.0.1" && host != "localhost" && token == "" {
		fmt.Fprintln(out, "warning: listening on a public interface without DUST_TOKEN; anyone who can reach it can use your API keys")
	}

	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return err
	}
	st, err := store.Open(dbPath)
	if err != nil {
		return fmt.Errorf("opening %s: %w", dbPath, err)
	}
	defer st.Close()
	if _, err := st.StopUnfinishedRuns(); err != nil {
		return err
	}
	if n, err := st.ResetStuckCells(); err != nil {
		return err
	} else if n > 0 {
		fmt.Fprintf(out, "reset %d row(s) left mid-run by the last shutdown\n", n)
	}

	settings := server.NewSettings(st, env)
	bus := server.NewEventBus()
	signals := &server.SignalHub{Store: st, Bus: bus, Settings: settings}
	opts := server.RunnerOptions{
		Store: st, Settings: settings, Bus: bus,
		MakeResearcher: func(key string) (server.Researcher, error) { return server.NewClaudeResearcher(key) },
		OnSignal:       signals.Record,
	}
	outreachAuthorize := ""
	if raw := env["DUST_STANDIN_URL"]; raw != "" {
		outreachAuthorize = strings.TrimRight(raw, "/") + "/api.outreach.io/oauth/authorize"
		s, err := standin.New(raw)
		if err != nil {
			return err
		}
		opts.Fetch, opts.ResolveHost, opts.ResolveMx = s.Fetch, s.ResolveHost, s.ResolveMx
		signals.Fetch, signals.ResolveHost = s.Fetch, s.ResolveHost
		fmt.Fprintf(out, "warning: stand-in mode: every provider, HTTP column and signal call goes to %s (DUST_STANDIN_URL, for demos and tests only)\n", raw)
	}
	runner := server.NewRunner(opts)
	scheduler := &server.Scheduler{Store: st, Runner: runner}
	scheduler.Start()
	defer scheduler.Stop()
	if n, err := st.FailRunningPushes(); err != nil {
		return err
	} else if n > 0 {
		fmt.Fprintf(out, "marked %d CRM push(es) cut off by the last shutdown as failed\n", n)
	}
	crm := &server.CrmPusher{Store: st, Settings: settings, Bus: bus, BaseURL: env["DUST_HUBSPOT_API_URL"], SalesforceURL: env["DUST_SALESFORCE_API_URL"], PipedriveURL: env["DUST_PIPEDRIVE_API_URL"], AttioURL: env["DUST_ATTIO_API_URL"]}
	sender := &server.SendPusher{Store: st, Settings: settings, Bus: bus, Runner: runner, OutreachAuthorizeURL: outreachAuthorize}
	crmSync := &server.CrmSyncer{Store: st, CRM: crm, Runner: runner, Bus: bus}
	crmSync.Start()
	refresher := &server.WarehouseRefresher{Store: st, Settings: settings, Runner: runner, Bus: bus}
	refresher.Start()
	hooks := &server.InboundHooks{Ops: &server.Ops{Store: st, Runner: runner, Bus: bus, Scheduler: scheduler}}
	signals.Champions = &server.ChampionTracker{Ops: hooks.Ops}
	automations := &server.Automations{Store: st, Bus: bus, Sender: sender, CRM: crm, Fetch: opts.Fetch, ResolveHost: opts.ResolveHost}
	automations.Start()
	agentTasks := &server.AgentTasks{Store: st, Settings: settings}
	agentTasks.Start()
	mcp := !mcpOff.MatchString(env["DUST_MCP"])
	var allowed []string
	for _, h := range strings.Split(env["DUST_ALLOWED_HOSTS"], ",") {
		if h = strings.TrimSpace(h); h != "" {
			allowed = append(allowed, h)
		}
	}
	app := server.NewApp(server.AppDeps{
		Store: st, Settings: settings, Runner: runner, Bus: bus, Scheduler: scheduler, CRM: crm, CrmSync: crmSync, Hooks: hooks, Sender: sender, Refresher: refresher, Automations: automations, AgentTasks: agentTasks,
		Token: token, WebDir: webDir, DisableMCP: !mcp, AllowedHosts: allowed,
	})

	ln, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return err
	}
	shown := host
	if host == "0.0.0.0" {
		shown = "localhost"
	}
	_, realPort, _ := net.SplitHostPort(ln.Addr().String())
	fmt.Fprintf(out, "dust listening on http://%s\n", net.JoinHostPort(shown, realPort))
	fmt.Fprintf(out, "database: %s\n", dbPath)
	if mcp {
		needs := ""
		if token != "" {
			needs = " (needs DUST_TOKEN)"
		}
		fmt.Fprintf(out, "MCP server: http://%s/mcp%s\n", net.JoinHostPort(shown, realPort), needs)
	}
	// No WriteTimeout: the table event stream (SSE) stays open.
	srv := &http.Server{Handler: app, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	if ready != nil {
		ready(ln.Addr().String())
	}

	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	// Let requests in flight finish, but don't wait on open event streams for long.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	// Scheduled task runs are stopped, and logged as stopped, rather than cut off.
	agentTasks.Stop()
	automations.Stop()
	crmSync.Stop()
	refresher.Stop()
	crm.Wait()
	sender.Stop()
	agentTasks.Wait()
	signals.Flush()
	return nil
}

// defaultWebDir finds the built web app: next to the binary (apps/server/bin -> apps/web/dist),
// or from the working directory.
func defaultWebDir() string {
	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "..", "..", "web", "dist"))
	}
	candidates = append(candidates, filepath.Join("..", "web", "dist"), filepath.Join("apps", "web", "dist"), "web")
	for _, dir := range candidates {
		if fi, err := os.Stat(filepath.Join(dir, "index.html")); err == nil && !fi.IsDir() {
			abs, _ := filepath.Abs(dir)
			return abs
		}
	}
	return ""
}
