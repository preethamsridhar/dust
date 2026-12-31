package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"
)

type crmSync struct {
	CRM       string `json:"crm"`
	Object    string `json:"object"`
	Every     string `json:"every"`
	Pull      bool   `json:"pull"`
	Push      bool   `json:"push"`
	NextRunAt string `json:"nextRunAt"`
	Last      *struct {
		At      string `json:"at"`
		Status  string `json:"status"`
		Summary string `json:"summary"`
	} `json:"last"`
}

var crmNames = map[string]string{"hubspot": "HubSpot", "salesforce": "Salesforce", "pipedrive": "Pipedrive", "attio": "Attio"}

// describe is the sync in a line, and its last run in another.
func (s crmSync) describe(table string) string {
	var ways []string
	if s.Pull {
		ways = append(ways, "pull")
	}
	if s.Push {
		ways = append(ways, "push")
	}
	out := fmt.Sprintf("%s syncs with %s %s %s: %s. Next run %s.", table, crmNames[s.CRM], s.Object, s.Every, strings.Join(ways, " and "), s.NextRunAt)
	if s.Last != nil {
		out += fmt.Sprintf("\nLast run %s: %s", s.Last.At, s.Last.Summary)
	}
	return out
}

// sync sets up, shows, runs or turns off a table's scheduled CRM sync.
func (c *client) sync(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	crmID := fs.String("crm", "", "hubspot, salesforce, pipedrive or attio")
	object := fs.String("object", "", "contacts, companies, leads or accounts")
	every := fs.String("every", "", "hourly, daily or weekly")
	pull := fs.Bool("pull", false, "read the CRM's new and changed records into the table")
	push := fs.Bool("push", false, "send the table to the CRM with the saved mapping")
	now := fs.Bool("now", false, "run the sync now")
	off := fs.Bool("off", false, "turn the sync off")
	ref, rest := "", args
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		ref, rest = rest[0], rest[1:]
	}
	if err := fs.Parse(rest); err != nil {
		return usageError{err.Error()}
	}
	if ref == "" && fs.NArg() > 0 {
		ref = fs.Arg(0)
	}
	if ref == "" {
		return usageError{"usage: dust sync <table> [--crm C --object O --every E --pull --push] [--now] [--off]"}
	}
	t, err := c.table(ref)
	if err != nil {
		return err
	}
	base := "/tables/" + t.ID + "/crm-sync"
	if *off {
		if _, err := c.do("DELETE", base, "", nil); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s: CRM sync off.\n", t.Name)
		return nil
	}
	var s *crmSync
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if given["crm"] || given["object"] || given["every"] || given["pull"] || given["push"] {
		// Settings left out keep what the table syncs with now.
		var cur *crmSync
		if err := c.getJSON(base, &cur); err != nil {
			return err
		}
		if cur == nil {
			cur = &crmSync{}
		}
		pick := func(name, v, saved string) string {
			if given[name] {
				return v
			}
			return saved
		}
		pickBool := func(name string, v, saved bool) bool {
			if given[name] {
				return v
			}
			return saved
		}
		payload, _ := json.Marshal(map[string]any{"crm": pick("crm", *crmID, cur.CRM), "object": pick("object", *object, cur.Object),
			"every": pick("every", *every, cur.Every), "pull": pickBool("pull", *pull, cur.Pull), "push": pickBool("push", *push, cur.Push)})
		b, err := c.do("PUT", base, "application/json", bytes.NewReader(payload))
		if err != nil {
			return err
		}
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		if !*now {
			fmt.Fprintln(out, s.describe(t.Name))
			return nil
		}
	}
	if *now {
		if err := c.postJSON(base+"/run", nil, &s); err != nil {
			return err
		}
		if s.Last == nil {
			return fmt.Errorf("the sync didn't run")
		}
		if s.Last.Status == "failed" {
			return fmt.Errorf("%s", s.Last.Summary)
		}
		fmt.Fprintln(out, s.Last.Summary)
		return nil
	}
	if err := c.getJSON(base, &s); err != nil {
		return err
	}
	if s == nil {
		fmt.Fprintf(out, "%s has no CRM sync.\n", t.Name)
		return nil
	}
	fmt.Fprintln(out, s.describe(t.Name))
	return nil
}
