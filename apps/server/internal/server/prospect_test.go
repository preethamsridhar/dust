package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/prospect"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// fakeApolloSearch serves Apollo's people search and bulk enrichment for n people at acme.example.
type fakeApolloSearch struct {
	n int
	// hidden: Apollo can't reveal anyone it found.
	hidden bool
	calls  atomic.Int32
	// query is the last company search's query.
	query atomic.Value
}

func (f *fakeApolloSearch) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls.Add(1)
	if r.Header.Get("x-api-key") != "apollo-key" {
		w.WriteHeader(401)
		return
	}
	switch r.URL.Path {
	case "/api/v1/mixed_people/api_search":
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		per, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
		var people []string
		for i := (page - 1) * per; i < page*per && i < f.n; i++ {
			people = append(people, fmt.Sprintf(`{"id":"p%d","first_name":"Person%d","last_name_obfuscated":"Ex***e","title":"VP Sales"}`, i, i))
		}
		fmt.Fprintf(w, `{"total_entries":%d,"people":[%s]}`, f.n, strings.Join(people, ","))
	case "/api/v1/people/bulk_match":
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Details []struct{ ID string } `json:"details"`
		}
		_ = json.Unmarshal(raw, &body)
		var out []string
		for _, d := range body.Details {
			if f.hidden {
				out = append(out, "null")
				continue
			}
			i, _ := strconv.Atoi(strings.TrimPrefix(d.ID, "p"))
			out = append(out, fmt.Sprintf(`{"first_name":"Person%d","last_name":"Example","title":"VP Sales","email":"person%d@acme.example",
				"organization":{"name":"Acme","primary_domain":"acme.example"}}`, i, i))
		}
		fmt.Fprintf(w, `{"matches":[%s]}`, strings.Join(out, ","))
	case "/api/v1/mixed_companies/search":
		f.query.Store(r.URL.Query())
		fmt.Fprint(w, `{"pagination":{"total_entries":1,"total_pages":1},"organizations":[{"id":"o1","name":"Acme","primary_domain":"acme.example"}]}`)
	default:
		w.WriteHeader(404)
	}
}

func newProspectEnv(t *testing.T, env map[string]string, apollo http.Handler) caller {
	s := memStore(t)
	settings := NewSettings(s, env)
	bus := NewEventBus()
	fetch := fakeFetch(map[string]http.Handler{"https://api.apollo.io/": apollo})
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: fetch})
	return caller{t, NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus})}
}

func TestFindProspects(t *testing.T) {
	t.Run("finds people with Apollo into a new table the waterfalls can enrich", func(t *testing.T) {
		apollo := &fakeApolloSearch{n: 250}
		e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key"}, apollo)
		start := time.Now()
		res := e.call("POST", "/tables/find", map[string]any{"provider": "apollo", "kind": "people", "limit": 120,
			"filters": map[string]any{"titles": []string{"VP Sales"}, "locations": []string{"Texas"}}})
		// 2 search pages and 12 enrichment batches.
		testutil.Within(t, "finding 120 people", time.Since(start), time.Second)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "result", res.obj(), map[string]any{"rows": 120, "total": 250, "skipped": 0, "credits": 120,
			"table": map[string]any{"name": "People: VP Sales, Texas", "rowCount": 120}})
		id := path(res.json, "table", "id").(string)
		snap := e.call("GET", "/tables/"+id, nil).obj()
		var names []any
		for _, c := range snap["columns"].([]any) {
			names = append(names, path(c, "name"))
		}
		expectMatch(t, "columns", names, []any{"First name", "Last name", "Title", "Company", "Company domain", "Email", "LinkedIn URL", "Location"})
		first := snap["rows"].([]any)[0]
		col := func(i int) string { return path(snap["columns"].([]any)[i], "id").(string) }
		if path(first, "cells", col(0), "value") != "Person0" || path(first, "cells", col(4), "value") != "acme.example" {
			t.Fatal(first)
		}
	})

	t.Run("names the table after the filters unless told otherwise", func(t *testing.T) {
		e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key"}, &fakeApolloSearch{n: 3})
		res := e.call("POST", "/tables/find", map[string]any{"provider": "apollo", "kind": "people", "name": "  Texas sales leaders  ",
			"filters": map[string]any{"titles": []string{"VP Sales"}}})
		expectMatch(t, "named", res.obj(), map[string]any{"rows": 3, "table": map[string]any{"name": "Texas sales leaders"}})
	})

	t.Run("rows already paid for are kept when the provider fails part-way", func(t *testing.T) {
		apollo := &fakeApolloSearch{n: 30}
		batches := 0
		broke := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/people/bulk_match" {
				if batches++; batches > 1 {
					w.WriteHeader(402)
					return
				}
			}
			apollo.ServeHTTP(w, r)
		})
		e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key"}, broke)
		res := e.call("POST", "/tables/find", map[string]any{"provider": "apollo", "kind": "people", "limit": 30, "filters": map[string]any{"titles": []string{"CTO"}}})
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "partial", res.obj(), map[string]any{"rows": 10, "credits": 10, "partial": "Apollo: out of credits (stopped after 10 people)"})
	})

	t.Run("no match creates no table", func(t *testing.T) {
		e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key"}, &fakeApolloSearch{n: 0})
		res := e.call("POST", "/tables/find", map[string]any{"provider": "apollo", "kind": "people", "filters": map[string]any{"titles": []string{"Astronaut"}}})
		if res.status != 200 || res.obj()["table"] != nil || res.obj()["rows"] != float64(0) {
			t.Fatal(res.status, res.text)
		}
		if n := len(e.call("GET", "/tables", nil).list()); n != 0 {
			t.Fatalf("%d tables", n)
		}
	})

	t.Run("refuses a bad search before calling the provider, and explains a provider's refusal", func(t *testing.T) {
		apollo := &fakeApolloSearch{n: 5}
		e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key"}, apollo)
		for _, c := range []struct {
			body map[string]any
			want string
		}{
			{map[string]any{"provider": "apollo", "kind": "people", "filters": map[string]any{}}, "add at least one filter"},
			{map[string]any{"provider": "apollo", "kind": "people", "limit": 5000, "filters": map[string]any{"titles": []string{"CTO"}}}, "limit must be from 1 to 1,000"},
			{map[string]any{"provider": "apollo", "kind": "people", "filters": map[string]any{"titles": "CTO"}}, "filters.titles must be a list of text"},
			{map[string]any{"provider": "apollo", "kind": "people", "filters": map[string]any{"minEmployees": -3}}, "employee counts can't be negative"},
			{map[string]any{"provider": "apollo", "kind": "people", "filters": map[string]any{"minEmployees": 1.5}}, "filters.minEmployees must be a whole number"},
			{map[string]any{"provider": "apollo", "kind": "people", "name": strings.Repeat("x", 201), "filters": map[string]any{"titles": []string{"CTO"}}}, "name must be text, up to 200 characters"},
		} {
			res := e.call("POST", "/tables/find", c.body)
			if res.status != 400 || res.obj()["error"] != c.want {
				t.Fatalf("%v: %d %s", c.body, res.status, res.text)
			}
		}
		if apollo.calls.Load() != 0 {
			t.Fatal("called Apollo for a refused search")
		}

		bad := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "wrong"}, apollo)
		res := bad.call("POST", "/tables/find", map[string]any{"provider": "apollo", "kind": "people", "filters": map[string]any{"titles": []string{"CTO"}}})
		if res.status != 502 || res.obj()["error"] != "Apollo: API key rejected" {
			t.Fatal(res.status, res.text)
		}

		none := newProspectEnv(t, nil, apollo)
		res = none.call("POST", "/tables/find", map[string]any{"provider": "apollo", "kind": "people", "filters": map[string]any{"titles": []string{"CTO"}}})
		if res.status != 400 || res.obj()["error"] != "add an Apollo API key in Settings to search" {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("lists the providers that can search, which have a key, and what a search costs", func(t *testing.T) {
		e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key"}, &fakeApolloSearch{})
		start := time.Now()
		res := e.call("GET", "/find/providers", nil)
		testutil.Within(t, "listing search providers", time.Since(start), testutil.ColdCall)
		expectMatch(t, "providers", res.list(), []any{
			map[string]any{"id": "apollo", "name": "Apollo", "configured": true},
			map[string]any{"id": "pdl", "name": "People Data Labs", "configured": false},
			map[string]any{"id": "prospeo", "name": "Prospeo", "configured": false},
			map[string]any{"id": "ocean", "name": "Ocean.io", "configured": false},
			map[string]any{"id": "g2", "name": "G2", "configured": false},
		})
		if !strings.Contains(path(res.list()[0], "cost", "people").(string), "Searching is free") {
			t.Fatal(res.text)
		}
	})
}

func TestFindProspectsReviewed(t *testing.T) {
	t.Run("without a provider, searches with the first one that has a key", func(t *testing.T) {
		e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key"}, &fakeApolloSearch{n: 3})
		start := time.Now()
		res := e.call("POST", "/tables/find", map[string]any{"kind": "people", "filters": map[string]any{"titles": []string{"CTO"}}})
		testutil.Within(t, "finding 3 people", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("people found but none revealed make no table, and the counts say why", func(t *testing.T) {
		e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key"}, &fakeApolloSearch{n: 5, hidden: true})
		res := e.call("POST", "/tables/find", map[string]any{"kind": "people", "filters": map[string]any{"titles": []string{"CTO"}}})
		if res.status != 200 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "result", res.obj(), map[string]any{"rows": 0, "total": 5, "skipped": 5, "credits": 0})
	})

	t.Run("a search finishes even when whoever asked goes away, so what was paid for is kept", func(t *testing.T) {
		s := memStore(t)
		settings := NewSettings(s, map[string]string{"APOLLO_API_KEY": "apollo-key"})
		bus := NewEventBus()
		apollo := fakeFetch(map[string]http.Handler{"https://api.apollo.io/": &fakeApolloSearch{n: 30}})
		// Like a real client, a request on an ended context fails.
		fetch := func(r *http.Request) (*http.Response, error) {
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			return apollo(r)
		}
		runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: fetch})
		ops := &Ops{Store: s, Runner: runner, Bus: bus}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		start := time.Now()
		res, err := ops.FindProspects(ctx, FindRequest{Query: prospect.Query{Provider: "apollo", Kind: prospect.People, Limit: 30, Filters: prospect.Filters{Titles: []string{"CTO"}}}})
		testutil.Within(t, "finding 30 people", time.Since(start), testutil.ColdCall)
		if err != nil || res.Table == nil || res.Rows != 30 {
			t.Fatal(err, res)
		}
	})
}

func TestFindLookalikes(t *testing.T) {
	t.Run("Ocean.io's key comes from OCEAN_API_KEY or Settings, in its own Search section, never sent to the browser", func(t *testing.T) {
		e := newProspectEnv(t, map[string]string{"OCEAN_API_KEY": "ocean-key"}, &fakeApolloSearch{})
		start := time.Now()
		res := e.call("GET", "/settings", nil)
		testutil.Within(t, "describing settings", time.Since(start), testutil.ColdCall)
		expectMatch(t, "search", path(res.json, "search"), []any{
			map[string]any{"id": "ocean", "name": "Ocean.io", "keyEnv": "OCEAN_API_KEY", "keySource": "env"},
			map[string]any{"id": "g2", "name": "G2", "keyEnv": "G2_API_TOKEN", "keySource": nil},
		})
		if strings.Contains(res.text, "ocean-key") {
			t.Fatal("the key reached the browser")
		}
		if set := e.call("PUT", "/settings", map[string]any{"keys": map[string]any{"ocean": "saved-key"}}); set.status != 200 {
			t.Fatal(set.status, set.text)
		}
		expectMatch(t, "search after save", path(e.call("GET", "/settings", nil).json, "search"), []any{map[string]any{"id": "ocean", "keySource": "settings"}, map[string]any{"id": "g2"}})
	})

	t.Run("without a provider, a lookalike search goes to Ocean.io, and a people search skips it", func(t *testing.T) {
		e := newProspectEnv(t, map[string]string{"OCEAN_API_KEY": "ocean-key", "APOLLO_API_KEY": "apollo-key"}, &fakeApolloSearch{n: 2})
		start := time.Now()
		res := e.call("POST", "/tables/find", map[string]any{"kind": "companies", "filters": map[string]any{"similarTo": []string{"attio.com"}}})
		testutil.Within(t, "a lookalike search", time.Since(start), testutil.ColdCall)
		// No stand-in Ocean.io here: that it was asked at all shows it was picked.
		if !strings.Contains(res.text, "Ocean.io") || strings.Contains(res.text, "only Ocean.io finds lookalike") {
			t.Fatal(res.status, res.text)
		}
		// Ocean.io comes after Apollo, and finds no people: a people search with only its key says so.
		e = newProspectEnv(t, map[string]string{"OCEAN_API_KEY": "ocean-key"}, &fakeApolloSearch{})
		res = e.call("POST", "/tables/find", map[string]any{"kind": "people", "filters": map[string]any{"titles": []string{"CTO"}}})
		if res.status != 400 || !strings.Contains(res.text, "add an Apollo API key in Settings") {
			t.Fatal(res.status, res.text)
		}
	})
}

func TestFindIntentFilters(t *testing.T) {
	apollo := &fakeApolloSearch{}
	e := newProspectEnv(t, map[string]string{"APOLLO_API_KEY": "apollo-key", "PDL_API_KEY": "pdl-key"}, apollo)
	start := time.Now()
	res := e.call("POST", "/tables/find", map[string]any{"kind": "companies", "filters": map[string]any{
		"technologies": []string{"Salesforce", "HubSpot"}, "hiring": []string{"SDR"}, "fundedSince": "2026-07-01", "locations": []string{"Germany"},
	}})
	testutil.Within(t, "an intent search (stand-in Apollo)", time.Since(start), testutil.ColdCall)
	if res.status != 201 {
		t.Fatal(res.status, res.text)
	}
	// Named for what it looked for.
	expectMatch(t, "table", res.json, map[string]any{"table": map[string]any{"name": "Companies: Germany, using Salesforce +1, hiring SDR, funded since 2026-07-01"}})
	q, _ := apollo.query.Load().(url.Values)
	if q.Get("latest_funding_date_range[min]") != "2026-07-01" || len(q["currently_using_any_of_technology_uids[]"]) != 2 || q.Get("q_organization_job_titles[]") != "SDR" {
		t.Fatal(q)
	}
	if bad := e.call("POST", "/tables/find", map[string]any{"kind": "companies", "filters": map[string]any{"fundedSince": 2026}}); bad.status != 400 || !strings.Contains(bad.text, "filters.fundedSince must be a date") {
		t.Fatal(bad.status, bad.text)
	}
}

func TestFindG2Intent(t *testing.T) {
	var got atomic.Value
	g2 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer g2-token" {
			w.WriteHeader(401)
			fmt.Fprint(w, `{"errors":[{"status":"401","title":"Bad Credentials"}]}`)
			return
		}
		got.Store(r.URL.Path + "?" + r.URL.RawQuery)
		fmt.Fprint(w, `{"data":[{"id":"a","type":"buyer_intent","attributes":{"company_name":"Acme","company_domain":"acme.example","company_intent_score":88,"total_activity":31,"last_seen_at":"2026-12-29T09:00:00Z"}}],"links":{"next":null}}`)
	})
	s := memStore(t)
	settings := NewSettings(s, map[string]string{"G2_API_TOKEN": "g2-token", "APOLLO_API_KEY": "apollo-key"})
	bus := NewEventBus()
	runner := NewRunner(RunnerOptions{Store: s, Settings: settings, Bus: bus, Fetch: fakeFetch(map[string]http.Handler{"https://data.g2.com/": g2, "https://api.apollo.io/": &fakeApolloSearch{}})})
	e := caller{t, NewApp(AppDeps{Store: s, Settings: settings, Runner: runner, Bus: bus})}

	start := time.Now()
	// No provider picked, Apollo has a key too: a search for your G2 product goes to G2.
	res := e.call("POST", "/tables/find", map[string]any{"kind": "companies", "filters": map[string]any{"intentProduct": "dust-crm", "minIntent": 70, "activeDays": 14}})
	testutil.Within(t, "a G2 intent search (stand-in G2)", time.Since(start), testutil.ColdCall)
	if res.status != 201 {
		t.Fatal(res.status, res.text)
	}
	expectMatch(t, "found", res.json, map[string]any{"provider": "g2", "rows": float64(1), "credits": float64(0),
		"table": map[string]any{"name": "Researching dust-crm on G2, intent 70+, last 14 days"}})
	q, _ := got.Load().(string)
	if !strings.HasPrefix(q, "/api/v2/products/dust-crm/buyer_intent?") || !strings.Contains(q, "company_intent_score_gteq%5D=70") {
		t.Fatal(q)
	}
	id := path(res.json, "table", "id").(string)
	cols := e.call("GET", "/tables/"+id, nil)
	if !strings.Contains(cols.text, `"Intent score"`) || !strings.Contains(cols.text, `"Last seen"`) {
		t.Fatal(cols.text)
	}
	// The token is a Find (search only) key in Settings, never sent to the browser.
	set := e.call("GET", "/settings", nil)
	expectMatch(t, "search", path(set.json, "search"), []any{map[string]any{"id": "ocean"}, map[string]any{"id": "g2", "keyEnv": "G2_API_TOKEN", "keySource": "env"}})
	if strings.Contains(set.text, "g2-token") {
		t.Fatal("the token reached the browser")
	}
	if bad := e.call("POST", "/tables/find", map[string]any{"kind": "companies", "filters": map[string]any{"minIntent": "high"}}); bad.status != 400 {
		t.Fatal(bad.status, bad.text)
	}
}
