package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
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
	// One string copy of the body: keys and plain strings are substrings of it, with no copy each.
	p := jparser{b: b, s: string(b)}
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
	s string
	i int
	// Nodes and member slices come from blocks, not one allocation each.
	nodes []JNode
	keys  []string
	vals  []*JNode
	// Members of the objects and arrays being read, nested ones on top.
	kstack []string
	vstack []*JNode
}

const jblock = 256

func (p *jparser) node(kind byte) *JNode {
	if len(p.nodes) == 0 {
		p.nodes = make([]JNode, jblock)
	}
	n := &p.nodes[0]
	p.nodes = p.nodes[1:]
	n.Kind = kind
	return n
}

// members moves the top n members off the stacks into exactly sized slices.
func (p *jparser) members(n int, withKeys bool) ([]string, []*JNode) {
	if n == 0 {
		return nil, nil
	}
	if len(p.vals) < n {
		p.vals = make([]*JNode, max(jblock*4, n))
	}
	vals := p.vals[:n:n]
	p.vals = p.vals[n:]
	copy(vals, p.vstack[len(p.vstack)-n:])
	p.vstack = p.vstack[:len(p.vstack)-n]
	var keys []string
	if withKeys {
		if len(p.keys) < n {
			p.keys = make([]string, max(jblock*4, n))
		}
		keys = p.keys[:n:n]
		p.keys = p.keys[n:]
		copy(keys, p.kstack[len(p.kstack)-n:])
		p.kstack = p.kstack[:len(p.kstack)-n]
	}
	return keys, vals
}

const maxJSONDepth = 512

// JSONError is a body that is not valid JSON (as opposed to valid JSON of the wrong shape).
type JSONError struct{ msg string }

func (e *JSONError) Error() string { return e.msg }

func (p *jparser) fail(msg string) error {
	return &JSONError{fmt.Sprintf("invalid JSON at position %d: %s", p.i, msg)}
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
		n := p.node('o')
		p.ws()
		if p.i < len(p.b) && p.b[p.i] == '}' {
			p.i++
			n.Raw = p.b[start:p.i]
			return n, nil
		}
		count := 0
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
			p.kstack = append(p.kstack, k)
			p.vstack = append(p.vstack, v)
			count++
			p.ws()
			if p.i < len(p.b) && p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.b) && p.b[p.i] == '}' {
				p.i++
				n.Keys, n.Vals = p.members(count, true)
				n.Raw = p.b[start:p.i]
				return n, nil
			}
			return nil, p.fail("expected ',' or '}'")
		}
	case c == '[':
		p.i++
		n := p.node('a')
		p.ws()
		if p.i < len(p.b) && p.b[p.i] == ']' {
			p.i++
			n.Raw = p.b[start:p.i]
			return n, nil
		}
		count := 0
		for {
			p.ws()
			v, err := p.value(depth + 1)
			if err != nil {
				return nil, err
			}
			p.vstack = append(p.vstack, v)
			count++
			p.ws()
			if p.i < len(p.b) && p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.b) && p.b[p.i] == ']' {
				p.i++
				_, n.Vals = p.members(count, false)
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
		n := p.node('s')
		n.Str, n.Raw = s, p.b[start:p.i]
		return n, nil
	case c == 't' || c == 'f' || c == 'n':
		for _, lit := range [...]string{"true", "false", "null"} {
			if strings.HasPrefix(p.s[p.i:], lit) {
				p.i += len(lit)
				kind := lit[0]
				if kind == 'n' {
					kind = 'z'
				}
				n := p.node(kind)
				n.Raw = p.b[start:p.i]
				return n, nil
			}
		}
		return nil, p.fail("unexpected word")
	case c == '-' || (c >= '0' && c <= '9'):
		if !p.number() {
			return nil, p.fail("bad number")
		}
		n := p.node('n')
		n.Raw = p.b[start:p.i]
		return n, nil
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
				return p.s[start+1 : p.i-1], nil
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
	return "", &JSONError{"invalid JSON: unterminated string"}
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
