package server

import (
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestFivetranExport(t *testing.T) {
	e := newAppEnv(t, "", nil)
	leads := e.importTable()
	base := "/tables/" + leads.id + "/export/fivetran"

	info := e.call("GET", base, nil)
	expectMatch(t, "before", info.json, map[string]any{"last": nil})

	start := time.Now()
	res := e.call("POST", base, map[string]any{"url": "https://webhooks.fivetran.com/webhooks/ft_ok", "header": "X-Dust-Secret", "secret": "s3cret"})
	testutil.Within(t, "sending a table to a stand-in Fivetran", time.Since(start), testutil.ColdCall)
	if res.status != 200 {
		t.Fatal(res.status, res.text)
	}
	expectMatch(t, "sent", res.json, map[string]any{"rows": float64(3), "batches": float64(1)})
	e.mu.Lock()
	sent, secrets := append([]map[string]any(nil), e.fivetran...), append([]string(nil), e.fivetranSecrets...)
	e.mu.Unlock()
	if len(sent) != 3 || sent[0]["_dust_table"] != "Leads" || sent[0]["_dust_row_id"] == nil || secrets[0] != "s3cret" {
		t.Fatal(sent, secrets)
	}

	// Remembered for next time; the secret stays on the server.
	info = e.call("GET", base, nil)
	expectMatch(t, "after", info.json, map[string]any{"last": map[string]any{"url": "https://webhooks.fivetran.com/webhooks/ft_ok", "header": "X-Dust-Secret", "hasSecret": true, "rows": float64(3)}})
	if strings.Contains(info.text, "s3cret") {
		t.Fatal("the secret reached the browser")
	}
	// Sending again with no body goes to the same place, with the same secret.
	if again := e.call("POST", base, map[string]any{}); again.status != 200 {
		t.Fatal(again.status, again.text)
	}
	e.mu.Lock()
	n, last := len(e.fivetran), e.fivetranSecrets[len(e.fivetranSecrets)-1]
	e.mu.Unlock()
	if n != 6 || last != "s3cret" {
		t.Fatal(n, last)
	}

	// Another connection doesn't get this one's secret: a new URL with the same header and no secret is refused.
	moved := e.call("POST", base, map[string]any{"url": "https://webhooks.fivetran.com/webhooks/ft_ok2", "header": "X-Dust-Secret"})
	if moved.status != 400 || !strings.Contains(moved.text, "give the secret for the X-Dust-Secret header") {
		t.Fatal(moved.status, moved.text)
	}

	for _, c := range []struct {
		body   map[string]any
		status int
		want   string
	}{
		{map[string]any{"url": "https://example.com/hook"}, 400, "a Fivetran webhook URL looks like"},
		{map[string]any{"url": "https://webhooks.fivetran.com/webhooks/gone", "header": ""}, 502, "Fivetran refused the rows (HTTP 404)"},
	} {
		if r := e.call("POST", base, c.body); r.status != c.status || !strings.Contains(r.text, c.want) {
			t.Errorf("%v: %d %s", c.body, r.status, r.text)
		}
	}
	if r := e.call("POST", "/tables/nope/export/fivetran", map[string]any{}); r.status != 404 {
		t.Fatal(r.status)
	}
}

// A webhook URL lets anyone who has it write to the warehouse, so viewers don't get to see it.
func TestFivetranViewers(t *testing.T) {
	start := time.Now()
	if allowed("viewer", "GET", "/api/tables/tbl_1/export/fivetran") == nil {
		t.Fatal("a viewer read the Fivetran webhook URL")
	}
	if allowed("editor", "GET", "/api/tables/tbl_1/export/fivetran") != nil || allowed("editor", "POST", "/api/tables/tbl_1/export/fivetran") != nil {
		t.Fatal("an editor can't send to Fivetran")
	}
	testutil.Within(t, "three role checks", time.Since(start), 5*time.Millisecond)
}
