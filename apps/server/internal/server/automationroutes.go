package server

import (
	"net/http"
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

	api("GET /tables/{id}/automations", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		list, err := a.Automations.List(t.ID)
		if err != nil {
			return err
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
