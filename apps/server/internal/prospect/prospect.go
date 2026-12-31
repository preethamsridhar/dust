// Package prospect builds a list from scratch: it searches a data provider's database for people
// or companies that match some filters, with the user's own API key, and returns rows ready for a
// new table. The columns match what the enrichment waterfalls take (first and last name, company
// domain), so a found list can be enriched straight away.
package prospect

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// Kind is what to find.
type Kind string

const (
	People    Kind = "people"
	Companies Kind = "companies"
)

// MaxLimit is the most records one search returns: enough to build a list, small enough that a
// mistaken search can't spend a whole plan's credits.
const MaxLimit = 1000

// Filters narrow a search. Within a filter any value matches; every filter given must match.
type Filters struct {
	// Titles are job titles (people only).
	Titles []string `json:"titles,omitempty"`
	// Keywords match a company's industry or keywords.
	Keywords []string `json:"keywords,omitempty"`
	// Locations are places: a city, region or country. For people, where they are.
	Locations []string `json:"locations,omitempty"`
	// Domains limit the search to these companies (for people, where they work now).
	Domains []string `json:"domains,omitempty"`
	// MinEmployees and MaxEmployees bound the company's headcount; 0 means no bound.
	MinEmployees int `json:"minEmployees,omitempty"`
	MaxEmployees int `json:"maxEmployees,omitempty"`
	// SimilarTo are seed domains: find companies like these (lookalikes; Ocean.io only).
	SimilarTo []string `json:"similarTo,omitempty"`
	// Technologies are tools the company uses now, like Salesforce (Apollo only).
	Technologies []string `json:"technologies,omitempty"`
	// Hiring are job titles in the company's open job postings (companies; Apollo only).
	Hiring []string `json:"hiring,omitempty"`
	// FundedSince is a date, YYYY-MM-DD: the company's latest funding round was on or after it (companies; Apollo only).
	FundedSince string `json:"fundedSince,omitempty"`
	// IntentProduct is your product on G2, by id or slug: find companies researching it, its
	// category or its competitors (G2 only).
	IntentProduct string `json:"intentProduct,omitempty"`
	// MinIntent is the lowest G2 intent score, 0 to 100 (G2 only).
	MinIntent int `json:"minIntent,omitempty"`
	// ActiveDays counts G2 activity in the last this many days; 0 means 30 (G2 only).
	ActiveDays int `json:"activeDays,omitempty"`
}

// Query is one search.
type Query struct {
	Provider string
	Kind     Kind
	Filters  Filters
	Limit    int
}

// Result is what a search found, as a header and rows of text.
type Result struct {
	Header []string   `json:"header"`
	Rows   [][]string `json:"rows"`
	// Total is how many records the provider says match (more than Rows when the limit cut it).
	Total int `json:"total"`
	// Skipped are people found but not imported: the provider couldn't reveal who they are.
	Skipped int `json:"skipped"`
	// Credits are the provider credits the search spent.
	Credits float64 `json:"credits"`
	// Partial says why a search stopped early: the rows found before it failed are kept, since
	// they were paid for. Empty when it finished.
	Partial string `json:"partial,omitempty"`
}

// InputError is a search that can't be sent as asked: the caller's mistake, not the provider's.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

func inputErr(format string, args ...any) error {
	return &InputError{Message: fmt.Sprintf(format, args...)}
}

// Info describes a provider that can search.
type Info struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// KeyEnv and SignupURL are set for a source only search uses (no enrichment), whose key
	// Settings keeps in its own Search section.
	KeyEnv    string `json:"-"`
	SignupURL string `json:"-"`
	// Cost says what a search costs, per kind.
	Cost map[Kind]string `json:"cost"`
}

type searcher interface {
	search(ctx context.Context, pc *core.ProviderContext, key string, q Query) (Result, error)
}

var searchers = map[string]searcher{"apollo": apollo{}, "pdl": pdl{}, "prospeo": prospeo{}, "ocean": ocean{}, "g2": g2{}}

// Providers are the providers that can search, in the order the app offers them.
var Providers = []Info{
	{ID: "apollo", Name: "Apollo", Cost: map[Kind]string{
		People:    "Searching is free; each person revealed (full name, email, LinkedIn) costs 1 Apollo credit.",
		Companies: "1 Apollo credit per 100 companies.",
	}},
	{ID: "pdl", Name: "People Data Labs", Cost: map[Kind]string{
		People:    "1 People Data Labs credit per person found.",
		Companies: "1 People Data Labs credit per company found.",
	}},
	{ID: "prospeo", Name: "Prospeo", Cost: map[Kind]string{
		People:    "1 Prospeo credit per page of up to 25 people (no emails: the waterfalls find them). A page seen again within 30 days is free.",
		Companies: "1 Prospeo credit per page of up to 25 companies. A page seen again within 30 days is free.",
	}},
	{ID: "ocean", Name: "Ocean.io", KeyEnv: "OCEAN_API_KEY", SignupURL: "https://app.ocean.io/docs/getting-started/authentication", Cost: map[Kind]string{
		Companies: "0.2 Ocean.io credits per company found. The only source that finds lookalikes: companies like the ones you name.",
	}},
	{ID: "g2", Name: "G2", KeyEnv: "G2_API_TOKEN", SignupURL: "https://documentation.g2.com/docs/buyer-intent", Cost: map[Kind]string{
		Companies: "Part of your G2 Buyer Intent plan: no credits per company. Finds companies researching your product, its category or its competitors on G2.",
	}},
}

func providerName(id string) string {
	for _, p := range Providers {
		if p.ID == id {
			return p.Name
		}
	}
	return id
}

var (
	peopleHeader  = []string{"First name", "Last name", "Title", "Company", "Company domain", "Email", "LinkedIn URL", "Location"}
	companyHeader = []string{"Company", "Domain", "Industry", "Employees", "Location", "Founded", "LinkedIn URL"}
)

// Search runs a search with the key the provider context holds for the provider.
func Search(ctx context.Context, pc *core.ProviderContext, q Query) (Result, error) {
	s, ok := searchers[q.Provider]
	if !ok {
		return Result{}, inputErr("%s can't search; use apollo, pdl, prospeo, ocean or g2", q.Provider)
	}
	if q.Kind != People && q.Kind != Companies {
		return Result{}, inputErr("find people or companies")
	}
	if q.Limit < 1 || q.Limit > MaxLimit {
		return Result{}, inputErr("limit must be from 1 to 1,000")
	}
	f, err := clean(q.Kind, q.Filters)
	if err != nil {
		return Result{}, err
	}
	if len(f.SimilarTo) > 0 && q.Provider != "ocean" {
		return Result{}, inputErr("only Ocean.io finds lookalike companies: pick it to use Similar to")
	}
	if (f.IntentProduct != "" || f.MinIntent > 0 || f.ActiveDays > 0) && q.Provider != "g2" {
		return Result{}, inputErr("only G2 finds companies by buyer intent: pick it to use them")
	}
	if len(f.Technologies)+len(f.Hiring) > 0 || f.FundedSince != "" {
		if q.Provider != "apollo" {
			return Result{}, inputErr("only Apollo filters by technology, hiring or funding: pick it to use them")
		}
	}
	q.Filters = f
	key := pc.Keys[q.Provider]
	if key == "" {
		name := providerName(q.Provider)
		article := "a"
		if strings.ContainsRune("AEIOU", rune(name[0])) {
			article = "an"
		}
		return Result{}, inputErr("add %s %s API key in Settings to search", article, name)
	}
	res, err := s.search(ctx, pc, key, q)
	if err != nil {
		msg := err.Error()
		var pe *core.ProviderError
		if errors.As(err, &pe) {
			msg = pe.Message
		}
		if len(res.Rows) == 0 {
			if res.Credits > 0 {
				unit := "credits"
				if res.Credits == 1 {
					unit = "credit"
				}
				msg += fmt.Sprintf(" (%s %s spent)", strconv.FormatFloat(res.Credits, 'f', -1, 64), unit)
				if pe == nil {
					pe = &core.ProviderError{}
				}
			}
			if pe != nil {
				return res, &core.ProviderError{Message: providerName(q.Provider) + ": " + msg, Status: pe.Status, Retryable: pe.Retryable}
			}
			return res, err
		}
		what := "people"
		if q.Kind == Companies {
			what = "companies"
		}
		res.Partial = fmt.Sprintf("%s: %s (stopped after %s %s)", providerName(q.Provider), msg, commas(len(res.Rows)), what)
	}
	switch {
	case res.Header != nil:
		// The provider's own columns (G2's intent).
	case q.Kind == People:
		res.Header = peopleHeader
	default:
		res.Header = companyHeader
	}
	if res.Rows == nil {
		res.Rows = [][]string{}
	}
	return res, nil
}

// NoRows says why a search kept nothing: nothing matched, or the provider found people it
// couldn't reveal (which aren't charged).
func NoRows(kind Kind, provider string, skipped int) string {
	if skipped == 0 {
		return "Nothing matched: try fewer or broader filters."
	}
	if skipped == 1 {
		what := "person"
		if kind == Companies {
			what = "company"
		}
		return fmt.Sprintf("%s found 1 %s but couldn't reveal them, so nothing was charged or added.", provider, what)
	}
	what := "people"
	if kind == Companies {
		what = "companies"
	}
	return fmt.Sprintf("%s found %s %s but couldn't reveal any of them, so nothing was charged or added.", provider, commas(skipped), what)
}

// attempts is how many times one request is tried when the provider is busy or failing.
const attempts = 3

// fetch sends one request, retrying rate limits and server errors: after Retry-After when the
// provider sends one, else after 1 s, then 2 s. A paid request is retried only when rate limited:
// after a timeout or a server error the provider may already have done the work and charged for it.
func fetch(ctx context.Context, pc *core.ProviderContext, r core.Request, paid bool, accept ...int) (core.JSONResponse, error) {
	for try := 1; ; try++ {
		res, err := core.GetJSON(ctx, pc, r, accept...)
		var pe *core.ProviderError
		if err == nil || try == attempts || !errors.As(err, &pe) || !pe.Retryable || (paid && pe.Status != 429) || ctx.Err() != nil {
			return res, err
		}
		wait := pe.RetryAfter
		if wait <= 0 {
			wait = time.Duration(try) * time.Second
		}
		core.Pause(ctx, pc, min(wait, 30*time.Second))
	}
}

// clean trims every value, drops blanks and repeats, and refuses a search with no filter at all:
// one would page through a provider's whole database.
func clean(kind Kind, f Filters) (Filters, error) {
	list := func(in []string, domains bool) []string {
		var out []string
		seen := map[string]bool{}
		for _, v := range in {
			v = strings.TrimSpace(v)
			if domains {
				v = core.ExtractDomain(v)
			}
			if v != "" && !seen[strings.ToLower(v)] {
				seen[strings.ToLower(v)] = true
				out = append(out, v)
			}
		}
		return out
	}
	f.Titles, f.Keywords, f.Locations, f.Domains = list(f.Titles, false), list(f.Keywords, false), list(f.Locations, false), list(f.Domains, true)
	f.SimilarTo = list(f.SimilarTo, true)
	f.Technologies, f.Hiring = list(f.Technologies, false), list(f.Hiring, false)
	f.FundedSince = strings.TrimSpace(f.FundedSince)
	if kind == People && (len(f.Hiring) > 0 || f.FundedSince != "") {
		return f, inputErr("Hiring and Funded since find companies: search companies to use them")
	}
	if f.FundedSince != "" {
		if _, err := time.Parse("2006-01-02", f.FundedSince); err != nil {
			return f, inputErr("Funded since is a date like 2026-01-31")
		}
	}
	if kind == People && len(f.SimilarTo) > 0 {
		return f, inputErr("Similar to finds companies, not people")
	}
	f.IntentProduct = strings.TrimSpace(f.IntentProduct)
	if f.MinIntent < 0 || f.MinIntent > 100 {
		return f, inputErr("the minimum intent score is from 0 to 100")
	}
	if f.ActiveDays < 0 || f.ActiveDays > 365 {
		return f, inputErr("recent activity is from 1 to 365 days")
	}
	if f.MinEmployees < 0 || f.MaxEmployees < 0 {
		return f, inputErr("employee counts can't be negative")
	}
	if f.MaxEmployees > 0 && f.MaxEmployees < f.MinEmployees {
		return f, inputErr("the most employees must be at least the fewest")
	}
	if kind == Companies && len(f.Titles) > 0 {
		return f, inputErr("job titles only apply to people")
	}
	if len(f.Titles)+len(f.Keywords)+len(f.Locations)+len(f.Domains)+len(f.SimilarTo)+len(f.Technologies)+len(f.Hiring) == 0 && f.FundedSince == "" && f.IntentProduct == "" && f.MinEmployees == 0 && f.MaxEmployees == 0 {
		return f, inputErr("add at least one filter")
	}
	for _, l := range [][]string{f.Titles, f.Keywords, f.Locations, f.SimilarTo, f.Technologies, f.Hiring} {
		if len(l) > 50 {
			return f, inputErr("up to 50 values per filter")
		}
	}
	if len(f.Domains) > 1000 {
		return f, inputErr("up to 1,000 domains")
	}
	return f, nil
}

// openEnded stands in for "no upper bound" where a provider wants a closed headcount range.
const openEnded = 10000000

// linkedIn turns a profile link into an https URL; "" when it isn't one.
func linkedIn(s string) string {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return ""
	case strings.HasPrefix(s, "https://"):
		return s
	case strings.HasPrefix(s, "http://"):
		return "https://" + strings.TrimPrefix(s, "http://")
	}
	return "https://" + s
}

func joinNonEmpty(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}

// upper are the words a job title keeps in capitals once a lowercased title is title-cased.
var upper = map[string]bool{"ceo": true, "cto": true, "cfo": true, "coo": true, "cmo": true, "cio": true, "cro": true, "cpo": true,
	"ciso": true, "vp": true, "svp": true, "evp": true, "avp": true, "hr": true, "it": true, "gtm": true, "sdr": true, "bdr": true, "ae": true}
var small = map[string]bool{"of": true, "and": true, "for": true, "the": true, "in": true, "at": true, "to": true}

// titleCase capitalises text a provider sends all in lower case ("vp of sales" becomes "VP of
// Sales"); text with any capital is left as sent.
func titleCase(s string) string {
	s = strings.TrimSpace(s)
	if strings.ToLower(s) != s {
		return s
	}
	words := strings.Fields(s)
	for i, w := range words {
		switch {
		case upper[w]:
			words[i] = strings.ToUpper(w)
		case i > 0 && small[w]:
		default:
			r := []rune(w)
			for j := range r {
				if j == 0 || r[j-1] == '-' || r[j-1] == '(' || r[j-1] == '/' {
					r[j] = unicode.ToUpper(r[j])
				}
			}
			words[i] = string(r)
		}
	}
	return strings.Join(words, " ")
}

// ProviderName is a searching provider's name ("Apollo"), or the id when it isn't one.
func ProviderName(id string) string { return providerName(id) }

// Summary says what a search found and spent, as the app's toast does:
// "Found 120 people with Apollo (of 4,200 matches) · 120 credits."
func Summary(kind Kind, provider string, rows, total, skipped int, credits float64) string {
	count := func(n int, one, many string) string {
		if n == 1 {
			return "1 " + one
		}
		return commas(n) + " " + many
	}
	s := "Found "
	if kind == People {
		s += count(rows, "person", "people")
	} else {
		s += count(rows, "company", "companies")
	}
	s += " with " + provider
	if total > rows+skipped {
		s += " (of " + commas(total) + " matches)"
	}
	switch {
	case credits == float64(int(credits)) && credits > 0:
		s += " · " + count(int(credits), "credit", "credits")
	case credits > 0:
		// Ocean.io charges 0.2 a company.
		s += " · " + strconv.FormatFloat(credits, 'f', -1, 64) + " credits"
	}
	if skipped > 0 {
		s += " · " + commas(skipped) + " that " + provider + " couldn't reveal were left out"
	}
	return s + "."
}

// commas writes 4200 as "4,200".
func commas(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
