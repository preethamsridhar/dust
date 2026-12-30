package store

import (
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// PromptVersionsKept is how many prompt versions a column keeps; older ones are dropped.
const PromptVersionsKept = 100

// PromptVersion is one saved version of an AI column's prompt, model, effort and web search.
type PromptVersion struct {
	Version      int    `json:"version"`
	Prompt       string `json:"prompt"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	WebSearch    bool   `json:"webSearch"`
	RestoredFrom int    `json:"restoredFrom,omitempty"`
	CreatedAt    string `json:"createdAt"`
}

func (s *Store) latestPrompt(columnID string) (*PromptVersion, error) {
	var v PromptVersion
	var raw string
	var from sql.NullInt64
	err := s.q.QueryRowContext(bg, `SELECT version, config, restored_from, created_at FROM prompt_versions
		WHERE column_id = ? ORDER BY version DESC LIMIT 1`, columnID).Scan(&v.Version, &raw, &from, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := v.fill(raw); err != nil {
		return nil, err
	}
	v.RestoredFrom = int(from.Int64)
	return &v, nil
}

func (v *PromptVersion) fill(raw string) error {
	var cfg core.ColumnConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		return err
	}
	v.Prompt, v.Model, v.Effort, v.WebSearch = cfg.Prompt, cfg.Model, cfg.Effort, cfg.WebSearch
	return nil
}

func (v PromptVersion) config() core.ColumnConfig {
	return core.ColumnConfig{Type: "ai", Prompt: v.Prompt, Model: v.Model, Effort: v.Effort, WebSearch: v.WebSearch}
}

// RecordPrompt returns the AI column's prompt version for config, saving a new version when it
// asks something the latest one doesn't (another prompt, model, effort or web search). It returns
// 0 for other column types. restoredFrom notes the version a restore brought back.
func (s *Store) RecordPrompt(columnID string, config core.ColumnConfig, restoredFrom int) (int, error) {
	if config.Type != "ai" {
		return 0, nil
	}
	// Read the latest version and add the next in one transaction, so two runs starting together
	// can't both add the same version.
	version := 0
	err := s.Tx(func(tx *Store) error {
		v, err := tx.recordPrompt(columnID, config, restoredFrom)
		version = v
		return err
	})
	return version, err
}

func (s *Store) recordPrompt(columnID string, config core.ColumnConfig, restoredFrom int) (int, error) {
	latest, err := s.latestPrompt(columnID)
	if err != nil {
		return 0, err
	}
	if latest != nil && core.SamePrompt(latest.config(), config) {
		return latest.Version, nil
	}
	next := 1
	if latest != nil {
		next = latest.Version + 1
	}
	raw, err := json.Marshal(PromptVersion{Prompt: config.Prompt, Model: config.Model, Effort: config.Effort, WebSearch: config.WebSearch}.config())
	if err != nil {
		return 0, err
	}
	var from any
	if restoredFrom > 0 {
		from = restoredFrom
	}
	if _, err := s.exec("INSERT INTO prompt_versions (column_id, version, config, restored_from, created_at) VALUES (?, ?, ?, ?, ?)",
		columnID, next, string(raw), from, nowISO()); err != nil {
		return 0, err
	}
	_, err = s.exec("DELETE FROM prompt_versions WHERE column_id = ? AND version <= ?", columnID, next-PromptVersionsKept)
	return next, err
}

// PromptVersions lists an AI column's prompt versions, newest first. A column from before
// versions were kept gets its current prompt saved as version 1 first.
func (s *Store) PromptVersions(column core.Column) ([]PromptVersion, error) {
	if _, err := s.RecordPrompt(column.ID, column.Config, 0); err != nil {
		return nil, err
	}
	rows, err := s.q.QueryContext(bg, `SELECT version, config, restored_from, created_at FROM prompt_versions
		WHERE column_id = ? ORDER BY version DESC`, column.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PromptVersion{}
	for rows.Next() {
		var v PromptVersion
		var raw string
		var from sql.NullInt64
		if err := rows.Scan(&v.Version, &raw, &from, &v.CreatedAt); err != nil {
			return nil, err
		}
		if err := v.fill(raw); err != nil {
			return nil, err
		}
		v.RestoredFrom = int(from.Int64)
		out = append(out, v)
	}
	return out, rows.Err()
}

// GetPromptVersion is one saved version, or nil when the column has no such version.
func (s *Store) GetPromptVersion(columnID string, version int) (*PromptVersion, error) {
	var v PromptVersion
	var raw string
	var from sql.NullInt64
	err := s.q.QueryRowContext(bg, `SELECT version, config, restored_from, created_at FROM prompt_versions
		WHERE column_id = ? AND version = ?`, columnID, version).Scan(&v.Version, &raw, &from, &v.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := v.fill(raw); err != nil {
		return nil, err
	}
	v.RestoredFrom = int(from.Int64)
	return &v, nil
}
