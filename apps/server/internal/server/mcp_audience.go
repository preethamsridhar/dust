package server

import (
	"fmt"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// audienceOut is an audience as MCP tools report it: names, not ids.
func audienceOut(t *core.Table, au Audience) map[string]any {
	sources := make([]map[string]any, len(au.Sources))
	for i, s := range au.Sources {
		src := map[string]any{"table": s.TableName}
		if s.ViewName != "" {
			src["view"] = s.ViewName
		}
		sources[i] = src
	}
	out := map[string]any{"table": t.Name, "id": t.ID, "key": au.Key, "sources": sources, "rows": au.Rows, "added": au.Added, "updated": au.Updated, "removed": au.Removed}
	if au.Note != "" {
		out["note"] = au.Note
	}
	return out
}

func (m *mcpTools) audiences() (*Audiences, error) {
	if m.ops.Audiences == nil {
		return nil, mcpErr(httpErr(400, "audiences are off on this server"))
	}
	return m.ops.Audiences, nil
}

func (m *mcpTools) createAudience(a args, _ *core.JNode) (any, error) {
	aud, err := m.audiences()
	if err != nil {
		return nil, err
	}
	var au Audience
	au.Key = a.str("key")
	list, _ := a["sources"].([]any)
	for _, item := range list {
		src, _ := item.(map[string]any)
		ref, _ := src["table"].(string)
		t, err := m.findTable(ref)
		if err != nil {
			return nil, err
		}
		s := AudienceSource{TableID: t.ID}
		if v, _ := src["view"].(string); strings.TrimSpace(v) != "" {
			views, err := m.ops.Store.ListViews(t.ID)
			if err != nil {
				return nil, err
			}
			names := make([]string, len(views))
			for i, sv := range views {
				names[i] = sv.Name
				if sv.ID == v || norm(sv.Name) == norm(v) {
					s.ViewID = sv.ID
				}
			}
			if s.ViewID == "" {
				about := "it has no saved views"
				if len(names) > 0 {
					about = "its views: " + strings.Join(names, ", ")
				}
				return nil, mcpErr(httpErr(400, "%s", fmt.Sprintf("%s has no saved view named %s (%s)", t.Name, v, about)))
			}
		}
		au.Sources = append(au.Sources, s)
	}
	t, res, err := aud.Create(a.str("name"), au)
	if err != nil {
		return nil, mcpErr(err)
	}
	return audienceOut(&t, res), nil
}

func (m *mcpTools) refreshAudience(a args, _ *core.JNode) (any, error) {
	aud, err := m.audiences()
	if err != nil {
		return nil, err
	}
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	if aud.Get(t.ID) == nil {
		return nil, mcpErr(httpErr(400, "%s isn't an audience: make one with create_audience", t.Name))
	}
	res, err := aud.Refresh(t.ID)
	if err != nil {
		return nil, mcpErr(err)
	}
	return audienceOut(t, res), nil
}
