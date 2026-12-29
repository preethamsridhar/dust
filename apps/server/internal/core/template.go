package core

import (
	"regexp"
	"strings"
)

// RowValuesByName returns a row's values keyed by column name, for {{Column name}} placeholders.
func RowValuesByName(columns []Column, row Row) map[string]string {
	out := make(map[string]string, len(columns))
	for _, col := range columns {
		c := row.Cells[col.ID]
		out[col.Name] = c.Str()
	}
	return out
}

var placeholder = regexp.MustCompile(`\{\{\s*([^{}]+?)\s*\}\}`)

// TemplateRefs lists the column names a template refers to, in order, without duplicates.
func TemplateRefs(template string) []string {
	seen := map[string]bool{}
	refs := []string{}
	for _, m := range placeholder.FindAllStringSubmatch(template, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			refs = append(refs, m[1])
		}
	}
	return refs
}

// RenderTemplate fills {{Column}} placeholders, matching names case-insensitively;
// unknown names become empty.
func RenderTemplate(template string, values map[string]string) string {
	lower := make(map[string]string, len(values))
	for k, v := range values {
		lower[strings.ToLower(k)] = v
	}
	return placeholder.ReplaceAllStringFunc(template, func(m string) string {
		name := placeholder.FindStringSubmatch(m)[1]
		return lower[strings.ToLower(name)]
	})
}

var (
	scheme     = regexp.MustCompile(`^[a-z][a-z0-9+.-]*://`)
	hostCut    = regexp.MustCompile(`[/?#:]`)
	domainLike = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)
)

// ExtractDomain returns the domain of a URL, an email address or a bare domain; "" when none.
func ExtractDomain(input string) string {
	s := strings.ToLower(strings.TrimSpace(input))
	if s == "" {
		return ""
	}
	if at := strings.LastIndex(s, "@"); at >= 0 {
		s = s[at+1:]
	}
	s = scheme.ReplaceAllString(s, "")
	if loc := hostCut.FindStringIndex(s); loc != nil {
		s = s[:loc[0]]
	}
	s = strings.TrimPrefix(s, "www.")
	s = strings.TrimSuffix(s, ".")
	if domainLike.MatchString(s) {
		return s
	}
	return ""
}

func splitName(full string) (string, string) {
	parts := strings.Fields(full)
	switch len(parts) {
	case 0:
		return "", ""
	case 1:
		return parts[0], ""
	}
	return parts[0], parts[len(parts)-1]
}

// EvaluateFormula computes a formula column's value for one row.
func EvaluateFormula(cfg ColumnConfig, columns []Column, row Row) string {
	if cfg.Op == "template" {
		return strings.TrimSpace(RenderTemplate(cfg.Template, RowValuesByName(columns, row)))
	}
	src := ""
	if cfg.Source != "" {
		c := row.Cells[cfg.Source]
		src = c.Str()
	}
	switch cfg.Op {
	case "domain":
		return ExtractDomain(src)
	case "first_name":
		f, _ := splitName(src)
		return f
	case "last_name":
		_, l := splitName(src)
		return l
	case "lower":
		return strings.ToLower(src)
	case "trim":
		return strings.TrimSpace(src)
	}
	return ""
}
