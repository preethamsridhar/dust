package server

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// With no sign-in, anyone who reaches Dust is an admin: so it answers only requests addressed to this
// machine (or DUST_ALLOWED_HOSTS) from its own pages. Another site open in the same browser could
// otherwise send it a POST (no preflight for text/plain), or rebind a name to 127.0.0.1 and read it.
func TestNoSignInIsLocalOnly(t *testing.T) {
	e := newAppEnv(t, "", nil)
	body := map[string]any{"name": "Leads"}
	start := time.Now()
	for _, c := range []struct {
		name         string
		host, origin string
		want         int
	}{
		{"another site's page", "localhost:8787", "https://evil.example", 403},
		{"a name rebound to this machine", "dust.evil.example:8787", "http://dust.evil.example:8787", 403},
		{"a rebound name, no origin", "dust.evil.example", "", 403},
		{"its own page", "localhost:8787", "http://localhost:8787", 201},
		{"its own page on 127.0.0.1", "127.0.0.1:8787", "http://127.0.0.1:8787", 201},
		{"a script on this machine", "127.0.0.1:8787", "", 201},
	} {
		r := e.call("POST", "/tables", body, "Host", c.host, "Origin", c.origin)
		if r.status != c.want {
			t.Errorf("%s: %d %s", c.name, r.status, r.text)
		}
		if c.want == 403 && path(r.json, "error") == nil {
			t.Errorf("%s: no explanation: %s", c.name, r.text)
		}
	}
	testutil.Within(t, "six requests", time.Since(start), testutil.ColdCall)

	t.Run("DUST_ALLOWED_HOSTS adds a name", func(t *testing.T) {
		app := caller{t, NewApp(AppDeps{Store: e.store, Settings: e.settings, Runner: e.runner, Bus: e.bus, AllowedHosts: []string{"dust.lan"}})}
		if r := app.call("POST", "/tables", body, "Host", "dust.lan:8787", "Origin", "http://dust.lan:8787"); r.status != 201 {
			t.Fatal(r.status, r.text)
		}
	})
	t.Run("with a server token, the token decides", func(t *testing.T) {
		app := caller{t, NewApp(AppDeps{Store: e.store, Settings: e.settings, Runner: e.runner, Bus: e.bus, Token: "s3cret"})}
		if r := app.call("POST", "/tables", body, "Host", "dust.example.com", "Authorization", "Bearer s3cret"); r.status != 201 {
			t.Fatal(r.status, r.text)
		}
	})
}
