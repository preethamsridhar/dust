package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
)

// kvFlag collects name=value pairs given more than once.
type kvFlag struct {
	name  string
	pairs [][2]string
}

func (k *kvFlag) String() string { return "" }

func (k *kvFlag) Set(v string) error {
	name, value, ok := strings.Cut(v, "=")
	if !ok || strings.TrimSpace(name) == "" {
		return fmt.Errorf(`--%s takes field=column, e.g. --%s email="Work email"`, k.name, k.name)
	}
	k.pairs = append(k.pairs, [2]string{strings.TrimSpace(name), strings.TrimSpace(value)})
	return nil
}

type campaign struct {
	Tool   string `json:"tool"`
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

type sendTool struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
}

// sendTools lists the tools named, or every one with a key.
func (c *client) sendTools(tool string) ([]string, error) {
	if tool != "" {
		return []string{tool}, nil
	}
	var all []sendTool
	if err := c.getJSON("/sending/tools", &all); err != nil {
		return nil, err
	}
	var out []string
	for _, t := range all {
		if t.Configured {
			out = append(out, t.ID)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no sending tool has a key: add a Smartlead, Instantly, Lemlist, Reply.io, Mailshake, HeyReach, Apollo or Salesloft API key, or connect Outreach, in Settings")
	}
	return out, nil
}

func (c *client) toolCampaigns(tool string) ([]campaign, error) {
	var cs []campaign
	if err := c.getJSON("/sending/"+tool+"/campaigns", &cs); err != nil {
		return nil, err
	}
	for i := range cs {
		cs[i].Tool = tool
	}
	return cs, nil
}

func (c *client) campaigns(args []string, out io.Writer) error {
	if len(args) > 1 {
		return usageError{"usage: dust campaigns [smartlead|instantly|lemlist|replyio|mailshake|heyreach|apollo|outreach|salesloft|meta|linkedinads|googleads]"}
	}
	tool := ""
	if len(args) == 1 {
		tool = args[0]
	}
	tools, err := c.sendTools(tool)
	if err != nil {
		return err
	}
	for _, t := range tools {
		cs, err := c.toolCampaigns(t)
		if err != nil {
			return err
		}
		for _, cp := range cs {
			fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", cp.Tool, cp.ID, cp.Name, cp.Status)
		}
	}
	return nil
}

const sendUsage = `usage: dust send <table> --campaign C [--tool smartlead|instantly|lemlist|replyio|mailshake|heyreach|apollo|outreach|salesloft|meta|linkedinads|googleads] [--from mailbox-or-account] [--field email=Column] [--custom var=Column] [--row id] [--wait 30m]`

type sendState struct {
	Status   string `json:"status"`
	Summary  string `json:"summary"`
	Problems []struct {
		Email  string `json:"email"`
		Reason string `json:"reason"`
	} `json:"problems"`
}

func (c *client) send(args []string, _, errOut io.Writer) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	tool := fs.String("tool", "", "smartlead, instantly, lemlist, replyio, mailshake, heyreach, apollo, outreach, salesloft, meta, linkedinads or googleads (default: the first with a key)")
	ref := fs.String("campaign", "", "the campaign's id or name")
	from := fs.String("from", "", "Outreach and Apollo: the mailbox, HeyReach: the LinkedIn account to send from, by id or email address (default: the only one)")
	wait := fs.Duration("wait", 30*time.Minute, "how long to wait for the push to end")
	fields := &kvFlag{name: "field"}
	custom := &kvFlag{name: "custom"}
	var rows listFlag
	fs.Var(fields, "field", "lead field=column")
	fs.Var(custom, "custom", "template variable=column")
	fs.Var(&rows, "row", "only this row id (repeatable)")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 || *ref == "" {
		return usageError{sendUsage}
	}
	t, err := c.table(pos[0])
	if err != nil {
		return err
	}
	tools, err := c.sendTools(*tool)
	if err != nil {
		return err
	}
	cs, err := c.toolCampaigns(tools[0])
	if err != nil {
		return err
	}
	cp, err := pick("campaign", *ref, cs, func(x campaign) string { return x.ID }, func(x campaign) string { return x.Name })
	if err != nil {
		return err
	}
	var columns []column
	if err := c.getJSON("/tables/"+t.ID+"/columns", &columns); err != nil {
		return err
	}
	mapping := map[string]string{}
	if err := c.getJSON("/tables/"+t.ID+"/send/fields", &mapping); err != nil {
		return err
	}
	byName := func(name string) (string, error) {
		col, err := pick("column", name, columns, func(x column) string { return x.ID }, func(x column) string { return x.Name })
		return col.ID, err
	}
	for _, kv := range fields.pairs {
		if kv[1] == "" {
			delete(mapping, kv[0])
			continue
		}
		id, err := byName(kv[1])
		if err != nil {
			return err
		}
		mapping[kv[0]] = id
	}
	vars := map[string]string{}
	for _, kv := range custom.pairs {
		id, err := byName(kv[1])
		if err != nil {
			return err
		}
		vars[kv[0]] = id
	}
	body := map[string]any{"tool": tools[0], "campaign": cp.ID, "campaignName": cp.Name, "fields": mapping, "custom": vars}
	if senderOf(tools[0]) != "" {
		id, err := c.mailbox(tools[0], *from)
		if err != nil {
			return err
		}
		body["from"] = id
	}
	if len(rows) > 0 {
		body["rowIds"] = []string(rows)
	}
	var state sendState
	if err := c.postJSON("/tables/"+t.ID+"/send", body, &state); err != nil {
		return err
	}
	deadline := time.Now().Add(*wait)
	for state.Status == "running" && time.Now().Before(deadline) {
		select {
		case <-c.ctx.Done():
			return c.ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
		if err := c.getJSON("/tables/"+t.ID+"/send", &state); err != nil {
			return err
		}
	}
	for i, p := range state.Problems {
		if i == 20 {
			fmt.Fprintf(errOut, "  ... and %d more\n", len(state.Problems)-20)
			break
		}
		fmt.Fprintf(errOut, "  %s: %s\n", p.Email, p.Reason)
	}
	if state.Status == "failed" {
		return fmt.Errorf("%s", state.Summary)
	}
	fmt.Fprintln(errOut, state.Summary)
	return nil
}

type mailbox struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	Disabled bool   `json:"disabled"`
}

// mailbox finds what a push is sent from by id or address: an Outreach mailbox or a HeyReach
// LinkedIn account, the only one when ref is "".
func (c *client) mailbox(tool, ref string) (string, error) {
	var all []mailbox
	if err := c.getJSON("/sending/"+tool+"/mailboxes", &all); err != nil {
		return "", err
	}
	var usable []string
	for _, m := range all {
		if m.Disabled {
			continue
		}
		usable = append(usable, m.Email)
		if ref == "" && len(all) == 1 || m.ID == ref || strings.EqualFold(m.Email, ref) {
			return m.ID, nil
		}
	}
	list := strings.Join(usable, ", ")
	if list == "" {
		list = "none can send"
	}
	one, name := senderOf(tool), toolNames[tool]
	if ref == "" {
		return "", fmt.Errorf("pick a %s with --from: %s", one, list)
	}
	return "", fmt.Errorf("no %s %s %s: %s", name, one, ref, list)
}

// toolNames are the sending tools that send from a mailbox or account, by id.
var toolNames = map[string]string{"outreach": "Outreach", "apollo": "Apollo", "heyreach": "HeyReach"}

// senderOf is what a push to tool is sent from, or "" when the campaign's own settings decide.
func senderOf(tool string) string {
	switch tool {
	case "outreach", "apollo":
		return "mailbox"
	case "heyreach":
		return "LinkedIn account"
	}
	return ""
}
