package core

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// WebhookMaxRows is the most rows one webhook request may carry.
const WebhookMaxRows = 1000

const (
	maxKey   = 100
	maxDepth = 3
)

// Fields is one incoming row: field names in the order they arrived, and their text values.
type Fields struct {
	Keys   []string
	Values map[string]string
}

// NewFields builds a row from key, value pairs.
func NewFields(kv ...string) Fields {
	f := Fields{Values: map[string]string{}}
	for i := 0; i+1 < len(kv); i += 2 {
		f.Set(kv[i], kv[i+1])
	}
	return f
}

// Set adds or replaces a field, keeping the order of first appearance.
func (f *Fields) Set(k, v string) {
	if f.Values == nil {
		f.Values = map[string]string{}
	}
	if _, ok := f.Values[k]; !ok {
		f.Keys = append(f.Keys, k)
	}
	f.Values[k] = v
}

// JSNumber formats a JSON number like JavaScript's String(n): 51, 87.5, 1e+21.
func JSNumber(s string) string {
	f, err := strconv.ParseFloat(s, 64)
	if math.IsInf(f, 0) {
		if f > 0 {
			return "Infinity"
		}
		return "-Infinity"
	}
	if err != nil {
		return s
	}
	if a := math.Abs(f); a >= 1e21 || (a != 0 && a < 1e-6) {
		out := strconv.FormatFloat(f, 'g', -1, 64)
		return strings.Replace(strings.Replace(out, "e+0", "e+", 1), "e-0", "e-", 1)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// dotted remembers each "parent.child" name, so rows with the same shape build it once.
type dotted map[[2]string]string

func (d dotted) join(prefix, k string) string {
	if prefix == "" {
		return k
	}
	if s, ok := d[[2]string{prefix, k}]; ok {
		return s
	}
	s := prefix + "." + k
	d[[2]string{prefix, k}] = s
	return s
}

func flatten(n *JNode, prefix string, depth int, out *Fields, names dotted) error {
	for i, k := range n.Keys {
		key := names.join(prefix, k)
		v := n.Vals[i]
		if v.Kind == 'o' && depth < maxDepth {
			if err := flatten(v, key, depth+1, out, names); err != nil {
				return err
			}
			continue
		}
		if utf8.RuneCountInString(key) > maxKey {
			return fmt.Errorf("field name too long (max %d characters): %s…", maxKey, string([]rune(key)[:40]))
		}
		out.Set(key, v.Text())
	}
	return nil
}

// WebhookRows turns an inbound webhook's JSON into rows. It accepts one object, an array of
// objects, or {"rows": [...]}. Nested objects become dotted names (company.name) up to three
// levels; arrays and anything deeper are kept as JSON text.
// It reads rows straight from the bytes, without building a tree (see webhookfast.go); syntax errors
// are *JSONError.
func WebhookRows(body []byte) ([]Fields, error) { return webhookRowsDirect(body) }

// WebhookRowsFrom is WebhookRows for an already parsed body.
func WebhookRowsFrom(root *JNode) ([]Fields, error) {
	var list []*JNode
	switch {
	case root.Kind == 'a':
		list = root.Vals
	case root.Kind == 'o' && root.Get("rows") != nil && root.Get("rows").Kind == 'a':
		list = root.Get("rows").Vals
	case root.Kind == 'o':
		list = []*JNode{root}
	default:
		return nil, errors.New(`send a JSON object, an array of objects, or { "rows": [...] }`)
	}
	if len(list) == 0 {
		return nil, errors.New("no rows in the request")
	}
	if len(list) > WebhookMaxRows {
		return nil, errors.New("too many rows in one request (max 1,000)")
	}
	rows := make([]Fields, len(list))
	names := dotted{}
	for i, item := range list {
		if item.Kind != 'o' {
			return nil, fmt.Errorf("row %d is not a JSON object", i+1)
		}
		rows[i] = Fields{Values: make(map[string]string, len(item.Keys)), Keys: make([]string, 0, len(item.Keys))}
		if err := flatten(item, "", 1, &rows[i], names); err != nil {
			return nil, err
		}
	}
	return rows, nil
}
