package core

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestSignalPresets(t *testing.T) {
	t.Run("signal presets > each preset is a scheduled column with a signal rule", func(t *testing.T) {
		var ids []string
		for _, p := range SignalPresets {
			ids = append(ids, p.ID)
			if p.Refresh != "daily" && p.Refresh != "weekly" {
				t.Fatalf("%s: refresh %q", p.ID, p.Refresh)
			}
			if !slices.Contains([]string{"changed", "increased", "decreased"}, p.Signal.When) {
				t.Fatalf("%s: when %q", p.ID, p.Signal.When)
			}
			if p.Kind == "enrich" {
				var outs []string
				for _, o := range Recipes[p.Recipe].Outputs {
					outs = append(outs, o.Name)
				}
				if !slices.Contains(outs, p.Output) {
					t.Fatalf("%s: %s has no output %s", p.ID, p.Recipe, p.Output)
				}
				for _, id := range p.Providers {
					if !Providers[id].Info().Supports(p.Recipe) {
						t.Fatalf("%s: %s", p.ID, id)
					}
				}
			}
		}
		equal(t, ids, []string{"job_change", "new_title", "headcount_growth", "new_funding", "tech_change", "in_the_news", "social_mentions", "topic_intent"})
	})
	t.Run("signal presets > the news preset fills in the company column", func(t *testing.T) {
		i := slices.IndexFunc(SignalPresets, func(p SignalPreset) bool { return p.ID == "in_the_news" })
		news := SignalPresets[i]
		if news.Kind != "ai" || !strings.Contains(news.Prompt("Company", "Domain", ""), "{{Company}} ({{Domain}})") {
			t.Fatal(news.Prompt("Company", "Domain", ""))
		}
	})
	t.Run("signal presets > social mentions search what people post about the company, daily", func(t *testing.T) {
		social := SignalPresets[slices.IndexFunc(SignalPresets, func(p SignalPreset) bool { return p.ID == "social_mentions" })]
		start := time.Now()
		prompt := social.Prompt("Company", "Domain", "")
		testutil.Within(t, "building the prompt", time.Since(start), time.Millisecond)
		equal(t, social.Refresh, "daily")
		for _, want := range []string{"{{Company}} ({{Domain}})", "LinkedIn", "X", "Reddit", "Hacker News", "reply exactly: Not found"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%q lacks %q", prompt, want)
			}
		}
	})
	t.Run("signal presets > topic intent asks for a topic and watches the company for it, weekly", func(t *testing.T) {
		intent := SignalPresets[slices.IndexFunc(SignalPresets, func(p SignalPreset) bool { return p.ID == "topic_intent" })]
		equal(t, intent.Topic, &PresetTopic{Label: "Topic", Placeholder: "data warehouse migration"})
		start := time.Now()
		prompt := intent.Prompt("Company", "", " SOC 2 compliance ")
		testutil.Within(t, "building the prompt", time.Since(start), time.Millisecond)
		equal(t, intent.Refresh, "weekly")
		for _, want := range []string{"{{Company}} is working on SOC 2 compliance", "reply exactly: Not found"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("%q lacks %q", prompt, want)
			}
		}
		if !strings.Contains(intent.Prompt("Company", "", ""), "[the topic]") {
			t.Fatal("no topic yet: the prompt says so")
		}
	})
}
