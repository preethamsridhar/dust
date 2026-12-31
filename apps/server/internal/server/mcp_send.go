package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/sending"
)

// mcpErr turns a refusal the agent can act on into a tool error.
func mcpErr(err error) error {
	var he *HTTPError
	if errors.As(err, &he) {
		return toolErr("%s", he.Message)
	}
	return err
}

// listCampaigns lists the campaigns of one sending tool, or of every one with a key.
func (m *mcpTools) listCampaigns(ctx context.Context, a args, _ *core.JNode) (any, error) {
	tools := []string{a.str("tool")}
	if tools[0] == "" {
		tools = nil
		for _, t := range sending.Tools {
			if m.settings.SendingReady(t.ID) {
				tools = append(tools, t.ID)
			}
		}
		if len(tools) == 0 {
			return nil, toolErr("no sending tool has a key: add a Smartlead, Instantly, Lemlist, Reply.io, Mailshake, HeyReach or Apollo API key, or connect Outreach, in Settings")
		}
	}
	out := []map[string]any{}
	for _, tool := range tools {
		cs, err := m.ops.Sender.Campaigns(ctx, tool)
		if err != nil {
			return nil, mcpErr(err)
		}
		for _, c := range cs {
			out = append(out, map[string]any{"tool": tool, "id": c.ID, "name": c.Name, "status": c.Status})
		}
	}
	return map[string]any{"campaigns": out}, nil
}

// sendToCampaign pushes a table's rows to a campaign and waits for the push to end.
func (m *mcpTools) sendToCampaign(ctx context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	columns, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	tool := a.str("tool")
	if tool == "" {
		// The first tool with a key, as dust send does.
		for _, s := range sending.Tools {
			if m.settings.SendingReady(s.ID) {
				tool = s.ID
				break
			}
		}
		if tool == "" {
			return nil, toolErr("no sending tool has a key: add a Smartlead, Instantly, Lemlist, Reply.io, Mailshake, HeyReach or Apollo API key, or connect Outreach, in Settings")
		}
	}
	req := SendRequest{Tool: tool, Fields: GuessLeadFields(columns), Custom: map[string]string{}}
	for field, ref := range a.obj("fields") {
		name, _ := ref.(string)
		if name == "" {
			delete(req.Fields, field)
			continue
		}
		c, err := findColumn(t, name, columns)
		if err != nil {
			return nil, err
		}
		req.Fields[field] = c.ID
	}
	for variable, ref := range a.obj("custom") {
		name, _ := ref.(string)
		c, err := findColumn(t, name, columns)
		if err != nil {
			return nil, err
		}
		req.Custom[variable] = c.ID
	}
	if a.has("rows") {
		req.RowIDs = a.strs("rows")
	}
	// The campaign by id, else by name (case-insensitive).
	campaigns, err := m.ops.Sender.Campaigns(ctx, tool)
	if err != nil {
		return nil, mcpErr(err)
	}
	want := strings.TrimSpace(a.str("campaign"))
	var names []string
	for _, c := range campaigns {
		names = append(names, c.Name)
		if c.ID == want || strings.EqualFold(c.Name, want) {
			req.Campaign, req.CampaignName = c.ID, c.Name
			break
		}
	}
	if req.Campaign == "" {
		list := strings.Join(names, ", ")
		if list == "" {
			list = "none"
		}
		return nil, toolErr(`no %s campaign "%s". Campaigns: %s`, sending.Name(tool), want, list)
	}
	if one := sending.Sender(tool); one != "" {
		// The mailbox (Outreach, Apollo) or LinkedIn account (HeyReach) by id or address; the only one when there is one.
		many := map[string]string{"mailbox": "Mailboxes", "LinkedIn account": "LinkedIn accounts"}[one]
		boxes, err := m.ops.Sender.Mailboxes(ctx, tool)
		if err != nil {
			return nil, mcpErr(err)
		}
		from := strings.TrimSpace(a.str("from"))
		var usable []string
		for _, b := range boxes {
			if b.Disabled {
				continue
			}
			usable = append(usable, b.Email)
			if from == "" && len(boxes) == 1 || b.ID == from || strings.EqualFold(b.Email, from) {
				req.From = b.ID
			}
		}
		if req.From == "" {
			list := strings.Join(usable, ", ")
			if list == "" {
				list = "none can send"
			}
			if from == "" {
				return nil, toolErr("pick the %s %s to send from. %s: %s", sending.Name(tool), one, many, list)
			}
			return nil, toolErr(`no %s %s "%s". %s: %s`, sending.Name(tool), one, from, many, list)
		}
	}
	if _, err := m.ops.Sender.Start(t.ID, req); err != nil {
		return nil, mcpErr(err)
	}
	wait := 60 * time.Second
	if a.has("wait_seconds") {
		wait = time.Duration(a.num("wait_seconds") * float64(time.Second))
	}
	wctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	m.ops.Sender.WaitTable(wctx, t.ID)
	state := m.ops.Sender.Last(t.ID)
	if state == nil {
		return nil, errors.New("the push left no record")
	}
	byID := map[string]string{}
	for _, c := range columns {
		byID[c.ID] = c.Name
	}
	named := func(m map[string]string) map[string]string {
		out := map[string]string{}
		for k, id := range m {
			out[k] = byID[id]
		}
		return out
	}
	return map[string]any{
		"status": state.Status, "tool": state.Tool, "campaign": state.Campaign, "campaignName": state.CampaignName, "from": orNil(mailboxEmail(ctx, m.ops.Sender, state)),
		"fields": named(state.Fields), "custom": named(state.Custom),
		"rows": state.Rows, "leads": state.Leads, "noEmail": state.NoEmail, "duplicates": state.Duplicates,
		"sent": state.Sent, "added": state.Added, "already": state.Already, "refused": state.Refused,
		"problems": state.Problems, "error": orNil(state.Error), "summary": SendSummary(*state),
	}, nil
}

// mailboxEmail is the address of the mailbox a push sent from, or "".
func mailboxEmail(ctx context.Context, p *SendPusher, state *SendState) string {
	if state.From == "" {
		return ""
	}
	boxes, err := p.Mailboxes(ctx, state.Tool)
	if err != nil {
		return state.From
	}
	for _, b := range boxes {
		if b.ID == state.From {
			return b.Email
		}
	}
	return state.From
}
