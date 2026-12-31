package prospect

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const oceanSearch = "api.ocean.io/v3/search/companies"

var oceanKey = map[string]string{"ocean": "oc-321"}

// oceanPage is n lookalike companies numbered from first, with a cursor when more follow.
func oceanPage(first, n int, after string, total int) string {
	var cs []string
	for i := first; i < first+n; i++ {
		cs = append(cs, fmt.Sprintf(`{"company":{"domain":"look%d.example","name":"Lookalike %d","companySize":"51-200","employeeCountLinkedin":120,"primaryCountry":"de",
"industries":["Software","B2B"],"yearFounded":2015,"medias":{"linkedin":{"url":"https://www.linkedin.com/company/look%d","handle":"look%d"}}},"relevance":"A"}`, i, i, i, i))
	}
	cursor := ""
	if after != "" {
		cursor = fmt.Sprintf(`,"searchAfter":%q`, after)
	}
	return fmt.Sprintf(`{"companies":[%s],"total":%d%s}`, strings.Join(cs, ","), total, cursor)
}

func TestOcean(t *testing.T) {
	t.Run("lookalikes: finds companies like the seeds, pages with searchAfter and pays 0.2 credits a company", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){
			oceanSearch: func(c call) (int, string) {
				if c.body["searchAfter"] == nil {
					return 200, oceanPage(0, 3, "cur-2", 40)
				}
				return 200, oceanPage(3, 2, "cur-3", 40)
			},
		}}
		res := search(t, f, oceanKey, Query{Provider: "ocean", Kind: Companies, Limit: 5, Filters: Filters{
			SimilarTo: []string{"https://www.attio.com/", "hubspot.com"}, Locations: []string{"DE", "us"}, Domains: nil, MinEmployees: 50, MaxEmployees: 500,
		}})
		equal(t, len(res.Rows), 5)
		equal(t, res.Rows[0], []string{"Lookalike 0", "look0.example", "Software", "120", "DE", "2015", "https://www.linkedin.com/company/look0"})
		equal(t, res.Total, 40)
		equal(t, res.Credits, 1.0) // 5 companies at 0.2
		calls := f.to(oceanSearch)
		equal(t, len(calls), 2)
		equal(t, calls[0].method, "POST")
		equal(t, calls[0].header.Get("X-Api-Token"), "oc-321")
		equal(t, calls[0].url.Query().Get("apiToken"), "") // never both: Ocean.io refuses that
		equal[any](t, calls[0].body, map[string]any{"size": float64(5), "companiesFilters": map[string]any{
			"lookalikeDomains":      []any{"attio.com", "hubspot.com"},
			"primaryLocations":      map[string]any{"includeCountries": []any{"de", "us"}},
			"employeeCountLinkedin": map[string]any{"from": float64(50), "to": float64(500)},
		}})
		equal[any](t, calls[1].body["searchAfter"], "cur-2")
		equal[any](t, calls[1].body["size"], float64(2))
	})

	t.Run("stops when Ocean.io sends no cursor", func(t *testing.T) {
		f := &fake{routes: map[string]func(c call) (int, string){oceanSearch: func(call) (int, string) { return 200, oceanPage(0, 2, "", 2) }}}
		res := search(t, f, oceanKey, Query{Provider: "ocean", Kind: Companies, Limit: 100, Filters: Filters{SimilarTo: []string{"attio.com"}}})
		equal(t, len(res.Rows), 2)
		equal(t, len(f.to(oceanSearch)), 1)
		equal(t, res.Credits, 0.4)
	})

	t.Run("only companies, and only filters Ocean.io takes", func(t *testing.T) {
		f := &fake{}
		for _, c := range []struct {
			q    Query
			want string
		}{
			{Query{Provider: "ocean", Kind: People, Limit: 5, Filters: Filters{Titles: []string{"CEO"}}}, "Ocean.io finds companies, not people"},
			{Query{Provider: "ocean", Kind: Companies, Limit: 5, Filters: Filters{Keywords: []string{"fintech"}}}, "Ocean.io: use Similar to, Domains, Locations or a headcount"},
			{Query{Provider: "ocean", Kind: Companies, Limit: 5, Filters: Filters{Locations: []string{"Germany"}}}, "Ocean.io takes countries as two-letter codes"},
			{Query{Provider: "apollo", Kind: Companies, Limit: 5, Filters: Filters{SimilarTo: []string{"attio.com"}}}, "only Ocean.io finds lookalike companies"},
		} {
			_, err := Search(context.Background(), f.pc(map[string]string{"ocean": "k", "apollo": "k"}), c.q)
			var ie *InputError
			if !errors.As(err, &ie) || !strings.Contains(ie.Message, c.want) {
				t.Fatalf("%+v: %v", c.q.Filters, err)
			}
		}
		equal(t, len(f.calls), 0)
	})

	t.Run("says why Ocean.io refused", func(t *testing.T) {
		for _, c := range []struct {
			status int
			body   string
			want   string
		}{
			{403, `{"detail":"Invalid API token"}`, "Ocean.io: API key rejected"},
			{401, `{"detail":"Unauthorized"}`, "Ocean.io: API key rejected"},
			{402, `{"detail":"Insufficient credits"}`, "Ocean.io: out of credits"},
			{403, `{"detail":"Token does not have permission for this operation"}`, "Ocean.io: Token does not have permission"},
			{400, `{}`, "Ocean.io: refused the search"},
			{422, `{"detail":[{"loc":["body","companiesFilters","companySizes",0],"msg":"'XL' is not a valid company size","type":"enum"}]}`, "Ocean.io: 'XL' is not a valid company size"},
		} {
			f := &fake{routes: map[string]func(c call) (int, string){oceanSearch: func(call) (int, string) { return c.status, c.body }}}
			_, err := Search(context.Background(), f.pc(oceanKey), Query{Provider: "ocean", Kind: Companies, Limit: 5, Filters: Filters{SimilarTo: []string{"attio.com"}}})
			var pe *core.ProviderError
			if !errors.As(err, &pe) || !strings.Contains(pe.Message, c.want) {
				t.Fatalf("%d: %v", c.status, err)
			}
		}
	})
}

func TestSummaryFractionalCredits(t *testing.T) {
	start := time.Now()
	got := Summary(Companies, "Ocean.io", 7, 310, 0, 1.4)
	testutil.Within(t, "a search summary", time.Since(start), time.Millisecond)
	equal(t, got, "Found 7 companies with Ocean.io (of 310 matches) · 1.4 credits.")
	equal(t, Summary(Companies, "Apollo", 2, 2, 0, 1), "Found 2 companies with Apollo · 1 credit.")
}
