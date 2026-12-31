package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
)

type automation struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	WhenText string `json:"whenText"`
	ThenText string `json:"thenText"`
	Fired    int    `json:"fired"`
	Last     *struct {
		Status string `json:"status"`
		Detail string `json:"detail"`
	} `json:"last"`
}

// line is the automation in a line.
func (a automation) line() string {
	state := "on"
	if !a.Enabled {
		state = "off"
	}
	rows := "rows"
	if a.Fired == 1 {
		rows = "row"
	}
	out := fmt.Sprintf("%s (%s): when %s → %s. Acted on %d %s.", a.Name, state, a.WhenText, a.ThenText, a.Fired, rows)
	if a.Last != nil {
		out += " Last: " + a.Last.Detail
	}
	return out
}

// automations lists a table's automations, or turns one on or off, or deletes it. They are made in the app,
// over MCP or through the API.
func (c *client) automations(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("automations", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	on := fs.String("on", "", "turn this automation on")
	off := fs.String("off", "", "turn this automation off")
	del := fs.String("delete", "", "delete this automation")
	ref, rest := "", args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		ref, rest = rest[0], rest[1:]
	}
	if err := fs.Parse(rest); err != nil {
		return usageError{err.Error()}
	}
	if ref == "" {
		return usageError{"usage: dust automations <table> [--on NAME | --off NAME | --delete NAME]"}
	}
	t, err := c.table(ref)
	if err != nil {
		return err
	}
	base := "/tables/" + t.ID + "/automations"
	var list []automation
	if err := c.getJSON(base, &list); err != nil {
		return err
	}
	name, action := "", ""
	for _, f := range []struct{ v, a string }{{*on, "on"}, {*off, "off"}, {*del, "delete"}} {
		if f.v != "" {
			if action != "" {
				return usageError{"pick one of --on, --off or --delete"}
			}
			name, action = f.v, f.a
		}
	}
	if action == "" {
		if len(list) == 0 {
			fmt.Fprintf(out, "%s has no automations.\n", t.Name)
		}
		for _, a := range list {
			fmt.Fprintln(out, a.line())
		}
		return nil
	}
	var found *automation
	for i := range list {
		if list[i].ID == name || strings.EqualFold(strings.TrimSpace(list[i].Name), strings.TrimSpace(name)) {
			found = &list[i]
			break
		}
	}
	if found == nil {
		return fmt.Errorf("%s has no automation called %q", t.Name, name)
	}
	if action == "delete" {
		if _, err := c.do("DELETE", base+"/"+found.ID, "", nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "Deleted %s.\n", found.Name)
		return nil
	}
	payload, _ := json.Marshal(map[string]any{"enabled": action == "on"})
	if _, err := c.do("PATCH", base+"/"+found.ID, "application/json", bytes.NewReader(payload)); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s is %s.\n", found.Name, action)
	return nil
}
