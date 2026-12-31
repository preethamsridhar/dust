package server

import (
	"net/http"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestFindProspectsOverMCP(t *testing.T) {
	apollo := &fakeApolloSearch{n: 30}
	e := newMCPEnv(t, mcpOpts{env: map[string]string{"APOLLO_API_KEY": "apollo-key"}, fetch: fakeFetch(map[string]http.Handler{"https://api.apollo.io/": apollo})})
	c := e.connect("", "")

	start := time.Now()
	got := e.call(c, "find_prospects", map[string]any{"kind": "people", "titles": []string{"VP Sales"}, "locations": []string{"Texas"}, "limit": 25})
	testutil.Within(t, "find_prospects against a local fake", time.Since(start), 2*testutil.ColdCall)
	expectMatch(t, "found", got, map[string]any{
		"table": "People: VP Sales, Texas", "rows": 25, "total": 30, "credits": 25,
		"summary": "Found 25 people with Apollo (of 30 matches) · 25 credits.",
		"columns": []any{"First name", "Last name", "Title", "Company", "Company domain", "Email", "LinkedIn URL", "Location"},
	})
	if id, _ := got["table_id"].(string); id == "" {
		t.Fatal(got)
	}
	// The new table can be read straight away.
	expectMatch(t, "listed", e.call(c, "list_tables", map[string]any{}), map[string]any{"tables": []any{map[string]any{"name": "People: VP Sales, Texas", "rows": 25}}})

	mustMatch(t, "no filters", e.fail(c, "find_prospects", map[string]any{"kind": "people"}), `add at least one filter`)
	mustMatch(t, "no key", e.fail(c, "find_prospects", map[string]any{"kind": "companies", "provider": "pdl", "keywords": []string{"fintech"}}), `add a People Data Labs API key`)
	mustMatch(t, "bad kind", e.fail(c, "find_prospects", map[string]any{"kind": "jobs", "titles": []string{"CTO"}}), `kind`)
	mustMatch(t, "lookalikes elsewhere", e.fail(c, "find_prospects", map[string]any{"kind": "companies", "provider": "apollo", "similar_to": []string{"attio.example"}}), `only Ocean.io finds lookalike companies`)

	start = time.Now()
	intent := e.call(c, "find_prospects", map[string]any{"kind": "companies", "technologies": []string{"Salesforce"}, "hiring": []string{"SDR"}, "funded_since": "2026-07-01"})
	testutil.Within(t, "find_prospects with buying signals against a local fake", time.Since(start), 2*testutil.ColdCall)
	expectMatch(t, "intent", intent, map[string]any{"table": "Companies: using Salesforce, hiring SDR, funded since 2026-07-01", "rows": 1})
	mustMatch(t, "intent elsewhere", e.fail(c, "find_prospects", map[string]any{"kind": "companies", "provider": "pdl", "technologies": []string{"Stripe"}}), `only Apollo filters by technology, hiring or funding`)

	mustMatch(t, "G2 intent elsewhere", e.fail(c, "find_prospects", map[string]any{"kind": "companies", "provider": "apollo", "intent_product": "dust-crm", "min_intent": 70}), `only G2 finds companies by buyer intent`)
	mustMatch(t, "G2 without a token", e.fail(c, "find_prospects", map[string]any{"kind": "companies", "intent_product": "dust-crm"}), `add a G2 API key in Settings`)

	nothing := newMCPEnv(t, mcpOpts{env: map[string]string{"APOLLO_API_KEY": "apollo-key"}, fetch: fakeFetch(map[string]http.Handler{"https://api.apollo.io/": &fakeApolloSearch{}})})
	expectMatch(t, "nothing", nothing.call(nothing.connect("", ""), "find_prospects", map[string]any{"kind": "people", "titles": []string{"Astronaut"}}),
		map[string]any{"table_id": nil, "rows": 0, "summary": "Nothing matched: try fewer or broader filters."})
}
