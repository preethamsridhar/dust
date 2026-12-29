package core

import (
	"regexp"
	"strconv"
	"strings"
)

// Helpers for reading provider answers.

// jget follows object keys, returning nil when any step is missing.
func jget(n *JNode, keys ...string) *JNode {
	for _, k := range keys {
		n = n.Get(k)
	}
	return n
}

// jstr is a non-blank string, trimmed; anything else is "".
func jstr(n *JNode) string {
	if n == nil || n.Kind != 's' {
		return ""
	}
	return strings.TrimSpace(n.Str)
}

// jnum is a finite number as JavaScript prints it; anything else is "".
func jnum(n *JNode) string {
	if n == nil || n.Kind != 'n' {
		return ""
	}
	t := n.Text()
	if t == "Infinity" || t == "-Infinity" {
		return ""
	}
	return t
}

// jfloat is a number, or nil.
func jfloat(n *JNode) *float64 {
	if n == nil || n.Kind != 'n' {
		return nil
	}
	f, err := strconv.ParseFloat(string(n.Raw), 64)
	if err != nil {
		return nil
	}
	return &f
}

// jbool is (value, true) for a JSON boolean.
func jbool(n *JNode) (bool, bool) {
	if n == nil {
		return false, false
	}
	switch n.Kind {
	case 't':
		return true, true
	case 'f':
		return false, true
	}
	return false, false
}

// fields builds a result's fields from key/value pairs, leaving out empty values (null in TypeScript).
func fields(kv ...string) map[string]string {
	m := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			m[kv[i]] = kv[i+1]
		}
	}
	return m
}

func firstNonEmpty(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

var hasScheme = regexp.MustCompile(`(?i)^https?://`)

// NormalizeURL adds https:// to the scheme-less URLs providers often send.
func NormalizeURL(n *JNode) string {
	s := jstr(n)
	if s == "" || hasScheme.MatchString(s) {
		return s
	}
	return "https://" + s
}
