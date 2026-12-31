package cli

// dust formula, dust import-sheet and dust export-sheet.

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
)

type formulaRule struct {
	ColumnID string  `json:"columnId"`
	Op       string  `json:"op"`
	Value    string  `json:"value"`
	Points   float64 `json:"points"`
}

type formulaConfig struct {
	Op       string        `json:"op"`
	Template string        `json:"template"`
	Source   string        `json:"source"`
	Rules    []formulaRule `json:"rules"`
}

// describeFormula is a formula in one line, its columns by name.
func describeFormula(cfg formulaConfig, cols []column) string {
	name := func(id string) string {
		for _, c := range cols {
			if c.ID == id {
				return c.Name
			}
		}
		return id
	}
	switch cfg.Op {
	case "template":
		return cfg.Template
	case "score":
		parts := make([]string, len(cfg.Rules))
		for i, r := range cfg.Rules {
			test := strings.ReplaceAll(r.Op, "_", " ")
			if r.Value != "" {
				test += " " + r.Value
			}
			parts[i] = fmt.Sprintf("%+g if %s %s", r.Points, name(r.ColumnID), test)
		}
		return "score: " + strings.Join(parts, "; ")
	default:
		return fmt.Sprintf("%s of %s", strings.ReplaceAll(cfg.Op, "_", " "), name(cfg.Source))
	}
}

func (c *client) formula(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("formula", flag.ContinueOnError)
	add := fs.String("add", "", "add the formula as a new column with this name")
	self := fs.String("column", "", "a formula column whose formula to rewrite")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 2 || strings.TrimSpace(pos[1]) == "" {
		return usageError{`usage: dust formula <table> "<description>" [--add <column name> | --column <formula column>]`}
	}
	if *add != "" && *self != "" {
		return usageError{"--add makes a new column and --column rewrites one: use one of them"}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var cols []column
	if err := c.getJSON("/tables/"+t.ID+"/columns", &cols); err != nil {
		return err
	}
	body := map[string]any{"description": pos[1]}
	var rewrite column
	if *self != "" {
		rewrite, err = pick("column", *self, cols, func(c column) string { return c.ID }, func(c column) string { return c.Name })
		if err != nil {
			return fmt.Errorf("%w in %s", err, t.Name)
		}
		if rewrite.Type != "formula" {
			return fmt.Errorf("%s isn't a formula column: add a new one with --add", rewrite.Name)
		}
		body["columnId"] = rewrite.ID
	}
	var s struct {
		Config      json.RawMessage `json:"config"`
		Explanation string          `json:"explanation"`
		Preview     []struct {
			Value string `json:"value"`
		} `json:"preview"`
	}
	if err := c.postJSON("/tables/"+t.ID+"/formula/suggest", body, &s); err != nil {
		return err
	}
	var cfg formulaConfig
	if err := json.Unmarshal(s.Config, &cfg); err != nil {
		return err
	}
	fmt.Fprintln(out, s.Explanation)
	fmt.Fprintln(out, "Formula:", describeFormula(cfg, cols))
	if len(s.Preview) > 0 {
		values := make([]string, len(s.Preview))
		for i, p := range s.Preview {
			values[i] = p.Value
			if p.Value == "" {
				values[i] = "(empty)"
			}
		}
		fmt.Fprintln(out, "First rows:", strings.Join(values, " · "))
	}
	switch {
	case *add != "":
		if err := c.postJSON("/tables/"+t.ID+"/columns", map[string]any{"name": *add, "config": s.Config}, nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "Added %s to %s.\n", *add, t.Name)
	case *self != "":
		b, err := json.Marshal(map[string]any{"config": s.Config})
		if err != nil {
			return err
		}
		if _, err := c.do("PATCH", "/tables/"+t.ID+"/columns/"+rewrite.ID, "application/json", strings.NewReader(string(b))); err != nil {
			return err
		}
		fmt.Fprintf(out, "Rewrote %s's formula.\n", rewrite.Name)
	default:
		fmt.Fprintln(out, "Add it with --add <column name>.")
	}
	return nil
}

func (c *client) importSheet(args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet("import-sheet", flag.ContinueOnError)
	tab := fs.String("tab", "", "the tab to read, by name")
	name := fs.String("name", "", "the new table's name")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError{"usage: dust import-sheet <link> [--tab T] [--name N]"}
	}
	var t table
	if err := c.postJSON("/tables/import/sheets", map[string]any{"url": pos[0], "tab": *tab, "name": *name}, &t); err != nil {
		return err
	}
	n := 0
	if t.RowCount != nil {
		n = *t.RowCount
	}
	fmt.Fprintln(out, t.ID)
	fmt.Fprintf(errOut, "Imported %s into %s.\n", rowsWord(n), t.Name)
	return nil
}

func (c *client) exportSheet(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("export-sheet", flag.ContinueOnError)
	link := fs.String("url", "", "the Google Sheet's link")
	tab := fs.String("tab", "", "the tab to write")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usageError{"usage: dust export-sheet <table> [--url <link>] [--tab T]"}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var res struct {
		Tab     string `json:"tab"`
		Rows    int    `json:"rows"`
		Created bool   `json:"created"`
	}
	if err := c.postJSON("/tables/"+t.ID+"/sheets/export", map[string]any{"url": *link, "tab": *tab}, &res); err != nil {
		return err
	}
	if res.Created {
		fmt.Fprintf(out, "%s: wrote %s to a new tab, %s.\n", t.Name, rowsWord(res.Rows), res.Tab)
	} else {
		fmt.Fprintf(out, "%s: wrote %s to %s, replacing what it held.\n", t.Name, rowsWord(res.Rows), res.Tab)
	}
	return nil
}

// importQuery runs import-pg or import-bq: one read-only query (example shows one) into a new table.
func (c *client) importQuery(cmd, route, example string, args []string, out, errOut io.Writer) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	name := fs.String("name", "", "the new table's name")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return usageError{"usage: dust " + cmd + " <query> [--name N], e.g. dust " + cmd + " " + example}
	}
	var t table
	if err := c.postJSON(route, map[string]any{"query": pos[0], "name": *name}, &t); err != nil {
		return err
	}
	n := 0
	if t.RowCount != nil {
		n = *t.RowCount
	}
	fmt.Fprintln(out, t.ID)
	fmt.Fprintf(errOut, "Imported %s into %s.\n", rowsWord(n), t.Name)
	return nil
}

// refresh runs a warehouse import's query again: dust refresh <table>.
func (c *client) refresh(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("refresh", flag.ContinueOnError)
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return usageError{"usage: dust refresh <table>, e.g. dust refresh \"Accounts\" (a table imported from Postgres, BigQuery or Snowflake)"}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	var ref struct {
		Last *struct {
			Status  string `json:"status"`
			Summary string `json:"summary"`
		} `json:"last"`
	}
	if err := c.postJSON("/tables/"+t.ID+"/refresh/run", map[string]any{}, &ref); err != nil {
		return err
	}
	if ref.Last == nil {
		return fmt.Errorf("the refresh didn't run")
	}
	if ref.Last.Status != "done" {
		return fmt.Errorf("%s", ref.Last.Summary)
	}
	fmt.Fprintln(out, ref.Last.Summary)
	return nil
}
