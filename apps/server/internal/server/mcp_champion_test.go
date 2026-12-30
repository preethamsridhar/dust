package server

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestChampionTrackingOverMCP(t *testing.T) {
	e := newMCPEnv(t, mcpOpts{env: map[string]string{"APOLLO_API_KEY": "k"}})
	ops := &Ops{Store: e.store, Bus: NewEventBus()}
	if _, err := ops.TableFromRows("Customers", []string{"First name", "Last name", "LinkedIn URL", "Website"}, [][]string{{"Ada", "Lovelace", "https://www.linkedin.com/in/ada", "acme.example"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ops.TableFromRows("Champions", []string{"First name"}, nil); err != nil {
		t.Fatal(err)
	}
	c := e.connect("", "")
	job := map[string]any{"table": "Customers", "name": "Current company", "type": "enrichment", "schedule": "weekly",
		"enrichment": map[string]any{"recipe": "person_profile", "output": "company_name",
			"inputs": map[string]any{"first_name": "First name", "last_name": "Last name", "domain": "Website", "linkedin_url": "LinkedIn URL"}}}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range job {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
			if v == nil {
				delete(out, k)
			}
		}
		return out
	}

	start := time.Now()
	got := e.call(c, "add_column", with(map[string]any{"signal": "changed", "champions": "Champions"}))
	testutil.Within(t, "add_column with champion tracking", time.Since(start), testutil.ColdCall)
	// The target table is found by name and stored by id.
	champions, _ := e.store.ListTables()
	var target string
	for _, tb := range champions {
		if tb.Name == "Champions" {
			target = tb.ID
		}
	}
	expectMatch(t, "config", got, map[string]any{"signal": map[string]any{"when": "changed", "champions": map[string]any{"table": target}}})

	same := e.call(c, "add_column", with(map[string]any{"name": "Company now", "signal": "changed", "champions": "this table"}))
	expectMatch(t, "same table", same, map[string]any{"signal": map[string]any{"when": "changed", "champions": map[string]any{}}})

	mustMatch(t, "no schedule", e.fail(c, "add_column", with(map[string]any{"name": "X", "schedule": nil, "signal": "changed"})), "signal needs a schedule")
	mustMatch(t, "no such table", e.fail(c, "add_column", with(map[string]any{"name": "Y", "signal": "changed", "champions": "Nope"})), `no table "Nope"`)
	mustMatch(t, "champions need a signal", e.fail(c, "add_column", with(map[string]any{"name": "Z", "champions": "this table"})), `champions needs signal "changed"`)
}
