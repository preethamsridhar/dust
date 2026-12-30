package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// MaxViews is how many saved views a table may have.
const MaxViews = 50

// The filters the web app offers (apps/web/src/lib/view.ts FILTER_OPS).
var viewFilterOps = map[string]bool{
	"contains": true, "not_contains": true, "equals": true, "is_empty": true, "not_empty": true,
	"greater_than": true, "less_than": true, "has_error": true, "low_confidence": true, "changed_recently": true,
}

// ViewFilter, ViewSort and ViewConfig are a saved view's set, as the web app keeps it.
type ViewFilter struct {
	ColumnID string `json:"columnId"`
	Op       string `json:"op"`
	Value    string `json:"value"`
}

type ViewSort struct {
	ColumnID string `json:"columnId"`
	Dir      string `json:"dir"`
}

type ViewConfig struct {
	Search  string       `json:"search"`
	Filters []ViewFilter `json:"filters"`
	Sort    *ViewSort    `json:"sort"`
	Hidden  []string     `json:"hidden"`
}

// validateView checks a view from a request body and returns it with every part present.
func validateView(raw any) (json.RawMessage, error) {
	if raw == nil {
		raw = map[string]any{}
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, errors.New("view must be an object")
	}
	v := ViewConfig{Filters: []ViewFilter{}, Hidden: []string{}}
	text := func(x any, what string, max int) (string, error) {
		if x == nil {
			return "", nil
		}
		s, ok := x.(string)
		if !ok {
			return "", fmt.Errorf("%s must be text", what)
		}
		if utf16Len(s) > max {
			return "", fmt.Errorf("%s is too long", what)
		}
		return s, nil
	}
	var err error
	if v.Search, err = text(m["search"], "search", 500); err != nil {
		return nil, err
	}
	if f := m["filters"]; f != nil {
		list, ok := f.([]any)
		if !ok {
			return nil, errors.New("filters must be a list")
		}
		if len(list) > 20 {
			return nil, errors.New("20 filters at most")
		}
		for _, item := range list {
			fm, ok := item.(map[string]any)
			if !ok {
				return nil, errors.New("each filter must be an object")
			}
			var vf ViewFilter
			if vf.ColumnID, err = text(fm["columnId"], "a filter's column", 100); err != nil || vf.ColumnID == "" {
				return nil, errors.New("each filter needs a column")
			}
			op, _ := fm["op"].(string)
			if !viewFilterOps[op] {
				return nil, fmt.Errorf("unknown filter %s", op)
			}
			vf.Op = op
			if vf.Value, err = text(fm["value"], "a filter's value", 500); err != nil {
				return nil, err
			}
			v.Filters = append(v.Filters, vf)
		}
	}
	if s := m["sort"]; s != nil {
		sm, ok := s.(map[string]any)
		if !ok {
			return nil, errors.New("sort must be an object")
		}
		col, _ := sm["columnId"].(string)
		if col == "" {
			return nil, errors.New("sort needs a column")
		}
		dir, _ := sm["dir"].(string)
		if dir != "asc" && dir != "desc" {
			return nil, errors.New("sort dir must be asc or desc")
		}
		v.Sort = &ViewSort{col, dir}
	}
	if h := m["hidden"]; h != nil {
		list, ok := h.([]any)
		if !ok || len(list) > 500 {
			return nil, errors.New("hidden must be a list of column ids")
		}
		for _, item := range list {
			id, ok := item.(string)
			if !ok || id == "" || len(id) > 100 {
				return nil, errors.New("hidden must be a list of column ids")
			}
			v.Hidden = append(v.Hidden, id)
		}
	}
	return json.Marshal(v)
}

// viewName trims a view's name and checks it is free in the table (except is the view being renamed).
func (a *app) viewName(tableID string, raw any, except string) (string, error) {
	s, _ := raw.(string)
	name := strings.TrimSpace(s)
	if name == "" {
		return "", httpErr(400, "name is empty")
	}
	if utf16Len(name) > 80 {
		return "", httpErr(400, "name is too long (80 characters at most)")
	}
	views, err := a.Store.ListViews(tableID)
	if err != nil {
		return "", err
	}
	for _, v := range views {
		if v.ID != except && strings.EqualFold(v.Name, name) {
			return "", httpErr(409, "a view named %s already exists", name)
		}
	}
	return name, nil
}

func (a *app) listViews(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	views, err := a.Store.ListViews(t.ID)
	if err != nil {
		return err
	}
	return WriteJSON(w, 200, views)
}

func (a *app) createView(w http.ResponseWriter, r *http.Request) error {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, false)
	if err != nil {
		return err
	}
	name, err := a.viewName(t.ID, body["name"], "")
	if err != nil {
		return err
	}
	view, err := validateView(body["view"])
	if err != nil {
		return httpErr(400, "%s", err.Error())
	}
	existing, err := a.Store.ListViews(t.ID)
	if err != nil {
		return err
	}
	if len(existing) >= MaxViews {
		return httpErr(409, "a table keeps %d views at most: delete one first", MaxViews)
	}
	v, err := a.Store.CreateView(t.ID, name, view)
	if err != nil {
		return err
	}
	a.reload(t.ID, "views changed")
	return WriteJSON(w, 201, v)
}

func (a *app) view(r *http.Request) (*store.SavedView, error) {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	v, err := a.Store.GetView(t.ID, r.PathValue("viewId"))
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, httpErr(404, "view not found")
	}
	return v, nil
}

func (a *app) updateView(w http.ResponseWriter, r *http.Request) error {
	v, err := a.view(r)
	if err != nil {
		return err
	}
	body, err := ReadJSON(r, false)
	if err != nil {
		return err
	}
	var name *string
	if raw, set := body["name"]; set {
		n, err := a.viewName(v.TableID, raw, v.ID)
		if err != nil {
			return err
		}
		name = &n
	}
	var view json.RawMessage
	if raw, set := body["view"]; set {
		if view, err = validateView(raw); err != nil {
			return httpErr(400, "%s", err.Error())
		}
	}
	if err := a.Store.UpdateView(v.ID, name, view); err != nil {
		return err
	}
	a.reload(v.TableID, "views changed")
	updated, err := a.Store.GetView(v.TableID, v.ID)
	if err != nil {
		return err
	}
	return WriteJSON(w, 200, updated)
}

func (a *app) deleteView(w http.ResponseWriter, r *http.Request) error {
	v, err := a.view(r)
	if err != nil {
		return err
	}
	if err := a.Store.DeleteView(v.ID); err != nil {
		return err
	}
	a.reload(v.TableID, "views changed")
	return noContent(w)
}
