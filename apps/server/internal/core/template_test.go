package core

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestTemplate(t *testing.T) {
	columns := []Column{
		{ID: "c1", TableID: "t", Name: "Full name", Type: "text", Config: ColumnConfig{Type: "text"}},
		{ID: "c2", TableID: "t", Name: "Website", Type: "text", Config: ColumnConfig{Type: "text"}, Position: 1},
	}
	row := Row{ID: "r1", TableID: "t", Cells: map[string]Cell{
		"c1": {Value: sp("  Ada  King Lovelace "), Status: "idle"},
		"c2": {Value: sp("https://www.Acme.io/about"), Status: "idle"},
	}}

	t.Run("renderTemplate > fills placeholders case-insensitively and blanks unknown ones", func(t *testing.T) {
		got, d := testutil.Fastest(3, func() string {
			return RenderTemplate("Hi {{ first }} at {{Company}} {{nope}}!", map[string]string{"First": "Ada", "company": "Acme"})
		})
		equal(t, got, "Hi Ada at Acme !")
		testutil.Within(t, "render", d, time.Millisecond)
	})
	t.Run("renderTemplate > lists referenced columns once each", func(t *testing.T) {
		equal(t, TemplateRefs("{{A}} {{ B }} {{A}}"), []string{"A", "B"})
	})
	for _, c := range [][2]string{
		{"https://www.acme.io/path?q=1", "acme.io"},
		{"ada@Mail.Acme.co.uk", "mail.acme.co.uk"},
		{"acme.com", "acme.com"},
		{"http://acme.com:8080", "acme.com"},
		{"not a domain", ""},
		{"", ""},
	} {
		t.Run("extractDomain > "+c[0]+" -> "+c[1], func(t *testing.T) {
			got, d := testutil.Fastest(3, func() string { return ExtractDomain(c[0]) })
			equal(t, got, c[1])
			testutil.Within(t, "extract", d, time.Millisecond)
		})
	}
	t.Run("evaluateFormula > splits names and extracts domains from other columns", func(t *testing.T) {
		equal(t, EvaluateFormula(ColumnConfig{Op: "first_name", Source: "c1"}, columns, row), "Ada")
		equal(t, EvaluateFormula(ColumnConfig{Op: "last_name", Source: "c1"}, columns, row), "Lovelace")
		equal(t, EvaluateFormula(ColumnConfig{Op: "domain", Source: "c2"}, columns, row), "acme.io")
		got, d := testutil.Fastest(3, func() string {
			return EvaluateFormula(ColumnConfig{Op: "template", Template: "{{Full name}}|{{website}}"}, columns, row)
		})
		equal(t, got, "Ada  King Lovelace |https://www.Acme.io/about")
		testutil.Within(t, "formula", d, time.Millisecond)
	})
}
