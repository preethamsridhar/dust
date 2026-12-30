package server

import (
	"context"
	"errors"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// syncWithCrm sets up, runs or turns off a table's scheduled CRM sync.
func (m *mcpTools) syncWithCrm(_ context.Context, a args, _ *core.JNode) (any, error) {
	if m.ops.CrmSync == nil {
		return nil, toolErr("CRM sync isn't available on this server")
	}
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	s := m.ops.CrmSync
	switch {
	case a.str("every") == "off":
		if err := s.Clear(t.ID); err != nil {
			return nil, err
		}
		return map[string]any{"table": t.Name, "sync": "off"}, nil
	case a.has("every") || a.has("crm") || a.has("object") || a.has("pull") || a.has("push"):
		c := CrmSync{CRM: a.str("crm"), Object: a.str("object"), Every: a.str("every"), Pull: a["pull"] == true, Push: a["push"] == true}
		// What's left out comes from the current sync, so one setting can change at a time.
		if old := s.Get(t.ID); old != nil {
			if !a.has("crm") {
				c.CRM = old.CRM
			}
			if !a.has("object") {
				c.Object = old.Object
			}
			if !a.has("every") {
				c.Every = old.Every
			}
			if !a.has("pull") {
				c.Pull = old.Pull
			}
			if !a.has("push") {
				c.Push = old.Push
			}
		}
		if _, err := s.Set(t.ID, c); err != nil {
			return nil, mcpSyncErr(err)
		}
	}
	if a["run_now"] == true {
		if _, err := s.RunNow(t.ID); err != nil {
			return nil, mcpSyncErr(err)
		}
	}
	if c := s.Get(t.ID); c != nil {
		return c, nil
	}
	return map[string]any{"table": t.Name, "sync": "off"}, nil
}

// mcpSyncErr turns a refusal into a tool error the agent can act on.
func mcpSyncErr(err error) error {
	var he *HTTPError
	if errors.As(err, &he) && he.Status < 500 {
		return toolErr("%s", he.Message)
	}
	return err
}
