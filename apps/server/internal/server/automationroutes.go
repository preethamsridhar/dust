package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// automationRoutes are a table's automations: list, make, change, delete, and each one's log.
func (a *app) automationRoutes(api func(string, Handler)) {
	input := func(r *http.Request) (AutomationInput, error) {
		body, err := ReadJSON(r, false)
		if err != nil {
			return AutomationInput{}, err
		}
		var in AutomationInput
		if v, ok := body["name"]; ok {
			s, _ := v.(string)
			in.Name = &s
		}
		if v, ok := body["enabled"]; ok {
			b, isBool := v.(bool)
			if !isBool {
				return in, httpErr(400, "enabled must be true or false")
			}
			in.Enabled = &b
		}
		in.When = body["when"]
		in.Existing, _ = body["existing"].(bool)
		if v, ok := body["action"]; ok {
			m, isObj := v.(map[string]any)
			if !isObj {
				return in, httpErr(400, "an automation adds rows to a campaign, pushes them to a CRM or posts them to a webhook")
			}
			act := &AutomationAction{}
			act.Kind, _ = m["kind"].(string)
			act.CRM, _ = m["crm"].(string)
			act.Object, _ = m["object"].(string)
			act.URL, _ = m["url"].(string)
			if s, ok := m["send"].(map[string]any); ok {
				req, err := sendRequestOf(s)
				if err != nil {
					return in, err
				}
				act.Send = &req
			}
			in.Action = act
		}
		return in, nil
	}
	// mine is the automation in the path, if it belongs to the table in the path.
	mine := func(r *http.Request) (string, error) {
		au, err := a.Store.GetAutomation(r.PathValue("aid"))
		if err != nil {
			return "", err
		}
		if au == nil || au.TableID != r.PathValue("id") {
			return "", httpErr(404, "automation not found")
		}
		return au.ID, nil
	}

	api("GET /tables/{id}/flow", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		f, err := a.flow(t)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, f)
	})
	api("GET /tables/{id}/automations", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		list, err := a.Automations.List(t.ID)
		if err != nil {
			return err
		}
		// A webhook URL (a Slack incoming webhook, say) lets whoever has it post: viewers see its host.
		if p := principalOf(r); p != nil && p.Role == "viewer" {
			for i := range list {
				if u, err := url.Parse(list[i].Action.URL); err == nil && list[i].Action.URL != "" {
					list[i].Action.URL = u.Scheme + "://" + u.Host + "/…"
				}
			}
		}
		return WriteJSON(w, 200, list)
	})
	api("POST /tables/{id}/automations", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		in, err := input(r)
		if err != nil {
			return err
		}
		v, err := a.Automations.Create(r.Context(), t.ID, in)
		if err != nil {
			return err
		}
		return WriteJSON(w, 201, v)
	})
	api("PATCH /tables/{id}/automations/{aid}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := mine(r)
		if err != nil {
			return err
		}
		in, err := input(r)
		if err != nil {
			return err
		}
		v, err := a.Automations.Update(r.Context(), id, in)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, v)
	})
	api("DELETE /tables/{id}/automations/{aid}", func(w http.ResponseWriter, r *http.Request) error {
		id, err := mine(r)
		if err != nil {
			return err
		}
		if err := a.Store.DeleteAutomation(id); err != nil {
			return err
		}
		return WriteJSON(w, 200, map[string]bool{"ok": true})
	})
	api("GET /tables/{id}/automations/{aid}/log", func(w http.ResponseWriter, r *http.Request) error {
		id, err := mine(r)
		if err != nil {
			return err
		}
		log, err := a.Store.AutomationLog(id)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, log)
	})
}

// flowItem is one step of how rows flow through a table, in words.
type flowItem struct {
	Kind   string `json:"kind"`
	Column string `json:"column,omitempty"`
	Text   string `json:"text"`
}

// tableFlow is how rows reach a table, what fills its columns in on its own, and where rows go from it.
type tableFlow struct {
	In    []flowItem `json:"in"`
	Steps []flowItem `json:"steps"`
	Out   []flowItem `json:"out"`
}

var flowKinds = map[string]string{"enrich": "Enrichment", "ai": "AI", "http": "HTTP call", "formula": "Formula", "lookup": "Lookup"}

func (a *app) flow(t *core.Table) (tableFlow, error) {
	f := tableFlow{In: []flowItem{}, Steps: []flowItem{}, Out: []flowItem{}}
	if h, err := a.Store.GetHook(t.ID); err != nil {
		return f, err
	} else if h != nil {
		f.In = append(f.In, flowItem{Kind: "webhook", Text: "Rows POSTed to the table's webhook"})
	}
	var sync *CrmSync
	if a.ops.CrmSync != nil {
		sync = a.ops.CrmSync.Get(t.ID)
	}
	if sync != nil && sync.Pull {
		f.In = append(f.In, flowItem{Kind: "crm", Text: fmt.Sprintf("Pulled from %s %s %s", crmName(sync.CRM), sync.Object, sync.Every)})
	}
	if a.ops.Refresher != nil {
		if r := a.ops.Refresher.Get(t.ID); r != nil {
			when := "by hand"
			if r.Every != "" {
				when = r.Every
			}
			f.In = append(f.In, flowItem{Kind: "warehouse", Text: fmt.Sprintf("Refreshed from %s %s", warehouseTitle(r.Source), when)})
		}
	}
	if a.ops.Audiences != nil {
		if au := a.ops.Audiences.Get(t.ID); au != nil {
			var names []string
			for _, s := range au.Sources {
				n := s.TableName
				if s.ViewName != "" {
					n += " (" + s.ViewName + ")"
				}
				names = append(names, n)
			}
			f.In = append(f.In, flowItem{Kind: "audience", Text: "Kept in step with " + strings.Join(names, ", ")})
		}
	}

	columns, err := a.Store.ListColumns(t.ID)
	if err != nil {
		return f, err
	}
	for _, c := range columns {
		cfg := c.Config
		label, known := flowKinds[cfg.Type]
		if !known {
			continue
		}
		var text string
		switch cfg.Type {
		case "formula":
			text = "Formula, kept up to date"
		case "lookup":
			text = "Lookup, kept up to date"
			if other, err := a.Store.GetTable(cfg.LookupTable); err == nil && other != nil {
				text = "Lookup in " + other.Name + ", kept up to date"
			}
		default:
			if !cfg.AutoRun && cfg.Refresh == "" {
				continue
			}
			where := ""
			if cfg.When != nil {
				where = " where " + describeCondition(cfg.When, columns)
			}
			parts := []string{label}
			if cfg.AutoRun {
				parts = append(parts, "runs on new rows"+where)
				if cfg.Refresh != "" {
					parts = append(parts, "again "+cfg.Refresh)
				}
			} else {
				parts = append(parts, "re-runs "+cfg.Refresh+where)
			}
			text = strings.Join(parts, ", ")
		}
		f.Steps = append(f.Steps, flowItem{Kind: cfg.Type, Column: c.Name, Text: text})
	}

	if a.Automations != nil {
		list, err := a.Automations.List(t.ID)
		if err != nil {
			return f, err
		}
		for _, au := range list {
			text := fmt.Sprintf("%s: when %s → %s", au.Name, au.WhenText, au.ThenText)
			if !au.Enabled {
				text += " (off)"
			}
			f.Out = append(f.Out, flowItem{Kind: "automation", Text: text})
		}
	}
	if sync != nil && sync.Push {
		f.Out = append(f.Out, flowItem{Kind: "crm", Text: fmt.Sprintf("Pushed to %s %s %s", crmName(sync.CRM), sync.Object, sync.Every)})
	}
	return f, nil
}

func warehouseTitle(id string) string {
	return map[string]string{"postgres": "Postgres", "bigquery": "BigQuery", "snowflake": "Snowflake", "databricks": "Databricks"}[id]
}
