package server

import (
	"net/http"
	"strconv"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// PromptVersionInfo is a prompt version and how many of the column's cells it filled.
type PromptVersionInfo struct {
	store.PromptVersion
	Cells int `json:"cells"`
}

func (a *app) aiColumn(r *http.Request) (*core.Column, error) {
	t, err := a.table(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	col, err := a.column(t.ID, r.PathValue("colId"))
	if err != nil {
		return nil, err
	}
	if col.Config.Type != "ai" {
		return nil, httpErr(400, "only AI columns have prompt versions")
	}
	return col, nil
}

func (a *app) promptVersions(w http.ResponseWriter, r *http.Request) error {
	col, err := a.aiColumn(r)
	if err != nil {
		return err
	}
	versions, err := a.Store.PromptVersions(*col)
	if err != nil {
		return err
	}
	rows, err := a.Store.ListRows(col.TableID)
	if err != nil {
		return err
	}
	filled := map[int]int{}
	for _, row := range rows {
		if c, ok := row.Cells[col.ID]; ok && c.Meta != nil && c.Meta.PromptVersion > 0 {
			filled[c.Meta.PromptVersion]++
		}
	}
	out := make([]PromptVersionInfo, len(versions))
	for i, v := range versions {
		out[i] = PromptVersionInfo{v, filled[v.Version]}
	}
	current := 0
	if len(versions) > 0 {
		current = versions[0].Version
	}
	return WriteJSON(w, 200, map[string]any{"current": current, "versions": out})
}

func (a *app) restorePrompt(w http.ResponseWriter, r *http.Request) error {
	col, err := a.aiColumn(r)
	if err != nil {
		return err
	}
	raw := r.PathValue("version")
	n, err := strconv.Atoi(raw)
	var v *store.PromptVersion
	if err == nil {
		if v, err = a.Store.GetPromptVersion(col.ID, n); err != nil {
			return err
		}
	}
	if v == nil {
		return httpErr(404, "no prompt version %s", raw)
	}
	cfg := col.Config
	cfg.Prompt, cfg.Model, cfg.Effort, cfg.WebSearch = v.Prompt, v.Model, v.Effort, v.WebSearch
	if !core.SamePrompt(cfg, col.Config) {
		err = a.Store.Tx(func(tx *store.Store) error {
			if _, err := tx.RecordPrompt(col.ID, cfg, v.Version); err != nil {
				return err
			}
			return tx.UpdateColumn(col.ID, nil, &cfg)
		})
		if err != nil {
			return err
		}
		a.reload(col.TableID, "column changed")
	}
	updated, err := a.Store.GetColumn(col.ID)
	if err != nil {
		return err
	}
	return WriteJSON(w, 200, updated)
}
