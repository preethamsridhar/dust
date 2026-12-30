package server

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// The JSON a column config arrives as, decoded with encoding/json: strings, float64s, bools,
// []any and map[string]any.

func signalOf(v any) (*core.SignalRule, error) {
	if v == nil || v == "" {
		return nil, nil
	}
	r, _ := v.(map[string]any)
	when := ""
	ids := []string{}
	for _, w := range core.SignalWhen {
		ids = append(ids, w.ID)
		if r != nil && r["when"] == w.ID {
			when = w.ID
		}
	}
	if when == "" {
		return nil, fmt.Errorf(`signal: "when" must be one of: %s`, strings.Join(ids, ", "))
	}
	rule := &core.SignalRule{When: when}
	if ch, ok := r["champions"]; ok && ch != nil {
		m, isMap := ch.(map[string]any)
		if !isMap {
			return nil, errors.New("signal: champions must be an object, e.g. {} for the same table")
		}
		rule.Champions = &core.ChampionRule{}
		if t, ok := m["table"]; ok && t != nil {
			id, isText := t.(string)
			if !isText || len(id) > 100 {
				return nil, errors.New("signal: champions.table must be a table id")
			}
			rule.Champions.Table = id
		}
	}
	if pct, ok := r["minChangePct"]; ok && pct != nil {
		n, isNum := pct.(float64)
		if !isNum || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > 10_000 {
			return nil, errors.New("signal: minChangePct must be a number from 0 to 10000")
		}
		if when != "changed" && n > 0 {
			rule.MinChangePct = &n
		}
	} else if ok {
		return nil, errors.New("signal: minChangePct must be a number from 0 to 10000")
	}
	return rule, nil
}

// MaxBudget is the largest credit budget a column takes.
const MaxBudget = 1_000_000

func budgetOf(v any) (*float64, error) {
	if v == nil {
		return nil, nil
	}
	n, ok := v.(float64)
	if !ok || n <= 0 || n > MaxBudget {
		return nil, errors.New("budget must be a number of credits above 0, up to 1,000,000")
	}
	return &n, nil
}

func refreshOf(v any) (string, error) {
	if v == nil || v == "" || v == "never" {
		return "", nil
	}
	ids := []string{}
	for _, r := range core.RefreshEvery {
		if r.ID == v {
			return r.ID, nil
		}
		ids = append(ids, r.ID)
	}
	return "", fmt.Errorf("refresh must be one of: %s", strings.Join(ids, ", "))
}

var (
	headerName  = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	httpURL     = regexp.MustCompile(`(?i)^https?://[^\s/{}]`)
	extractPath = regexp.MustCompile(`^(\$\.?)?([A-Za-z0-9_-]+|\[\d+\])(\[\d+\])*(\.[A-Za-z0-9_-]+(\[\d+\])*)*$`)
	lineBreak   = regexp.MustCompile(`[\r\n]`)
)

// jsString is String(v) as JavaScript writes it, for the few fields read that way.
func jsString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return core.JSNumber(fmt.Sprint(x))
	}
	return fmt.Sprint(v)
}

// ValidateColumnConfig checks a column config from the browser and fills in defaults.
// self is the id of the column being changed, if it exists already.
func ValidateColumnConfig(raw any, columns []core.Column, self ...string) (core.ColumnConfig, error) {
	c, ok := raw.(map[string]any)
	if !ok {
		return core.ColumnConfig{}, errors.New("config is required")
	}
	ids := map[string]bool{}
	for _, col := range columns {
		ids[col.ID] = true
	}
	colRef := func(v any, what string) (string, error) {
		s, ok := v.(string)
		if !ok || !ids[s] {
			return "", fmt.Errorf("%s: pick a column", what)
		}
		return s, nil
	}
	str := func(k string) (string, bool) { s, ok := c[k].(string); return s, ok }
	autoRun := c["autoRun"] == true
	schedule := func(cfg core.ColumnConfig) (core.ColumnConfig, error) {
		var err error
		if cfg.Refresh, err = refreshOf(c["refresh"]); err != nil {
			return core.ColumnConfig{}, err
		}
		if cfg.Signal, err = signalOf(c["signal"]); err != nil {
			return core.ColumnConfig{}, err
		}
		if cfg.Signal != nil && cfg.Signal.Champions != nil && (cfg.Type != "enrich" || cfg.Recipe != "person_profile" || cfg.Output != "company_name") {
			return core.ColumnConfig{}, errors.New("signal: champion tracking needs a job-change column (Enrich person, company name)")
		}
		if cfg.Budget, err = budgetOf(c["budget"]); err != nil {
			return core.ColumnConfig{}, err
		}
		selfID := ""
		if len(self) > 0 {
			selfID = self[0]
		}
		if cfg.When, err = conditionOf(c["when"], ids, selfID); err != nil {
			return core.ColumnConfig{}, err
		}
		return cfg, nil
	}

	switch c["type"] {
	case "text":
		return core.ColumnConfig{Type: "text"}, nil

	case "formula":
		op, _ := str("op")
		switch op {
		case "template":
			t, ok := str("template")
			if !ok || strings.TrimSpace(t) == "" {
				return core.ColumnConfig{}, errors.New("template is empty")
			}
			return core.ColumnConfig{Type: "formula", Op: op, Template: t}, nil
		case "score":
			selfID := ""
			if len(self) > 0 {
				selfID = self[0]
			}
			rules, err := scoreOf(c["rules"], ids, selfID)
			if err != nil {
				return core.ColumnConfig{}, err
			}
			return core.ColumnConfig{Type: "formula", Op: op, ScoreRules: rules}, nil
		case "domain", "first_name", "last_name", "lower", "trim":
			src, err := colRef(c["source"], "source")
			if err != nil {
				return core.ColumnConfig{}, err
			}
			return core.ColumnConfig{Type: "formula", Op: op, Source: src}, nil
		}
		return core.ColumnConfig{}, errors.New("unknown formula")

	case "enrich":
		id, _ := str("recipe")
		recipe, ok := core.Recipes[id]
		if !ok {
			return core.ColumnConfig{}, errors.New("unknown enrichment")
		}
		output, _ := str("output")
		known := false
		for _, o := range recipe.Outputs {
			known = known || o.Name == output
		}
		if !known {
			return core.ColumnConfig{}, errors.New("unknown output for this enrichment")
		}
		inputsRaw, _ := c["inputs"].(map[string]any)
		inputs := map[string]string{}
		for _, spec := range recipe.Inputs {
			v := inputsRaw[spec.Name]
			if v == nil || v == "" {
				if spec.Required {
					return core.ColumnConfig{}, fmt.Errorf("%s: pick a column", spec.Label)
				}
				continue
			}
			ref, err := colRef(v, spec.Label)
			if err != nil {
				return core.ColumnConfig{}, err
			}
			inputs[spec.Name] = ref
		}
		var order []string
		if list, ok := c["providers"].([]any); ok {
			for _, p := range list {
				if s, ok := p.(string); ok {
					order = append(order, s)
				}
			}
		}
		if len(order) == 0 {
			order = recipe.DefaultProviders
		}
		providers := []string{}
		seen := map[string]bool{}
		for _, p := range order {
			prov, ok := core.Providers[p]
			if !ok || !prov.Info().Supports(recipe.ID) {
				return core.ColumnConfig{}, fmt.Errorf(`%s can't do "%s"`, p, recipe.Label)
			}
			if !seen[p] {
				seen[p] = true
				providers = append(providers, p)
			}
		}
		cfg := core.ColumnConfig{Type: "enrich", Recipe: recipe.ID, Output: output, Inputs: inputs, Providers: providers, AutoRun: autoRun}
		if min, ok := c["minConfidence"].(float64); ok && min >= 0 && min <= 100 {
			cfg.MinConfidence = &min
		}
		return schedule(cfg)

	case "ai":
		prompt, ok := str("prompt")
		if !ok || strings.TrimSpace(prompt) == "" {
			return core.ColumnConfig{}, errors.New("prompt is empty")
		}
		if utf16Len(prompt) > 8000 {
			return core.ColumnConfig{}, errors.New("prompt is too long")
		}
		cfg := core.ColumnConfig{Type: "ai", Prompt: prompt, WebSearch: truthy(c["webSearch"]), AutoRun: autoRun}
		if e, _ := str("effort"); e == "low" || e == "medium" || e == "high" {
			cfg.Effort = e
		}
		if m, _ := str("model"); strings.TrimSpace(m) != "" {
			cfg.Model = strings.TrimSpace(m)
		}
		if v, set := c["reasoning"]; set && v != nil {
			b, ok := v.(bool)
			if !ok {
				return core.ColumnConfig{}, errors.New("reasoning must be true or false")
			}
			cfg.NoReasoning = !b
		}
		if v, set := c["memory"]; set && v != nil {
			b, ok := v.(bool)
			if !ok {
				return core.ColumnConfig{}, errors.New("memory must be true or false")
			}
			cfg.Memory = b
		}
		if v, set := c["approve"]; set && v != nil {
			b, ok := v.(bool)
			if !ok {
				return core.ColumnConfig{}, errors.New("approve must be true or false")
			}
			cfg.Approve = b
		}
		return schedule(cfg)

	case "http":
		m := "GET"
		if c["method"] != nil {
			m = strings.ToUpper(jsString(c["method"]))
		}
		method := ""
		for _, h := range core.HTTPMethods {
			if h == m {
				method = h
			}
		}
		if method == "" {
			return core.ColumnConfig{}, fmt.Errorf("method must be one of %s", strings.Join(core.HTTPMethods, ", "))
		}
		u, _ := str("url")
		u = strings.TrimSpace(u)
		if !httpURL.MatchString(u) {
			return core.ColumnConfig{}, errors.New("URL must start with http:// or https:// and a host")
		}
		if utf16Len(u) > 4000 {
			return core.ColumnConfig{}, errors.New("URL is too long")
		}
		rawHeaders, _ := c["headers"].([]any)
		if len(rawHeaders) > 20 {
			return core.ColumnConfig{}, errors.New("at most 20 headers")
		}
		headers := []core.HTTPHeader{}
		for _, h := range rawHeaders {
			hm, _ := h.(map[string]any)
			name := strings.TrimSpace(jsString(hm["name"]))
			value := jsString(hm["value"])
			if name == "" && value == "" {
				continue
			}
			if !headerName.MatchString(name) {
				return core.ColumnConfig{}, fmt.Errorf(`invalid header name: "%s"`, name)
			}
			if utf16Len(value) > 4000 || lineBreak.MatchString(value) {
				return core.ColumnConfig{}, fmt.Errorf("header %s: value is too long or has line breaks", name)
			}
			headers = append(headers, core.HTTPHeader{Name: name, Value: value})
		}
		cfg := core.ColumnConfig{Type: "http", Method: method, URL: u, Headers: headers, AutoRun: autoRun}
		if b, ok := str("body"); ok && strings.TrimSpace(b) != "" && method != "GET" && method != "DELETE" {
			if utf16Len(b) > 20_000 {
				return core.ColumnConfig{}, errors.New("body is too long")
			}
			cfg.Body = &b
		}
		extract, _ := str("extract")
		extract = strings.TrimSpace(extract)
		if extract != "" && !extractPath.MatchString(extract) {
			return core.ColumnConfig{}, errors.New("extract path should look like data.company.name or items[0].id")
		}
		cfg.Extract = extract
		names := map[string]bool{}
		for _, col := range columns {
			names[strings.ToLower(col.Name)] = true
		}
		refs, _ := core.HTTPRefs(cfg)
		for _, ref := range refs {
			if !names[strings.ToLower(ref)] {
				return core.ColumnConfig{}, fmt.Errorf(`no column named "%s"`, ref)
			}
		}
		return schedule(cfg)

	case "lookup":
		// The other table's side is checked by checkLookup, which can read it.
		cfg := core.ColumnConfig{Type: "lookup", AutoRun: autoRun}
		cfg.LookupTable, _ = str("table")
		if cfg.LookupTable == "" {
			return core.ColumnConfig{}, errors.New("pick a table to look up in")
		}
		key, ok := str("key")
		if !ok || !ids[key] {
			return core.ColumnConfig{}, errors.New("key: pick a column of this table")
		}
		cfg.LookupKey = key
		cfg.LookupMatch, _ = str("match")
		cfg.LookupReturn, _ = str("return")
		switch out, _ := str("output"); out {
		case "", "first":
			cfg.Output = "first"
		case "all", "count":
			cfg.Output = out
		default:
			return core.ColumnConfig{}, errors.New("output must be first, all or count")
		}
		if cfg.Output == "count" {
			cfg.LookupReturn = ""
		}
		return schedule(cfg)
	}
	return core.ColumnConfig{}, errors.New("unknown column type")
}

// truthy is JavaScript's Boolean(v) for JSON values.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0 && !math.IsNaN(x)
	}
	return true
}

// utf16Len is a string's JavaScript length.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// conditionOf checks a run condition: {match: all|any, rules: [{columnId, op, value}]}.
func conditionOf(v any, ids map[string]bool, self string) (*core.RunCondition, error) {
	if v == nil {
		return nil, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("the run condition must be an object")
	}
	cond := &core.RunCondition{Match: "all"}
	switch m["match"] {
	case nil, "all":
	case "any":
		cond.Match = "any"
	default:
		return nil, errors.New("the run condition must match all or any of its rules")
	}
	list, _ := m["rules"].([]any)
	if len(list) == 0 {
		return nil, errors.New("a run condition needs at least one rule")
	}
	if len(list) > core.MaxCondRules {
		return nil, fmt.Errorf("a run condition has %d rules at most", core.MaxCondRules)
	}
	for _, item := range list {
		rule, err := ruleOf(item, ids, self, condWords)
		if err != nil {
			return nil, err
		}
		cond.Rules = append(cond.Rules, rule)
	}
	return cond, nil
}

// ruleWords are how errors name a rule's parts, for run conditions and lead scores.
type ruleWords struct{ notObject, self, column, test string }

var condWords = ruleWords{
	notObject: "each rule of a run condition must be an object",
	self:      "a run condition can't use the column's own value: use Run → empty rows for that",
	column:    "a run condition's rule: pick a column",
	test:      "unknown run condition test",
}

var scoreWords = ruleWords{
	notObject: "each rule of a lead score must be an object",
	self:      "a score can't use its own value",
	column:    "a score rule: pick a column",
	test:      "unknown score rule test",
}

// ruleOf reads one {columnId, op, value} rule.
func ruleOf(item any, ids map[string]bool, self string, w ruleWords) (core.CondRule, error) {
	r, ok := item.(map[string]any)
	if !ok {
		return core.CondRule{}, errors.New(w.notObject)
	}
	col, _ := r["columnId"].(string)
	if self != "" && col == self {
		return core.CondRule{}, errors.New(w.self)
	}
	if !ids[col] {
		return core.CondRule{}, errors.New(w.column)
	}
	op, _ := r["op"].(string)
	needsValue, known := core.CondOps[op]
	if !known {
		return core.CondRule{}, fmt.Errorf("%s: %v", w.test, r["op"])
	}
	rule := core.CondRule{ColumnID: col, Op: op}
	if needsValue {
		s, ok := r["value"].(string)
		if !ok {
			if n, isNum := r["value"].(float64); isNum {
				s, ok = strconv.FormatFloat(n, 'f', -1, 64), true
			}
		}
		s = strings.TrimSpace(s)
		if !ok || s == "" {
			return core.CondRule{}, fmt.Errorf("%s needs a value", op)
		}
		if len(s) > 500 {
			return core.CondRule{}, errors.New("a rule's value is too long (500 characters at most)")
		}
		if op == "greater_than" || op == "less_than" {
			if _, ok := core.CondNumber(s); !ok {
				return core.CondRule{}, fmt.Errorf("%s needs a number, not %q", op, s)
			}
		}
		rule.Value = s
	}
	return rule, nil
}

// scoreOf reads a lead score's rules: each a rule with points.
func scoreOf(v any, ids map[string]bool, self string) ([]core.ScoreRule, error) {
	list, _ := v.([]any)
	if len(list) == 0 {
		return nil, errors.New("a lead score needs at least one rule")
	}
	if len(list) > core.MaxScoreRules {
		return nil, fmt.Errorf("a lead score has %d rules at most", core.MaxScoreRules)
	}
	out := make([]core.ScoreRule, 0, len(list))
	for _, item := range list {
		rule, err := ruleOf(item, ids, self, scoreWords)
		if err != nil {
			return nil, err
		}
		points, ok := item.(map[string]any)["points"].(float64)
		if !ok || points == 0 || math.IsNaN(points) {
			return nil, errors.New("each rule needs points: a number other than 0")
		}
		if math.Abs(points) > core.MaxScorePoints {
			return nil, errors.New("points are between -10,000 and 10,000")
		}
		if cents := points * 100; math.Abs(cents-math.Round(cents)) > 1e-6 {
			return nil, errors.New("points have 2 decimals at most, like 2.5 or -0.25")
		}
		out = append(out, core.ScoreRule{CondRule: rule, Points: points})
	}
	return out, nil
}
