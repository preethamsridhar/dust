package server

// MCP tools for the formula helper and Google Sheets.

import (
	"context"
	"errors"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/prospect"
)

// formulaForMCP is a formula as add_column takes it: columns by name.
func formulaForMCP(cfg core.ColumnConfig, columns []core.Column) map[string]any {
	name := func(id string) string {
		for _, c := range columns {
			if c.ID == id {
				return c.Name
			}
		}
		return id
	}
	out := map[string]any{"op": cfg.Op}
	if cfg.Source != "" {
		out["source"] = name(cfg.Source)
	}
	if cfg.Template != "" {
		out["template"] = cfg.Template
	}
	if cfg.Op == "score" {
		rules := make([]map[string]any, len(cfg.ScoreRules))
		for i, r := range cfg.ScoreRules {
			rules[i] = map[string]any{"column": name(r.ColumnID), "test": r.Op, "points": r.Points}
			if r.Value != "" {
				rules[i]["value"] = r.Value
			}
		}
		out["rules"] = rules
	}
	return out
}

func (m *mcpTools) suggestFormula(ctx context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	self := ""
	if a.str("column") != "" {
		col, _, err := m.column(t, a.str("column"))
		if err != nil {
			return nil, err
		}
		if col.Config.Type != "formula" {
			return nil, toolErr("%s isn't a formula column: add a new column with add_column instead", col.Name)
		}
		self = col.ID
	}
	s, columns, err := m.ops.SuggestFormula(ctx, m.settings, t.ID, a.str("description"), self)
	if err != nil {
		return nil, err
	}
	preview := make([]map[string]any, len(s.Preview))
	for i, p := range s.Preview {
		preview[i] = map[string]any{"row": p.RowID, "value": p.Value}
	}
	return map[string]any{"formula": formulaForMCP(s.Config, columns), "explanation": s.Explanation, "preview": preview, "tries": s.Tries}, nil
}

func (m *mcpTools) importGoogleSheet(ctx context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.ops.ImportSheet(ctx, m.settings, a.str("url"), a.str("tab"), a.str("name"))
	if err != nil {
		return nil, err
	}
	return m.importedTable(t)
}

// importedTable is a new table as the import tools return it: its id and name, rows and columns.
func (m *mcpTools) importedTable(t core.Table) (any, error) {
	columns, err := m.ops.Store.ListColumns(t.ID)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(columns))
	for i, c := range columns {
		names[i] = c.Name
	}
	rows := 0
	if t.RowCount != nil {
		rows = *t.RowCount
	}
	return map[string]any{"table_id": t.ID, "table": t.Name, "rows": rows, "columns": names}, nil
}

func (m *mcpTools) exportToGoogleSheet(ctx context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	res, err := m.ops.ExportSheet(ctx, m.settings, t, a.str("url"), a.str("tab"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"tab": res.Tab, "rows": res.Rows, "created": res.Created, "shared_with": res.SharedWith}, nil
}

// findProspects searches a provider for people or companies into a new table.
func (m *mcpTools) findProspects(ctx context.Context, a args, _ *core.JNode) (any, error) {
	provider := a.str("provider")
	limit := DefaultFindLimit
	if a.has("limit") {
		limit = int(a.num("limit"))
	}
	req := FindRequest{Name: a.str("name"), Query: prospect.Query{Provider: provider, Kind: prospect.Kind(a.str("kind")), Limit: limit, Filters: prospect.Filters{
		Titles: a.strs("titles"), Keywords: a.strs("keywords"), Locations: a.strs("locations"), Domains: a.strs("domains"), SimilarTo: a.strs("similar_to"), Technologies: a.strs("technologies"), Hiring: a.strs("hiring"), FundedSince: a.str("funded_since"),
		IntentProduct: a.str("intent_product"), MinIntent: int(a.num("min_intent")), ActiveDays: int(a.num("active_days")),
		MinEmployees: int(a.num("min_employees")), MaxEmployees: int(a.num("max_employees")),
	}}}
	res, err := m.ops.FindProspects(ctx, req)
	if err != nil {
		var he *HTTPError
		if errors.As(err, &he) {
			return nil, toolErr("%s", he.Message)
		}
		return nil, err
	}
	if res.Table == nil {
		return map[string]any{"table_id": nil, "rows": 0, "total": res.Total, "skipped": res.Skipped, "credits": res.Credits,
			"summary": prospect.NoRows(req.Kind, prospect.ProviderName(res.Provider), res.Skipped)}, nil
	}
	columns, err := m.ops.Store.ListColumns(res.Table.ID)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(columns))
	for i, c := range columns {
		names[i] = c.Name
	}
	return map[string]any{"table_id": res.Table.ID, "table": res.Table.Name, "rows": res.Rows, "total": res.Total, "skipped": res.Skipped,
		"credits": res.Credits, "columns": names, "partial": orNil(res.Partial),
		"summary": prospect.Summary(req.Kind, prospect.ProviderName(res.Provider), res.Rows, res.Total, res.Skipped, res.Credits)}, nil
}

func (m *mcpTools) importFromPostgres(ctx context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.ops.ImportPostgres(ctx, m.settings, a.str("query"), a.str("name"))
	if err != nil {
		return nil, err
	}
	return m.importedTable(t)
}

func (m *mcpTools) importFromBigQuery(ctx context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.ops.ImportBigQuery(ctx, m.settings, a.str("query"), a.str("name"))
	if err != nil {
		return nil, err
	}
	return m.importedTable(t)
}

func (m *mcpTools) importFromSnowflake(ctx context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.ops.ImportSnowflake(ctx, m.settings, a.str("query"), a.str("name"))
	if err != nil {
		return nil, err
	}
	return m.importedTable(t)
}

func (m *mcpTools) importFromDatabricks(ctx context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.ops.ImportDatabricks(ctx, m.settings, a.str("query"), a.str("name"))
	if err != nil {
		return nil, err
	}
	return m.importedTable(t)
}

func (m *mcpTools) refreshImport(_ context.Context, a args, _ *core.JNode) (any, error) {
	t, err := m.findTable(a.str("table"))
	if err != nil {
		return nil, err
	}
	if m.ops.Refresher == nil {
		return nil, toolErr("refreshing isn't available here")
	}
	ref, err := m.ops.Refresher.RunNow(t.ID)
	if err != nil {
		return nil, err
	}
	l := ref.Last
	return map[string]any{"table": t.Name, "status": l.Status, "added": l.Added, "updated": l.Updated, "gone": l.Gone, "summary": l.Summary}, nil
}
