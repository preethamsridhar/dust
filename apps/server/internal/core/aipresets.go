package core

import (
	"regexp"
	"strings"
)

// AIPreset is a ready-made prompt for an AI column. Its template names what it needs as
// {{@slot}}; FillAIPreset swaps each slot for the table's best-matching column.
// What only the user can decide is left in <angle brackets>.
type AIPreset struct {
	ID          string
	Label       string
	Description string
	Name        string // suggested column name
	WebSearch   bool
	Effort      string
	Template    string
}

// AIPresets are the presets offered for AI columns.
var AIPresets = []AIPreset{
	{"summarise", "Summarise a company", "One plain sentence on what the company does and who it sells to.", "Summary", true, "low",
		"In one sentence of at most 25 words, say what {{@company}} does and who it sells to. Plain words, no marketing language."},
	{"categorise", "Categorise", "Puts each company in exactly one of your categories. Edit the list to yours.", "Category", true, "low",
		"Put {{@company}} into exactly one of these categories: <SaaS, Fintech, E-commerce, Healthcare, Other>. Answer with the category only."},
	{"personalise", "Personalised opener", "A first line for a cold email, about something specific and recent at the person's company.", "Opener", true, "",
		"Write the opening line of a cold email to {{@first_name}}, {{@title}} at {{@company}}. Mention one specific, recent thing about the company. One sentence, under 30 words, no greeting, no flattery."},
	{"fit_score", "Fit score", "Scores each company 1-10 against your ideal customer, with the reason. Describe yours in the prompt.", "Fit score", true, "",
		`Score from 1 to 10 how well {{@company}} fits this ideal customer: <B2B software, 50-500 employees, sells to sales teams>. Answer as "<score> - <reason in under 15 words>".`},
	{"seniority", "Seniority from title", "Turns a job title into a level: C-level, VP, Director, Manager or Individual contributor. No web search.", "Seniority", false, "low",
		`Classify the job title "{{@title}}" as one of: C-level, VP, Director, Manager, Individual contributor. Answer with the level only.`},
	{"extract", "Extract from text", "Pulls one fact out of a text column, such as a description or notes. No web search.", "Extracted", false, "low",
		"From the text below, extract <the main product>. Answer with the value only, or \"Not found\".\n\n{{@text}}"},
}

var slots = map[string]struct {
	label string
	names []string
}{
	"company":    {"Company", []string{"company", "companyname", "organization", "organisation", "account", "domain", "companydomain", "website", "companywebsite"}},
	"first_name": {"First name", []string{"firstname", "first", "givenname", "fullname"}},
	"title":      {"Job title", []string{"jobtitle", "title", "position", "role"}},
	"text":       {"Description", []string{"description", "about", "bio", "notes", "summary", "text"}},
}

var (
	nonLetters = regexp.MustCompile(`[^a-z]`)
	slotRef    = regexp.MustCompile(`\{\{@(\w+)\}\}`)
)

func letters(s string) string { return nonLetters.ReplaceAllString(strings.ToLower(s), "") }

// pickColumn finds the column that best fits a slot: an exact name in order of preference,
// then one whose name contains it.
func pickColumn(slot string, names []string) string {
	want := slots[slot].names
	normed := make([]string, len(names))
	for i, n := range names {
		normed[i] = letters(n)
	}
	for _, w := range want {
		for i, n := range normed {
			if n == w {
				return names[i]
			}
		}
	}
	for _, w := range want {
		for i, n := range normed {
			if strings.Contains(n, w) {
				return names[i]
			}
		}
	}
	return ""
}

// FillAIPreset returns the preset's prompt with {{@slot}} replaced by this table's column
// names, or by a plain stand-in such as {{Company}} when no column fits.
func FillAIPreset(p AIPreset, columnNames []string) string {
	return slotRef.ReplaceAllStringFunc(p.Template, func(m string) string {
		slot := slotRef.FindStringSubmatch(m)[1]
		if name := pickColumn(slot, columnNames); name != "" {
			return "{{" + name + "}}"
		}
		if s, ok := slots[slot]; ok {
			return "{{" + s.label + "}}"
		}
		return "{{" + slot + "}}"
	})
}

// PresetTemplateForAgents shows a preset's prompt with its slots spelled out, e.g. {{<company column>}}.
func PresetTemplateForAgents(p AIPreset) string {
	return slotRef.ReplaceAllString(p.Template, "{{<$1 column>}}")
}
