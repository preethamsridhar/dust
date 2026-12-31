package server

// Find people and companies: search a data provider for records that match some filters, with the
// user's own key, into a new table. See internal/prospect.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/prospect"
)

// DefaultFindLimit is how many records a search returns when no limit is given.
const DefaultFindLimit = 100

// FindRequest is one search into a new table.
type FindRequest struct {
	prospect.Query
	// Name is the new table's name; empty names it after the filters.
	Name string
}

// FindResult is the new table (nil when nothing matched) and what the search found and spent.
type FindResult struct {
	Table   *core.Table `json:"table"`
	Rows    int         `json:"rows"`
	Total   int         `json:"total"`
	Skipped int         `json:"skipped"`
	Credits float64     `json:"credits"`
	// Partial says why the search stopped early; the rows it found first are in the table.
	Partial string `json:"partial,omitempty"`
	// Provider is the one that searched.
	Provider string `json:"provider"`
}

// FindTimeout is the longest a search runs.
const FindTimeout = 15 * time.Minute

// FindProspects runs a search and puts what it finds in a new table. Without a provider it uses
// the first one with a key. A search spends credits as it goes, so it finishes even if whoever
// asked goes away (a closed browser tab, an MCP client's timeout): what was paid for is kept.
func (d *Ops) FindProspects(ctx context.Context, req FindRequest) (FindResult, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), FindTimeout)
	defer cancel()
	pc := d.Runner.providerContext()
	// A search page is bigger and slower than one enrichment.
	pc.Timeout = 30 * time.Second
	if req.Provider == "" {
		// One that can run this search: one that finds this kind, and Ocean.io for lookalikes,
		// Apollo for technology, hiring or funding and G2 for buyer intent, the only ones that
		// filter on them.
		can := func(p prospect.Info) bool {
			f := req.Filters
			return p.Cost[req.Kind] != "" && (len(f.SimilarTo) == 0 || p.ID == "ocean") && (!intent(f) || p.ID == "apollo") && (f.IntentProduct == "") == (p.ID != "g2")
		}
		// The first with a key; failing that, the first that could, so the answer is which key to add.
		pick := func(keyed bool) string {
			for _, p := range prospect.Providers {
				if can(p) && (!keyed || pc.Keys[p.ID] != "") {
					return p.ID
				}
			}
			return ""
		}
		if req.Provider = pick(true); req.Provider == "" {
			req.Provider = pick(false)
		}
		if req.Provider == "" {
			req.Provider = prospect.Providers[0].ID
		}
	}
	res, err := prospect.Search(ctx, &pc, req.Query)
	if err != nil {
		var in *prospect.InputError
		if errors.As(err, &in) {
			return FindResult{}, httpErr(400, "%s", in.Message)
		}
		return FindResult{}, httpErr(502, "%s", err.Error())
	}
	out := FindResult{Rows: len(res.Rows), Total: res.Total, Skipped: res.Skipped, Credits: res.Credits, Partial: res.Partial, Provider: req.Provider}
	if len(res.Rows) == 0 {
		return out, nil
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = findName(req.Query)
	}
	t, err := d.TableFromRows(name, res.Header, res.Rows)
	if err != nil {
		return FindResult{}, err
	}
	out.Table = &t
	return out, nil
}

// findName names a table after its search: "People: VP Sales, Texas".
func findName(q prospect.Query) string {
	f := q.Filters
	// Named as searched: a pasted link names the table by its domain.
	bare := func(l []string) []string {
		out := make([]string, 0, len(l))
		for _, v := range l {
			if d := core.ExtractDomain(v); d != "" {
				out = append(out, d)
			}
		}
		return out
	}
	f.Domains, f.SimilarTo = bare(f.Domains), bare(f.SimilarTo)
	var parts []string
	for _, l := range [][]string{f.Titles, f.Keywords, f.Locations, f.Domains} {
		if len(l) > 0 {
			p := l[0]
			if len(l) > 1 {
				p += " +" + strconv.Itoa(len(l)-1)
			}
			parts = append(parts, p)
		}
	}
	// What it looked for beyond the firmographics: "using Salesforce +1", "hiring SDR", "funded since 2026-07-01".
	if l := f.Technologies; len(l) > 0 {
		parts = append(parts, "using "+more(l))
	}
	if l := f.Hiring; len(l) > 0 {
		parts = append(parts, "hiring "+more(l))
	}
	if f.FundedSince != "" {
		parts = append(parts, "funded since "+f.FundedSince)
	}
	label := "People"
	if q.Kind == prospect.Companies {
		label = "Companies"
	}
	var name string
	switch {
	case f.IntentProduct != "":
		// A G2 intent search is named after the product: "Researching dust-crm on G2, intent 70+".
		name = "Researching " + f.IntentProduct + " on G2"
		if f.MinIntent > 0 {
			name += ", intent " + strconv.Itoa(f.MinIntent) + "+"
		}
		if f.ActiveDays > 0 {
			name += ", last " + strconv.Itoa(f.ActiveDays) + " days"
		}
		if len(parts) > 0 {
			name += ", " + strings.Join(parts, ", ")
		}
	case len(f.SimilarTo) > 0:
		// A lookalike search is named after its seeds: "Companies like attio.com +1, US".
		name = "Companies like " + f.SimilarTo[0]
		if len(f.SimilarTo) > 1 {
			name += " +" + strconv.Itoa(len(f.SimilarTo)-1)
		}
		if len(parts) > 0 {
			name += ", " + strings.Join(parts, ", ")
		}
	case len(parts) == 0:
		return label
	default:
		name = label + ": " + strings.Join(parts, ", ")
	}
	if r := []rune(name); len(r) > 200 {
		name = string(r[:200])
	}
	return name
}

// readFindRequest reads {provider, kind, filters, limit, name}.
func readFindRequest(r *http.Request) (FindRequest, error) {
	req := FindRequest{Query: prospect.Query{Limit: DefaultFindLimit}}
	body, err := ReadJSON(r, false)
	if err != nil {
		return req, err
	}
	req.Provider, _ = body["provider"].(string)
	kind, _ := body["kind"].(string)
	req.Kind = prospect.Kind(kind)
	if v, ok := body["name"]; ok && v != nil {
		s, ok := v.(string)
		if !ok || len([]rune(s)) > 200 {
			return req, httpErr(400, "name must be text, up to 200 characters")
		}
		req.Name = s
	}
	if v, ok := body["limit"]; ok && v != nil {
		n, ok := v.(float64)
		if !ok || n != float64(int(n)) {
			return req, httpErr(400, "limit must be a whole number")
		}
		req.Limit = int(n)
	}
	f, _ := body["filters"].(map[string]any)
	list := func(key string) ([]string, error) {
		v, ok := f[key]
		if !ok || v == nil {
			return nil, nil
		}
		items, ok := v.([]any)
		if !ok {
			return nil, httpErr(400, "filters.%s must be a list of text", key)
		}
		out := make([]string, 0, len(items))
		for _, it := range items {
			s, ok := it.(string)
			if !ok {
				return nil, httpErr(400, "filters.%s must be a list of text", key)
			}
			out = append(out, s)
		}
		return out, nil
	}
	whole := func(key string) (int, error) {
		v, ok := f[key]
		if !ok || v == nil {
			return 0, nil
		}
		n, ok := v.(float64)
		if !ok || n != float64(int(n)) {
			return 0, httpErr(400, "filters.%s must be a whole number", key)
		}
		return int(n), nil
	}
	q := &req.Filters
	for key, dst := range map[string]*[]string{"titles": &q.Titles, "keywords": &q.Keywords, "locations": &q.Locations, "domains": &q.Domains, "similarTo": &q.SimilarTo, "technologies": &q.Technologies, "hiring": &q.Hiring} {
		if *dst, err = list(key); err != nil {
			return req, err
		}
	}
	if v, ok := f["fundedSince"]; ok && v != nil {
		s, ok := v.(string)
		if !ok {
			return req, httpErr(400, "filters.fundedSince must be a date like 2026-01-31")
		}
		q.FundedSince = s
	}
	if v, ok := f["intentProduct"]; ok && v != nil {
		s, ok := v.(string)
		if !ok {
			return req, httpErr(400, "filters.intentProduct must be your product's G2 slug or id")
		}
		q.IntentProduct = s
	}
	if q.MinIntent, err = whole("minIntent"); err != nil {
		return req, err
	}
	if q.ActiveDays, err = whole("activeDays"); err != nil {
		return req, err
	}
	if q.MinEmployees, err = whole("minEmployees"); err != nil {
		return req, err
	}
	if q.MaxEmployees, err = whole("maxEmployees"); err != nil {
		return req, err
	}
	return req, nil
}

func (a *app) findProspects(w http.ResponseWriter, r *http.Request) error {
	req, err := readFindRequest(r)
	if err != nil {
		return err
	}
	res, err := a.ops.FindProspects(r.Context(), req)
	if err != nil {
		return err
	}
	status := 200
	if res.Table != nil {
		status = 201
	}
	return WriteJSON(w, status, res)
}

// findProviders lists the providers that can search, whether each has a key, and the cost.
func (a *app) findProviders(w http.ResponseWriter, r *http.Request) error {
	keys := a.Settings.ProviderKeys()
	out := make([]map[string]any, len(prospect.Providers))
	for i, p := range prospect.Providers {
		out[i] = map[string]any{"id": p.ID, "name": p.Name, "configured": keys[p.ID] != "", "cost": p.Cost}
	}
	return WriteJSON(w, 200, out)
}

// intent is whether a search uses the filters only Apollo has: technology, hiring or funding.
func intent(f prospect.Filters) bool {
	return len(f.Technologies)+len(f.Hiring) > 0 || f.FundedSince != ""
}

// more is a list's first value and how many more: "Salesforce +1".
func more(l []string) string {
	if len(l) > 1 {
		return l[0] + " +" + strconv.Itoa(len(l)-1)
	}
	return l[0]
}
