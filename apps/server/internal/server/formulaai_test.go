package server

// The AI formula helper: describe a formula in words, Claude writes it, and the server checks it
// (and shows what it gives on the first rows) before anything is saved.

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestFormulaHelper(t *testing.T) {
	suggest := func(e *appEnv, tb imported, description string) response {
		return e.call("POST", "/tables/"+tb.id+"/formula/suggest", map[string]any{"description": description})
	}

	t.Run("turns words into a checked formula, with what it gives on the first rows", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"})
		tb := e.importTable()
		e.aiReply = func(req ResearchRequest) (string, error) {
			return "Here it is:\n```json\n{\"formula\": {\"op\": \"template\", \"template\": \"{{First name}} {{Last name}}\"}, \"explanation\": \"Joins the first and last name with a space.\"}\n```", nil
		}
		start := time.Now()
		res := suggest(e, tb, "full name")
		testutil.Within(t, "a suggestion, not counting the model", time.Since(start), 100*time.Millisecond)
		expectMatch(t, "suggestion", res.obj(), map[string]any{
			"config":      map[string]any{"type": "formula", "op": "template", "template": "{{First name}} {{Last name}}"},
			"explanation": "Joins the first and last name with a space.",
			"preview":     []any{map[string]any{"value": "Ada Lovelace"}, map[string]any{"value": "Nobody Here"}, map[string]any{"value": "Grace"}},
			"tries":       1,
		})
		// Claude was told the formulas Dust has (as its own instructions, not the cell-filling ones),
		// the columns and the description.
		p := e.prompts[0]
		if !strings.HasPrefix(p.System, "You write formula columns") || strings.Contains(p.System, "Not found") {
			t.Fatalf("system prompt:\n%s", p.System)
		}
		for _, want := range []string{`"First name"`, `"Website"`, "domain", "template", "score", "full name"} {
			if !strings.Contains(p.System+p.Prompt, want) {
				t.Fatalf("the prompt doesn't mention %s:\n%s", want, p.Prompt)
			}
		}
		if p.WebSearch {
			t.Fatal("a formula doesn't need the web")
		}
	})

	t.Run("columns are named by name, any case, and a lead score comes back with ids", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"})
		tb := e.importTable()
		e.aiReply = func(ResearchRequest) (string, error) {
			return `{"formula": {"op": "score", "rules": [{"column": "website", "test": "contains", "value": "acme", "points": 10}, {"column": "Last name", "test": "is_empty", "points": -5}]}, "explanation": "10 for Acme, -5 without a last name."}`, nil
		}
		res := suggest(e, tb, "score acme leads")
		expectMatch(t, "score", res.obj(), map[string]any{"config": map[string]any{"op": "score", "rules": []any{
			map[string]any{"columnId": tb.col("Website"), "op": "contains", "value": "acme", "points": 10.0},
			map[string]any{"columnId": tb.col("Last name"), "op": "is_empty", "points": -5.0},
		}}, "preview": []any{map[string]any{"value": "10"}, map[string]any{"value": "10"}, map[string]any{"value": "-5"}}})
	})

	t.Run("a formula that doesn't check out goes back to Claude once, with what was wrong", func(t *testing.T) {
		e := newAppEnv(t, "", map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"})
		tb := e.importTable()
		calls := 0
		e.aiReply = func(req ResearchRequest) (string, error) {
			calls++
			if calls == 1 {
				return `{"formula": {"op": "domain", "source": "Company URL"}, "explanation": "x"}`, nil
			}
			if !strings.Contains(req.Prompt, `no column "Company URL"`) {
				t.Errorf("the retry didn't say what was wrong:\n%s", req.Prompt)
			}
			return `{"formula": {"op": "domain", "source": "Website"}, "explanation": "The website's domain."}`, nil
		}
		res := suggest(e, tb, "company domain")
		expectMatch(t, "fixed", res.obj(), map[string]any{"config": map[string]any{"op": "domain", "source": tb.col("Website")}, "tries": 2,
			"preview": []any{map[string]any{"value": "acme.io"}, map[string]any{"value": "acme.io"}, map[string]any{"value": "beta.dev"}}})

		// Twice wrong: say so, and save nothing.
		e.aiReply = func(ResearchRequest) (string, error) { return "I can't do that.", nil }
		res = suggest(e, tb, "the weather in Paris")
		if res.status != 422 || !strings.Contains(res.text, "Couldn't turn that into a formula") {
			t.Fatal(res.status, res.text)
		}
		if n := len(e.call("GET", "/tables/"+tb.id, nil).obj()["columns"].([]any)); n != 3 {
			t.Fatal("a column was added:", n)
		}
	})

	t.Run("the description is checked, and Claude's errors are explained", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		tb := e.importTable()
		for body, want := range map[string]string{"": "describe the formula", strings.Repeat("x", 1001): "1,000 characters at most"} {
			if res := suggest(e, tb, body); res.status != 400 || !strings.Contains(res.text, want) {
				t.Fatal(res.status, res.text)
			}
		}
		e.aiReply = func(ResearchRequest) (string, error) { return "", errors.New(NoKeyMessage) }
		if res := suggest(e, tb, "full name"); res.status != 502 || !strings.Contains(res.text, "No Anthropic API key") {
			t.Fatal(res.status, res.text)
		}
	})
}

// Editing a formula column: the helper leaves that column out, so a formula can't read itself.
func TestFormulaHelperLeavesOutTheColumnBeingEdited(t *testing.T) {
	e := newAppEnv(t, "", map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"})
	tb := e.importTable()
	score := e.addColumn(tb.id, "Score", map[string]any{"type": "formula", "op": "score", "rules": []any{
		map[string]any{"columnId": tb.col("Website"), "op": "not_empty", "points": 1},
	}})
	var prompts []string
	e.aiReply = func(req ResearchRequest) (string, error) {
		prompts = append(prompts, req.Prompt)
		return `{"formula": {"op": "score", "rules": [{"column": "Score", "test": "not_empty", "points": 10}]}, "explanation": "x"}`, nil
	}
	res := e.call("POST", "/tables/"+tb.id+"/formula/suggest", map[string]any{"description": "10 if Score is filled", "columnId": score})
	if res.status != 422 || !strings.Contains(res.text, `no column \"Score\"`) {
		t.Fatal(res.status, res.text)
	}
	if strings.Contains(prompts[0], `"Score"`) {
		t.Fatalf("the column being edited was offered:\n%s", prompts[0])
	}
	if res := e.call("POST", "/tables/"+tb.id+"/formula/suggest", map[string]any{"description": "x", "columnId": "col_nope"}); res.status != 400 {
		t.Fatal(res.status, res.text)
	}
}
