package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// JNode is a parsed JSON value that keeps object members in their original order
// (JavaScript does; Go maps don't, and new columns are created in field order).
type JNode struct {
	Kind byte // 'o' object, 'a' array, 's' string, 'n' number, 't' true, 'f' false, 'z' null
	Keys []string
	Vals []*JNode // object members (with Keys) or array items
	Str  string   // string value
	Raw  []byte   // the value's JSON text
}

// ParseJSON parses one JSON value, keeping object member order.
func ParseJSON(b []byte) (*JNode, error) {
	p := jparser{b: b}
	p.ws()
	n, err := p.value(0)
	if err != nil {
		return nil, err
	}
	p.ws()
	if p.i != len(p.b) {
		return nil, p.fail("unexpected data after the JSON value")
	}
	return n, nil
}

// Get returns an object member by name (the last one, as JavaScript does), or nil.
func (n *JNode) Get(key string) *JNode {
	if n == nil || n.Kind != 'o' {
		return nil
	}
	var out *JNode
	for i, k := range n.Keys {
		if k == key {
			out = n.Vals[i]
		}
	}
	return out
}

// Text is the value as text, like JavaScript's String(): null is empty, arrays and objects are JSON.
func (n *JNode) Text() string {
	switch n.Kind {
	case 'z':
		return ""
	case 's':
		return n.Str
	case 'n':
		return JSNumber(string(n.Raw))
	case 't':
		return "true"
	case 'f':
		return "false"
	}
	var b bytes.Buffer
	if json.Compact(&b, n.Raw) != nil {
		return string(n.Raw)
	}
	return b.String()
}

type jparser struct {
	b []byte
	i int
}

const maxJSONDepth = 512

func (p *jparser) fail(msg string) error {
	return fmt.Errorf("invalid JSON at position %d: %s", p.i, msg)
}

func (p *jparser) ws() {
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case ' ', '\t', '\r', '\n':
			p.i++
		default:
			return
		}
	}
}

func (p *jparser) value(depth int) (*JNode, error) {
	if depth > maxJSONDepth {
		return nil, p.fail("nested too deeply")
	}
	if p.i >= len(p.b) {
		return nil, p.fail("unexpected end")
	}
	start := p.i
	switch c := p.b[p.i]; {
	case c == '{':
		p.i++
		n := &JNode{Kind: 'o'}
		p.ws()
		if p.i < len(p.b) && p.b[p.i] == '}' {
			p.i++
			n.Raw = p.b[start:p.i]
			return n, nil
		}
		for {
			p.ws()
			if p.i >= len(p.b) || p.b[p.i] != '"' {
				return nil, p.fail("expected a field name")
			}
			k, err := p.str()
			if err != nil {
				return nil, err
			}
			p.ws()
			if p.i >= len(p.b) || p.b[p.i] != ':' {
				return nil, p.fail("expected ':'")
			}
			p.i++
			p.ws()
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			n.Keys = append(n.Keys, k)
			n.Vals = append(n.Vals, v)
			p.ws()
			if p.i < len(p.b) && p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.b) && p.b[p.i] == '}' {
				p.i++
				n.Raw = p.b[start:p.i]
				return n, nil
			}
			return nil, p.fail("expected ',' or '}'")
		}
	case c == '[':
		p.i++
		n := &JNode{Kind: 'a'}
		p.ws()
		if p.i < len(p.b) && p.b[p.i] == ']' {
			p.i++
			n.Raw = p.b[start:p.i]
			return n, nil
		}
		for {
			p.ws()
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			n.Vals = append(n.Vals, v)
			p.ws()
			if p.i < len(p.b) && p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.b) && p.b[p.i] == ']' {
				p.i++
				n.Raw = p.b[start:p.i]
				return n, nil
			}
			return nil, p.fail("expected ',' or ']'")
		}
	case c == '"':
		s, err := p.str()
		if err != nil {
			return nil, err
		}
		return &JNode{Kind: 's', Str: s, Raw: p.b[start:p.i]}, nil
	case c == 't' || c == 'f' || c == 'n':
		for _, lit := range []string{"true", "false", "null"} {
			if bytes.HasPrefix(p.b[p.i:], []byte(lit)) {
				p.i += len(lit)
				kind := lit[0]
				if kind == 'n' {
					kind = 'z'
				}
				return &JNode{Kind: kind, Raw: p.b[start:p.i]}, nil
			}
		}
		return nil, p.fail("unexpected word")
	case c == '-' || (c >= '0' && c <= '9'):
		if !p.number() {
			return nil, p.fail("bad number")
		}
		return &JNode{Kind: 'n', Raw: p.b[start:p.i]}, nil
	}
	return nil, p.fail("unexpected character")
}

// str reads a JSON string starting at the opening quote.
func (p *jparser) str() (string, error) {
	start := p.i
	p.i++
	escaped := false
	for p.i < len(p.b) {
		switch p.b[p.i] {
		case '\\':
			escaped = true
			p.i += 2
			continue
		case '"':
			p.i++
			if !escaped {
				return string(p.b[start+1 : p.i-1]), nil
			}
			var s string
			if err := json.Unmarshal(p.b[start:p.i], &s); err != nil {
				return "", p.fail("bad string")
			}
			return s, nil
		}
		if p.b[p.i] < 0x20 {
			return "", p.fail("control character in a string")
		}
		p.i++
	}
	return "", errors.New("invalid JSON: unterminated string")
}

// number reads -?(0|[1-9][0-9]*)(.[0-9]+)?([eE][+-]?[0-9]+)?, the JSON number grammar.
func (p *jparser) number() bool {
	digits := func() int {
		n := 0
		for p.i < len(p.b) && p.b[p.i] >= '0' && p.b[p.i] <= '9' {
			p.i++
			n++
		}
		return n
	}
	if p.b[p.i] == '-' {
		p.i++
	}
	if p.i < len(p.b) && p.b[p.i] == '0' {
		p.i++
	} else if digits() == 0 {
		return false
	}
	if p.i < len(p.b) && p.b[p.i] == '.' {
		p.i++
		if digits() == 0 {
			return false
		}
	}
	if p.i < len(p.b) && (p.b[p.i] == 'e' || p.b[p.i] == 'E') {
		p.i++
		if p.i < len(p.b) && (p.b[p.i] == '+' || p.b[p.i] == '-') {
			p.i++
		}
		if digits() == 0 {
			return false
		}
	}
	return true
}
