package server

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/sending"
)

// describeAutomationAction is what an automation does, in a line.
func describeAutomationAction(a AutomationAction) string {
	switch a.Kind {
	case "send":
		if a.Send == nil {
			return "Add to a campaign"
		}
		name := a.Send.CampaignName
		if name == "" {
			name = a.Send.Campaign
		}
		return fmt.Sprintf("Add to %s's %s %s", sending.Name(a.Send.Tool), name, sending.CampaignWord(a.Send.Tool))
	case "crm":
		return fmt.Sprintf("Push to %s %s", crmName(a.CRM), a.Object)
	case "webhook":
		host := a.URL
		if u, err := url.Parse(a.URL); err == nil && u.Host != "" {
			host = u.Host
		}
		return "Post to " + host
	}
	return a.Kind
}

// mcpAutomation is an automation as tools show it: its rule and action in words.
func mcpAutomation(v AutomationView, columns []core.Column) map[string]any {
	out := map[string]any{"id": v.ID, "name": v.Name, "enabled": v.Enabled, "then": describeAutomationAction(v.Action), "fired": v.Fired}
	if v.When != nil {
		out["when"] = describeCondition(v.When, columns)
	}
	if v.Last != nil {
		out["last"] = map[string]any{"status": v.Last.Status, "rows": v.Last.Rows, "detail": v.Last.Detail}
	}
	return out
}

func (m *mcpTools) automations() (*Automations, error) {
	if m.ops.Automations == nil {
		return nil, toolErr("automations aren't available on this server")
	}
	return m.ops.Automations, nil
}

// listAutomations lists a table's automations.
func (m *mcpTools) listAutomations(a args, _ *core.JNode) (any, error) {
	au, err := m.automations()
	if err != nil {
		return nil, err
	}
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	list, err := au.List(t.ID)
	if err != nil {
		return nil, err
	}
	columns, _ := m.ops.Store.ListColumns(t.ID)
	out := []any{}
	for _, v := range list {
		out = append(out, mcpAutomation(v, columns))
	}
	return map[string]any{"table": t.Name, "automations": out}, nil
}

// automate makes, changes, turns off or deletes an automation.
func (m *mcpTools) automate(ctx context.Context, a args, _ *core.JNode) (any, error) {
	au, err := m.automations()
	if err != nil {
		return nil, err
	}
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	columns, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	in := AutomationInput{Existing: a["existing"] == true}
	if a.has("name") {
		s := a.str("name")
		in.Name = &s
	}
	if a.has("enabled") {
		b := a["enabled"] == true
		in.Enabled = &b
	}
	if w := a.obj("when"); w != nil {
		when, err := conditionArg(w, func(name string) (string, error) {
			c, err := findColumn(t, name, columns)
			if err != nil {
				return "", err
			}
			return c.ID, nil
		})
		if err != nil {
			return nil, err
		}
		in.When = when
	}
	actions := 0
	for _, k := range []string{"campaign", "crm", "webhook"} {
		if a.has(k) {
			actions++
		}
	}
	if actions > 1 {
		return nil, toolErr("pick one of campaign, crm or webhook")
	}
	switch {
	case a["campaign"] == true:
		last := m.ops.Sender.Last(t.ID)
		if last == nil {
			return nil, toolErr("Add rows to a campaign once first (send_to_campaign), so the automation knows which campaign and fields to use.")
		}
		in.Action = &AutomationAction{Kind: "send", Send: &SendRequest{Tool: last.Tool, Campaign: last.Campaign, CampaignName: last.CampaignName, Fields: last.Fields, Custom: last.Custom, From: last.From}}
	case a.has("crm"):
		in.Action = &AutomationAction{Kind: "crm", CRM: a.str("crm"), Object: a.str("object")}
	case a.has("webhook"):
		in.Action = &AutomationAction{Kind: "webhook", URL: a.str("webhook")}
	}

	var v AutomationView
	if ref := strings.TrimSpace(a.str("automation")); ref != "" {
		list, err := au.List(t.ID)
		if err != nil {
			return nil, err
		}
		var found *AutomationView
		for i := range list {
			if list[i].ID == ref || norm(list[i].Name) == norm(ref) {
				found = &list[i]
				break
			}
		}
		if found == nil {
			return nil, toolErr("%s has no automation called %q", t.Name, ref)
		}
		if a["delete"] == true {
			if err := m.ops.Store.DeleteAutomation(found.ID); err != nil {
				return nil, err
			}
			return map[string]any{"table": t.Name, "deleted": found.Name}, nil
		}
		v, err = au.Update(ctx, found.ID, in)
	} else {
		v, err = au.Create(ctx, t.ID, in)
	}
	if err != nil {
		return nil, mcpSyncErr(err)
	}
	return mcpAutomation(v, columns), nil
}
