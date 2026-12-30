package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func vcell(v string) core.Cell { return core.Cell{Value: &v, Status: "done"} }

// The server reads a saved view's search and filters exactly as the web app does
// (apps/web/src/lib/view.ts), so an audience holds the rows its source view shows.
func TestMatchView(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	cols := []core.Column{{ID: "c_title"}, {ID: "c_emp"}, {ID: "c_email"}, {ID: "c_job"}}
	recent := vcell("Globex")
	recent.Meta = &core.CellMeta{ChangedAt: now.Add(-48 * time.Hour).Format(time.RFC3339)}
	low := vcell("x@acme.example")
	low.Meta = &core.CellMeta{LowConfidence: true}
	row := core.Row{ID: "r1", Cells: map[string]core.Cell{"c_title": vcell("VP Sales"), "c_emp": vcell("1,200"), "c_email": low, "c_job": recent}}
	errRow := core.Row{ID: "r2", Cells: map[string]core.Cell{"c_title": vcell("  "), "c_email": {Status: "error"}}}

	for _, tc := range []struct {
		view ViewConfig
		r    core.Row
		want bool
	}{
		{ViewConfig{}, row, true},
		{ViewConfig{Search: " vp SALES "}, row, true},
		{ViewConfig{Search: "nobody"}, row, false},
		{ViewConfig{Filters: []ViewFilter{{"c_title", "contains", "vp"}}}, row, true},
		{ViewConfig{Filters: []ViewFilter{{"c_title", "not_contains", "vp"}}}, row, false},
		{ViewConfig{Filters: []ViewFilter{{"c_title", "equals", " vp sales "}}}, row, true},
		{ViewConfig{Filters: []ViewFilter{{"c_emp", "greater_than", "1000"}}}, row, true},
		{ViewConfig{Filters: []ViewFilter{{"c_emp", "less_than", "1000"}}}, row, false},
		{ViewConfig{Filters: []ViewFilter{{"c_emp", "greater_than", "lots"}}}, row, true}, // not a number: ignored, as in the app
		{ViewConfig{Filters: []ViewFilter{{"c_title", "contains", "  "}}}, row, true},     // no value: ignored
		{ViewConfig{Filters: []ViewFilter{{"c_gone", "is_empty", ""}}}, row, true},        // deleted column: ignored
		{ViewConfig{Filters: []ViewFilter{{"c_title", "is_empty", ""}}}, errRow, true},
		{ViewConfig{Filters: []ViewFilter{{"c_title", "not_empty", ""}}}, errRow, false},
		{ViewConfig{Filters: []ViewFilter{{"c_email", "has_error", ""}}}, errRow, true},
		{ViewConfig{Filters: []ViewFilter{{"c_email", "low_confidence", ""}}}, row, true},
		{ViewConfig{Filters: []ViewFilter{{"c_job", "changed_recently", ""}}}, row, true},
		{ViewConfig{Filters: []ViewFilter{{"c_title", "changed_recently", ""}}}, row, false},
		{ViewConfig{Filters: []ViewFilter{{"c_title", "contains", "vp"}, {"c_emp", "less_than", "10"}}}, row, false},
	} {
		if got := MatchView(tc.view, cols, now)(tc.r); got != tc.want {
			t.Errorf("%+v on %s: got %v", tc.view, tc.r.ID, got)
		}
	}

	// 50,000 rows through three filters and a search in well under the time a refresh may take.
	rows := make([]core.Row, 50_000)
	for i := range rows {
		rows[i] = core.Row{ID: fmt.Sprint(i), Cells: map[string]core.Cell{"c_title": vcell(fmt.Sprintf("VP %d", i)), "c_emp": vcell(fmt.Sprint(i % 2000))}}
	}
	match := MatchView(ViewConfig{Search: "vp", Filters: []ViewFilter{{"c_title", "contains", "vp"}, {"c_emp", "greater_than", "500"}, {"c_email", "is_empty", ""}}}, cols, now)
	start := time.Now()
	n := 0
	for _, r := range rows {
		if match(r) {
			n++
		}
	}
	testutil.Within(t, "matching 50,000 rows against a view", time.Since(start), 100*time.Millisecond)
	if n != 37_475 {
		t.Fatal(n)
	}
}
