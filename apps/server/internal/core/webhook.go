package core

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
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

func flatten(n *JNode, prefix string, depth int, out *Fields) error {
	for i, k := range n.Keys {
		key := k
		if prefix != "" {
			key = prefix + "." + k
		}
		v := n.Vals[i]
		if v.Kind == 'o' && depth < maxDepth {
			if err := flatten(v, key, depth+1, out); err != nil {
				return err
			}
			continue
		}
		if r := []rune(key); len(r) > maxKey {
			return fmt.Errorf("field name too long (max %d characters): %s…", maxKey, string(r[:40]))
		}
		out.Set(key, v.Text())
	}
	return nil
}

// WebhookRows turns an inbound webhook's JSON into rows. It accepts one object, an array of
// objects, or {"rows": [...]}. Nested objects become dotted names (company.name) up to three
// levels; arrays and anything deeper are kept as JSON text.
func WebhookRows(body []byte) ([]Fields, error) {
	root, err := ParseJSON(body)
	if err != nil {
		return nil, err
	}
	return WebhookRowsFrom(root)
}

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
	for i, item := range list {
		if item.Kind != 'o' {
			return nil, fmt.Errorf("row %d is not a JSON object", i+1)
		}
		rows[i] = Fields{Values: make(map[string]string, len(item.Keys))}
		if err := flatten(item, "", 1, &rows[i]); err != nil {
			return nil, err
		}
	}
	return rows, nil
}
