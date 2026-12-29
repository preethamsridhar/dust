package core

import (
	"encoding/json"
	"reflect"
	"testing"
)

// plain turns a JNode back into what encoding/json would decode, to compare the two.
func plain(n *JNode) any {
	switch n.Kind {
	case 'o':
		m := map[string]any{}
		for i, k := range n.Keys {
			m[k] = plain(n.Vals[i])
		}
		return m
	case 'a':
		out := []any{}
		for _, v := range n.Vals {
			out = append(out, plain(v))
		}
		return out
	case 's':
		return n.Str
	case 'n':
		var f float64
		_ = json.Unmarshal(n.Raw, &f)
		return f
	case 't':
		return true
	case 'f':
		return false
	}
	return nil
}

func checkSame(t *testing.T, in string) {
	t.Helper()
	var want any
	wantErr := json.Unmarshal([]byte(in), &want)
	got, err := ParseJSON([]byte(in))
	if (err != nil) != (wantErr != nil) {
		t.Fatalf("%q: ParseJSON error %v, encoding/json error %v", in, err, wantErr)
	}
	if err == nil {
		if w, ok := want.([]any); ok && len(w) == 0 {
			want = []any{}
		}
		if g := plain(got); !reflect.DeepEqual(g, want) {
			t.Fatalf("%q: got %#v, want %#v", in, g, want)
		}
	}
}

func TestParseJSON(t *testing.T) {
	for _, in := range []string{
		`{"a":1,"b":[true,false,null],"c":{"d":"e"}}`,
		` [ 1 , -2.5e3 , "x" ] `,
		`"esc \" \ \n é 😀"`,
		`{"dup":1,"dup":2}`,
		`{}`, `[]`, `0`, `-0.0`, `"é"`,
		`{"a":}`, `{"a" 1}`, `[1,]`, `{,}`, `tru`, `"open`, `01x`, `{"a":1}}`, ``, `nul`, "\"tab\tin\"",
	} {
		checkSame(t, in)
	}
	n, _ := ParseJSON([]byte(`{"z":1,"a":2,"m":3}`))
	equal(t, n.Keys, []string{"z", "a", "m"})
	equal(t, n.Get("a").Text(), "2")
}

func FuzzParseJSON(f *testing.F) {
	for _, s := range []string{`{"a":[1,{"b":null}]}`, `"xA"`, `[1e5,-0.1]`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		_, err := ParseJSON([]byte(in))
		if (err == nil) != json.Valid([]byte(in)) {
			t.Fatalf("%q: ParseJSON error %v, but json.Valid says %v", in, err, json.Valid([]byte(in)))
		}
	})
}
