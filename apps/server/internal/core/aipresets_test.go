package core

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func preset(id string) AIPreset {
	for _, p := range AIPresets {
		if p.ID == id {
			return p
		}
	}
	panic(id)
}

func TestAIPresets(t *testing.T) {
	t.Run("AI prompt presets > cover categorise, summarise, personalise and more, each described", func(t *testing.T) {
		var ids []string
		for _, p := range AIPresets {
			ids = append(ids, p.ID)
			if len(p.Label) <= 3 || len(p.Description) <= 20 || len(p.Name) <= 2 {
				t.Fatalf("%s is missing a label, description or name", p.ID)
			}
		}
		equal(t, ids, []string{"summarise", "categorise", "personalise", "fit_score", "seniority", "extract"})
	})
	t.Run("AI prompt presets > fills the table's own column names into the prompt", func(t *testing.T) {
		cols := []string{"First name", "Job title", "Company name", "Website"}
		prompt := FillAIPreset(preset("personalise"), cols)
		for _, want := range []string{"{{First name}}", "{{Job title}}", "{{Company name}}"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%q missing from %q", want, prompt)
			}
		}
		if strings.Contains(prompt, "{{@") {
			t.Fatal("a slot was left unfilled")
		}
		for _, ref := range TemplateRefs(prompt) {
			found := false
			for _, c := range cols {
				found = found || c == ref
			}
			if !found {
				t.Fatalf("%q isn't a column", ref)
			}
		}
	})
	t.Run("AI prompt presets > uses the website when there's no company name, and a clear stand-in when nothing fits", func(t *testing.T) {
		if p := FillAIPreset(preset("summarise"), []string{"Email", "Company website"}); !strings.Contains(p, "{{Company website}}") {
			t.Fatal(p)
		}
		if p := FillAIPreset(preset("seniority"), []string{"Email"}); !strings.Contains(p, "{{Job title}}") {
			t.Fatal(p)
		}
	})
	t.Run("AI prompt presets > never takes Company name or Last name for a first name, nor a LinkedIn URL for a company", func(t *testing.T) {
		p := FillAIPreset(preset("personalise"), []string{"Last name", "Company name", "LinkedIn URL"})
		if !strings.Contains(p, "{{First name}}, {{Job title}} at {{Company name}}") {
			t.Fatal(p)
		}
		if p := FillAIPreset(preset("summarise"), []string{"LinkedIn URL"}); !strings.Contains(p, "{{Company}}") {
			t.Fatal(p)
		}
	})
	t.Run("AI prompt presets > leaves what the user has to decide in <angle brackets>", func(t *testing.T) {
		for _, id := range []string{"categorise", "fit_score", "extract"} {
			if !regexp.MustCompile(`<[^>]+>`).MatchString(FillAIPreset(preset(id), []string{"Company"})) {
				t.Fatal(id)
			}
		}
	})
	t.Run("AI prompt presets > fills every preset for a 200-column table quickly", func(t *testing.T) {
		var cols []string
		for i := 0; i < 200; i++ {
			cols = append(cols, fmt.Sprintf("Column %d", i))
		}
		cols = append(cols, "Company", "First name", "Title", "Description")
		out, d := testutil.Fastest(3, func() []string {
			var all []string
			for _, p := range AIPresets {
				all = append(all, FillAIPreset(p, cols))
			}
			return all
		})
		equal(t, len(out), len(AIPresets))
		testutil.Within(t, "fill every preset", d, 10*time.Millisecond)
	})
}
