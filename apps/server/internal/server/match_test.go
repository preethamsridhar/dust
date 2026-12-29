package server

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"testing"
)

// asJSON turns any value into what encoding/json decodes it back as (maps, slices, float64s).
func asJSON(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

// anyString matches any string; re matches a string against a pattern.
type matcher func(any) bool

// zero is a number that is 0 or left out (Go omits zero credits where TypeScript wrote 0).
var zero matcher = func(v any) bool { return v == nil || v == 0.0 }

var anyString matcher = func(v any) bool { _, ok := v.(string); return ok }

func re(pattern string) matcher {
	r := regexp.MustCompile(pattern)
	return func(v any) bool { s, ok := v.(string); return ok && r.MatchString(s) }
}

// partial is Vitest's toMatchObject: every key in want must match; extra keys in got are fine.
func partial(got, want any) bool {
	switch w := want.(type) {
	case matcher:
		return w(got)
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, wv := range w {
			gv := g[k] // absent reads as null
			if !partial(gv, wv) {
				return false
			}
		}
		return true
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return false
		}
		for i := range w {
			if !partial(g[i], w[i]) {
				return false
			}
		}
		return true
	case int:
		return got == float64(w)
	case []string:
		l := make([]any, len(w))
		for i, s := range w {
			l[i] = s
		}
		return partial(got, l)
	}
	return reflect.DeepEqual(got, want)
}

func expectMatch(t testing.TB, what string, got, want any) {
	t.Helper()
	g := asJSON(got)
	if !partial(g, want) {
		b, _ := json.Marshal(g)
		t.Fatalf("%s: got %s, want it to match %v", what, b, fmt.Sprintf("%#v", want))
	}
}
