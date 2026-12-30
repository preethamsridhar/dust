package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/prospect"
)

// listFlag collects a flag given more than once, or with commas: --title "VP Sales" --title CRO.
type listFlag []string

func (l *listFlag) String() string { return strings.Join(*l, ",") }
func (l *listFlag) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		if p := strings.TrimSpace(part); p != "" {
			*l = append(*l, p)
		}
	}
	return nil
}

const findUsage = "usage: dust find <people|companies> [--title T] [--keyword K] [--location L] [--domain D] [--min-employees N] [--max-employees N] [--limit N] [--provider apollo|pdl] [--name N]"

// find searches a provider for people or companies into a new table and prints its id.
func (c *client) find(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("find", flag.ContinueOnError)
	var titles, keywords, locations, domains listFlag
	fs.Var(&titles, "title", "a job title (people only); repeat or separate with commas")
	fs.Var(&keywords, "keyword", "an industry or keyword")
	fs.Var(&locations, "location", "a city, region or country")
	fs.Var(&domains, "domain", "only these companies")
	minEmp := fs.Int("min-employees", 0, "fewest employees")
	maxEmp := fs.Int("max-employees", 0, "most employees")
	limit := fs.Int("limit", 100, "most records to find, up to 1,000")
	provider := fs.String("provider", "", "apollo or pdl (default: the first with a key)")
	name := fs.String("name", "", "the new table's name")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || (pos[0] != "people" && pos[0] != "companies") {
		return usageError{findUsage}
	}
	kind := prospect.Kind(pos[0])
	if *provider == "" {
		var list []struct {
			ID         string `json:"id"`
			Configured bool   `json:"configured"`
		}
		if err := c.getJSON("/find/providers", &list); err != nil {
			return err
		}
		*provider = "apollo"
		for _, p := range list {
			if p.Configured {
				*provider = p.ID
				break
			}
		}
	}
	filters := map[string]any{"titles": titles, "keywords": keywords, "locations": locations, "domains": domains}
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
		Rows    int     `json:"rows"`
		Total   int     `json:"total"`
		Skipped int     `json:"skipped"`
		Credits float64 `json:"credits"`
		Partial string  `json:"partial"`
	}
	body := map[string]any{"provider": *provider, "kind": kind, "limit": *limit, "filters": filters, "name": *name}
	if err := c.postJSON("/tables/find", body, &res); err != nil {
		return err
	}
	if res.Table == nil {
		return fmt.Errorf("nothing matched; try fewer or broader filters")
	}
	fmt.Fprintln(out, res.Table.ID)
	if res.Partial != "" {
		fmt.Fprintf(errOut, "warning: the search stopped early: %s\n", res.Partial)
	}
	fmt.Fprintf(errOut, "%s Table: %s.\n", prospect.Summary(kind, prospect.ProviderName(*provider), res.Rows, res.Total, res.Skipped, res.Credits), res.Table.Name)
	return nil
}
