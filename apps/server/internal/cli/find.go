package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/prospect"
)

// listFlag collects a flag given more than once, or with commas: --title "VP Sales" --title CRO. A value
// with a semicolon splits on semicolons only, so a place keeps its commas: "Austin, Texas, United States; London, United Kingdom".
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	sep := ","
	if strings.Contains(v, ";") {
		sep = ";"
	}
	for _, part := range strings.Split(v, sep) {
		if p := strings.TrimSpace(part); p != "" {
			*l = append(*l, p)
		}
	}
	return nil
}

const findUsage = "usage: dust find <people|companies> [--title T] [--keyword K] [--location L] [--domain D] [--similar-to D] [--technology T] [--hiring T] [--funded-since YYYY-MM-DD] [--g2-product P] [--min-intent N] [--active-days N] [--min-employees N] [--max-employees N] [--limit N] [--provider apollo|pdl|prospeo|ocean|g2] [--name N]"

// find searches a provider for people or companies into a new table and prints its id.
func (c *client) find(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("find", flag.ContinueOnError)
	var titles, keywords, locations, domains, similarTo, technologies, hiring listFlag
	fs.Var(&titles, "title", "a job title (people only); repeat or separate with commas")
	fs.Var(&keywords, "keyword", "an industry or keyword")
	fs.Var(&locations, "location", "a city, region or country")
	fs.Var(&domains, "domain", "only these companies")
	fs.Var(&similarTo, "similar-to", "find companies like these domains (lookalikes; Ocean.io)")
	fs.Var(&technologies, "technology", "a tool the company uses now, like Salesforce (Apollo)")
	fs.Var(&hiring, "hiring", "a job title in the company's open postings (companies; Apollo)")
	fundedSince := fs.String("funded-since", "", "latest funding round on or after this date, YYYY-MM-DD (companies; Apollo)")
	g2Product := fs.String("g2-product", "", "your product on G2, by slug or id: companies researching it (G2 buyer intent)")
	minIntent := fs.Int("min-intent", 0, "lowest G2 intent score, 0 to 100")
	activeDays := fs.Int("active-days", 0, "count G2 activity in the last this many days (default 30)")
	minEmp := fs.Int("min-employees", 0, "fewest employees")
	maxEmp := fs.Int("max-employees", 0, "most employees")
	limit := fs.Int("limit", 100, "most records to find, up to 1,000")
	provider := fs.String("provider", "", "apollo, pdl, prospeo, ocean or g2 (default: the first with a key that can run the search)")
	name := fs.String("name", "", "the new table's name")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || (pos[0] != "people" && pos[0] != "companies") {
		return usageError{findUsage}
	}
	kind := prospect.Kind(pos[0])
	filters := map[string]any{"titles": titles, "keywords": keywords, "locations": locations, "domains": domains, "similarTo": similarTo, "technologies": technologies, "hiring": hiring}
	if *g2Product != "" {
		filters["intentProduct"] = *g2Product
	}
	if *minIntent != 0 {
		filters["minIntent"] = *minIntent
	}
	if *activeDays != 0 {
		filters["activeDays"] = *activeDays
	}
	if *fundedSince != "" {
		filters["fundedSince"] = *fundedSince
	}
	if *minEmp != 0 {
		filters["minEmployees"] = *minEmp
	}
	if *maxEmp != 0 {
		filters["maxEmployees"] = *maxEmp
	}
	var res struct {
		Table *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"table"`
		Rows     int     `json:"rows"`
		Total    int     `json:"total"`
		Skipped  int     `json:"skipped"`
		Credits  float64 `json:"credits"`
		Partial  string  `json:"partial"`
		Provider string  `json:"provider"`
	}
	body := map[string]any{"provider": *provider, "kind": kind, "limit": *limit, "filters": filters, "name": *name}
	// A search runs for up to 15 minutes on the server, and spends credits as it goes: wait for it
	// rather than give up and leave a table behind that the user doesn't know about.
	long := *c
	long.http = &http.Client{Timeout: 16 * time.Minute}
	if err := long.postJSON("/tables/find", body, &res); err != nil {
		return err
	}
	if res.Table == nil {
		return errors.New(prospect.NoRows(prospect.Kind(kind), prospect.ProviderName(res.Provider), res.Skipped))
	}
	fmt.Fprintln(out, res.Table.ID)
	if res.Partial != "" {
		fmt.Fprintf(errOut, "warning: the search stopped early: %s\n", res.Partial)
	}
	fmt.Fprintf(errOut, "%s Table: %s.\n", prospect.Summary(kind, prospect.ProviderName(res.Provider), res.Rows, res.Total, res.Skipped, res.Credits), res.Table.Name)
	return nil
}
