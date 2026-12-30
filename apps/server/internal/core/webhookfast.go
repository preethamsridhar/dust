package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// webhookRowsDirect is WebhookRows without the tree. A webhook can send 1,000 rows of nested
// objects; building a node for every value made the garbage collector most of the work. It reads
// the body three times, allocating only what the rows keep:
//  1. checks the whole body is valid JSON (so a syntax error wins over a shape error, as before),
//  2. finds where each row starts,
//  3. flattens each row straight from its bytes.
//
// TestWebhookRowsMatchesTheTree checks it returns what WebhookRowsFrom(ParseJSON(body)) does.
func webhookRowsDirect(body []byte) ([]Fields, error) {
	p := &jparser{b: body, s: string(body)}
	p.ws()
	if err := p.skip(0); err != nil {
		return nil, err
	}
	p.ws()
	if p.i != len(p.b) {
		return nil, p.fail("unexpected data after the JSON value")
	}

	p.i = 0
	p.ws()
	var starts []int
	switch p.b[p.i] {
	case '[':
		starts = p.items()
	case '{':
		object := p.i
		if at := p.lastMember("rows"); at >= 0 && p.b[at] == '[' {
			p.i = at
			starts = p.items()
		} else {
			starts = []int{object}
		}
	default:
		return nil, errors.New(`send a JSON object, an array of objects, or { "rows": [...] }`)
	}
	if len(starts) == 0 {
		return nil, errors.New("no rows in the request")
	}
	if len(starts) > WebhookMaxRows {
		return nil, errors.New("too many rows in one request (max 1,000)")
	}

	rows := make([]Fields, len(starts))
	names := dotted{}
	hint := 8
	for i, at := range starts {
		if p.b[at] != '{' {
			return nil, fmt.Errorf("row %d is not a JSON object", i+1)
		}
		rows[i] = Fields{Values: make(map[string]string, hint), Keys: make([]string, 0, hint)}
		p.i = at
		if err := p.flattenObject("", 1, &rows[i], names); err != nil {
			return nil, err
		}
		hint = max(len(rows[i].Keys), 1) // rows of one webhook tend to share a shape
	}
	return rows, nil
}

// skip reads one value without keeping it, failing exactly where value would.
func (p *jparser) skip(depth int) error {
	if depth > maxJSONDepth {
		return p.fail("nested too deeply")
	}
	if p.i >= len(p.b) {
		return p.fail("unexpected end")
	}
	switch c := p.b[p.i]; {
	case c == '{':
		p.i++
		p.ws()
		if p.i < len(p.b) && p.b[p.i] == '}' {
			p.i++
			return nil
		}
		for {
			p.ws()
			if p.i >= len(p.b) || p.b[p.i] != '"' {
				return p.fail("expected a field name")
			}
			if _, err := p.str(); err != nil {
				return err
			}
			p.ws()
			if p.i >= len(p.b) || p.b[p.i] != ':' {
				return p.fail("expected ':'")
			}
			p.i++
			p.ws()
			if err := p.skip(depth + 1); err != nil {
				return err
			}
			p.ws()
			if p.i < len(p.b) && p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.b) && p.b[p.i] == '}' {
				p.i++
				return nil
			}
			return p.fail("expected ',' or '}'")
		}
	case c == '[':
		p.i++
		p.ws()
		if p.i < len(p.b) && p.b[p.i] == ']' {
			p.i++
			return nil
		}
		for {
			p.ws()
			if err := p.skip(depth + 1); err != nil {
				return err
			}
			p.ws()
			if p.i < len(p.b) && p.b[p.i] == ',' {
				p.i++
				continue
			}
			if p.i < len(p.b) && p.b[p.i] == ']' {
				p.i++
				return nil
			}
			return p.fail("expected ',' or ']'")
		}
	case c == '"':
		_, err := p.str()
		return err
	case c == 't' || c == 'f' || c == 'n':
		for _, lit := range [...]string{"true", "false", "null"} {
			if strings.HasPrefix(p.s[p.i:], lit) {
				p.i += len(lit)
				return nil
			}
		}
		return p.fail("unexpected word")
	case c == '-' || (c >= '0' && c <= '9'):
		if !p.number() {
			return p.fail("bad number")
		}
		return nil
	}
	return p.fail("unexpected character")
}

// The helpers below run on a body skip has already checked.

// items returns where each item of the array at p.i starts.
func (p *jparser) items() []int {
	var out []int
	p.i++
	for {
		p.ws()
		if p.b[p.i] == ']' {
			return out
		}
		out = append(out, p.i)
		_ = p.skip(0)
		p.ws()
		if p.b[p.i] == ',' {
			p.i++
		}
	}
}

// lastMember returns where the value of the object's last member named key starts, or -1
// (JavaScript keeps the last of duplicate keys).
func (p *jparser) lastMember(key string) int {
	at := -1
	p.i++
	for {
		p.ws()
		if p.b[p.i] == '}' {
			return at
		}
		k, _ := p.str()
		p.ws()
		p.i++ // ':'
		p.ws()
		if k == key {
			at = p.i
		}
		_ = p.skip(0)
		p.ws()
		if p.b[p.i] == ',' {
			p.i++
		}
	}
}

// flattenObject is flatten for the object at p.i, read from its bytes.
func (p *jparser) flattenObject(prefix string, depth int, out *Fields, names dotted) error {
	p.i++
	for {
		p.ws()
		if p.b[p.i] == '}' {
			p.i++
			return nil
		}
		k, _ := p.str()
		p.ws()
		p.i++ // ':'
		p.ws()
		key := names.join(prefix, k)
		if p.b[p.i] == '{' && depth < maxDepth {
			if err := p.flattenObject(key, depth+1, out, names); err != nil {
				return err
			}
		} else {
			if utf8.RuneCountInString(key) > maxKey {
				return fmt.Errorf("field name too long (max %d characters): %s…", maxKey, string([]rune(key)[:40]))
			}
			out.Set(key, p.leafText())
		}
		p.ws()
		if p.b[p.i] == ',' {
			p.i++
		}
	}
}

// leafText reads the value at p.i as text, as JNode.Text does.
func (p *jparser) leafText() string {
	start := p.i
	switch c := p.b[p.i]; {
	case c == '"':
		s, _ := p.str()
		return s
	case c == 't':
		p.i += 4
		return "true"
	case c == 'f':
		p.i += 5
		return "false"
	case c == 'n':
		p.i += 4
		return ""
	case c == '{' || c == '[':
		_ = p.skip(0)
		raw := p.b[start:p.i]
		var b bytes.Buffer
		if json.Compact(&b, raw) != nil {
			return string(raw)
		}
		return b.String()
	}
	p.number()
	return JSNumber(p.s[start:p.i])
}
