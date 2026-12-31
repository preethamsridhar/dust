package core

import "strings"

// SignalPreset is a ready-made signal: a scheduled column plus the rule that makes a change worth
// an alert. Kind "enrich" uses Recipe, Output and Providers; kind "ai" uses WebSearch and Prompt.
type SignalPreset struct {
	ID          string
	Kind        string
	Label       string
	Description string
	// Name is the suggested column name.
	Name      string
	Refresh   string
	Signal    SignalRule
	Recipe    string
	Output    string
	Providers []string
	WebSearch bool
	// Topic, when set, is a value the preset needs from the user (the topic to watch).
	Topic  *PresetTopic
	Prompt func(company, domain, topic string) string
}

// PresetTopic is what a preset asks the user for.
type PresetTopic struct {
	Label       string `json:"label"`
	Placeholder string `json:"placeholder"`
}

func inDomain(domain string) string {
	if domain == "" {
		return ""
	}
	return " ({{" + domain + "}})"
}

// SignalPresets are the ready-made signals, in the order the app shows them.
var SignalPresets = []SignalPreset{
	{ID: "job_change", Kind: "enrich", Label: "Job change",
		Description: "Weekly check of each person's current company. Fires when they move. Best with a LinkedIn URL column.",
		Name:        "Current company", Recipe: "person_profile", Output: "company_name", Providers: []string{"apollo", "pdl"},
		Refresh: "weekly", Signal: SignalRule{When: "changed"}},
	{ID: "new_title", Kind: "enrich", Label: "New title or promotion",
		Description: "Weekly check of each person's job title. Fires when it changes.",
		Name:        "Current title", Recipe: "person_profile", Output: "title", Providers: []string{"apollo", "pdl"},
		Refresh: "weekly", Signal: SignalRule{When: "changed"}},
	{ID: "headcount_growth", Kind: "enrich", Label: "Headcount growth",
		Description: "Weekly employee count. Fires when a company grows by 10% or more.",
		Name:        "Employees", Recipe: "company_profile", Output: "employee_count", Providers: []string{"apollo", "pdl"},
		Refresh: "weekly", Signal: SignalRule{When: "increased", MinChangePct: fp64(10)}},
	{ID: "new_funding", Kind: "enrich", Label: "New funding round",
		Description: "Weekly check of the latest funding date. Fires when a new round shows up.",
		Name:        "Latest funding", Recipe: "company_profile", Output: "latest_funding_date", Providers: []string{"apollo"},
		Refresh: "weekly", Signal: SignalRule{When: "changed"}},
	{ID: "tech_change", Kind: "enrich", Label: "Tech stack change",
		Description: "Weekly scan of the company homepage. Fires when tools are added or removed. Free.",
		Name:        "Tech stack", Recipe: "tech_stack", Output: "technologies", Providers: []string{"website"},
		Refresh: "weekly", Signal: SignalRule{When: "changed"}},
	{ID: "in_the_news", Kind: "ai", Label: "In the news",
		Description: "Daily web search with Claude for news from the last week. Fires when there's a new story.",
		Name:        "Latest news", WebSearch: true, Refresh: "daily", Signal: SignalRule{When: "changed"},
		Prompt: func(company, domain, _ string) string {
			d := inDomain(domain)
			return "Find the most important news about the company {{" + company + "}}" + d + " published in the last 7 days: " +
				"funding, launches, acquisitions, leadership changes or layoffs. Reply with one line: the headline, then \" — \" and the source URL. " +
				"If there is no news from the last 7 days, reply exactly: Not found"
		}},
	{ID: "social_mentions", Kind: "ai", Label: "Social mentions",
		Description: "Daily web search with Claude for posts about the company on LinkedIn, X, Reddit and forums. Fires on a new one.",
		Name:        "Social mentions", WebSearch: true, Refresh: "daily", Signal: SignalRule{When: "changed"},
		Prompt: func(company, domain, _ string) string {
			return "Search LinkedIn, X (Twitter), Reddit, Hacker News and industry forums for posts or discussions from the last 7 days about the company {{" + company + "}}" + inDomain(domain) + ": " +
				"people asking about it, recommending or complaining about it, or its own team announcing something. " +
				"Reply with one line: a short summary of the most notable post, then \" — \" and its URL. " +
				"If there is nothing from the last 7 days, reply exactly: Not found"
		}},
	{ID: "topic_intent", Kind: "ai", Label: "Topic intent",
		Description: "Weekly web search with Claude for signs the company is working on a topic you name: job posts, blogs, talks. Fires on a new sign.",
		Name:        "Topic intent", WebSearch: true, Refresh: "weekly", Signal: SignalRule{When: "changed"},
		Topic: &PresetTopic{Label: "Topic", Placeholder: "data warehouse migration"},
		Prompt: func(company, domain, topic string) string {
			if topic = strings.TrimSpace(topic); topic == "" {
				topic = "[the topic]"
			}
			return "Look for signs from the last 30 days that {{" + company + "}}" + inDomain(domain) + " is working on " + topic + ": " +
				"job posts that mention it, blog posts, talks, case studies, announcements, or its leaders posting about it. " +
				"Reply with one line: the strongest sign, then \" — \" and the source URL. " +
				"If there is no such sign from the last 30 days, reply exactly: Not found"
		}},
}
