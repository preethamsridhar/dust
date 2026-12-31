package prospect

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const g2Intent = "data.g2.com/api/v2/products/dust-crm/buyer_intent"

var g2Key = map[string]string{"g2": "g2-token"}

func g2Fake(pages ...string) *fake {
	n := 0
	return &fake{routes: map[string]func(c call) (int, string){
		g2Intent: func(c call) (int, string) {
			if n >= len(pages) {
				return 200, `{"data":[],"links":{"next":null}}`
			}
			n++
			return 200, pages[n-1]
		},
	}}
}

func TestG2(t *testing.T) {
	g2Now = func() time.Time { return time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { g2Now = time.Now })

	t.Run("finds companies researching your product on G2, highest intent first, paging by cursor", func(t *testing.T) {
		f := g2Fake(
			`{"data":[
				{"id":"a","type":"buyer_intent","attributes":{"company_name":"Acme","company_domain":"www.acme.example","company_country":"United States","company_industry":"Software Publishers","company_employees":"1001-5000","company_intent_score":91.5,"total_activity":42,"last_seen_at":"2026-12-30T10:00:00Z"}},
				{"id":"b","type":"buyer_intent","attributes":{"company_name":"Globex","company_domain":"globex.example","company_intent_score":77,"total_activity":9,"last_seen_at":"2026-12-02T08:00:00Z"}}
			],"links":{"next":"https://data.g2.com/api/v2/products/dust-crm/buyer_intent?page%5Bafter%5D=cur2"}}`,
			`{"data":[
				{"id":"c","type":"buyer_intent","attributes":{"company_name":"Acme Corp","company_domain":"acme.example","company_intent_score":60,"total_activity":3}},
				{"id":"d","type":"buyer_intent","attributes":{"company_name":"Initech","company_domain":"initech.example","company_intent_score":75,"total_activity":5,"last_seen_at":"2026-12-20T08:00:00Z"}}
			],"links":{"next":null}}`,
		)
		res := search(t, f, g2Key, Query{Provider: "g2", Kind: Companies, Limit: 50, Filters: Filters{IntentProduct: "dust-crm", MinIntent: 70}})
		equal(t, res.Header, []string{"Company", "Domain", "Intent score", "Activity", "Last seen", "Country", "Industry", "Employees"})
		// Acme's second row (another product's activity) is a repeat of its domain, and is dropped.
		equal(t, res.Rows, [][]string{
			{"Acme", "acme.example", "91.5", "42", "2026-12-30", "United States", "Software Publishers", "1001-5000"},
			{"Globex", "globex.example", "77", "9", "2026-12-02", "", "", ""},
			{"Initech", "initech.example", "75", "5", "2026-12-20", "", "", ""},
		})
		equal(t, res.Credits, 0.0)
		calls := f.to(g2Intent)
		equal(t, len(calls), 2)
		q := calls[0].url.Query()
		equal(t, calls[0].header.Get("Authorization"), "Bearer g2-token")
		equal(t, q.Get("dimensions"), "company_name,company_domain,company_country,company_industry,company_employees,company_intent_score")
		equal(t, q.Get("measures"), "total_activity,last_seen_at")
		equal(t, q.Get("sort"), "-company_intent_score")
		equal(t, q.Get("page[size]"), "50")
		equal(t, q.Get("dimension_filters[company_intent_score_gteq]"), "70")
		// Activity in the last 30 days unless told otherwise.
		equal(t, q.Get("dimension_filters[day_gteq]"), "2026-12-01")
		equal(t, calls[1].url.Query().Get("page[after]"), "cur2")
	})

	t.Run("only these domains, in the last week", func(t *testing.T) {
		f := g2Fake(`{"data":[],"links":{"next":null}}`)
		search(t, f, g2Key, Query{Provider: "g2", Kind: Companies, Limit: 10, Filters: Filters{IntentProduct: "dust-crm", ActiveDays: 7, Domains: []string{"acme.example", "https://globex.example/"}}})
		q := f.to(g2Intent)[0].url.Query()
		equal(t, q.Get("dimension_filters[company_domain_in]"), "acme.example,globex.example")
		equal(t, q.Get("dimension_filters[day_gteq]"), "2026-12-24")
		equal(t, q.Get("dimension_filters[company_intent_score_gteq]"), "")
	})

	t.Run("a company with no domain is counted as left out, not dropped unseen", func(t *testing.T) {
		f := g2Fake(`{"data":[
			{"id":"a","attributes":{"company_name":"Acme","company_domain":"acme.example","company_intent_score":80}},
			{"id":"b","attributes":{"company_name":"Hooli","company_domain":"","company_intent_score":72}},
			{"id":"c","attributes":{"company_name":"Vandelay","company_intent_score":71}}
		],"links":{"next":null}}`)
		res := search(t, f, g2Key, Query{Provider: "g2", Kind: Companies, Limit: 10, Filters: Filters{IntentProduct: "dust-crm"}})
		equal(t, len(res.Rows), 1)
		equal(t, res.Skipped, 2)
		equal(t, res.Total, 3)
	})

	t.Run("a next link to another host is not followed", func(t *testing.T) {
		f := g2Fake(`{"data":[{"id":"a","attributes":{"company_name":"Acme","company_domain":"acme.example","company_intent_score":80}}],"links":{"next":"https://evil.example/steal?page%5Bafter%5D=x"}}`)
		res := search(t, f, g2Key, Query{Provider: "g2", Kind: Companies, Limit: 10, Filters: Filters{IntentProduct: "dust-crm"}})
		equal(t, len(res.Rows), 1)
		equal(t, len(f.calls), 1)
	})

	t.Run("G2's refusals in words", func(t *testing.T) {
		for _, c := range []struct {
			status int
			body   string
			want   string
		}{
			{401, `{"errors":[{"status":"401","title":"Bad Credentials"}]}`, "G2: API key rejected"},
			{403, `{"errors":[{"status":"403","title":"Forbidden"}]}`, "G2: API key rejected"},
			{404, `{"errors":[{"status":"404","title":"Not Found"}]}`, "G2: no product dust-crm on your G2 account: use its id or the slug in g2.com/products/<slug>"},
			{400, `{"errors":[{"status":"400","title":"Invalid parameter: \"dimensions\" contains unknown items"}]}`, `G2: Invalid parameter: "dimensions" contains unknown items`},
		} {
			f := &fake{routes: map[string]func(c call) (int, string){g2Intent: func(call) (int, string) { return c.status, c.body }}}
			start := time.Now()
			_, err := Search(context.Background(), f.pc(g2Key), Query{Provider: "g2", Kind: Companies, Limit: 10, Filters: Filters{IntentProduct: "dust-crm"}})
			testutil.Within(t, "a refused G2 search", time.Since(start), testutil.ColdCall)
			if err == nil || err.Error() != c.want {
				t.Errorf("%d: got %v, want %q", c.status, err, c.want)
			}
		}
	})

	f := &fake{}
	for _, c := range []struct {
		name string
		q    Query
		want string
	}{
		{"people", Query{Provider: "g2", Kind: People, Limit: 10, Filters: Filters{IntentProduct: "dust-crm"}}, "G2 finds companies, not people"},
		{"no product", Query{Provider: "g2", Kind: Companies, Limit: 10, Filters: Filters{Domains: []string{"acme.example"}}}, "G2: name your product on G2 (its slug, as in g2.com/products/<slug>)"},
		{"other filters", Query{Provider: "g2", Kind: Companies, Limit: 10, Filters: Filters{IntentProduct: "dust-crm", Keywords: []string{"fintech"}}}, "G2: use your product, a minimum intent score, recent activity or domains"},
		{"score range", Query{Provider: "g2", Kind: Companies, Limit: 10, Filters: Filters{IntentProduct: "dust-crm", MinIntent: 120}}, "the minimum intent score is from 0 to 100"},
		{"days", Query{Provider: "g2", Kind: Companies, Limit: 10, Filters: Filters{IntentProduct: "dust-crm", ActiveDays: 400}}, "recent activity is from 1 to 365 days"},
		{"intent elsewhere", Query{Provider: "apollo", Kind: Companies, Limit: 10, Filters: Filters{IntentProduct: "dust-crm"}}, "only G2 finds companies by buyer intent: pick it to use them"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := Search(context.Background(), f.pc(map[string]string{"g2": "t", "apollo": "a"}), c.q)
			var in *InputError
			if !errors.As(err, &in) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want input error %q", err, c.want)
			}
		})
	}
	if len(f.calls) != 0 {
		t.Fatal("refused searches still called out")
	}
}
