package core

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// treeRows is the reference: parse the whole tree, then flatten it.
func treeRows(body []byte) ([]Fields, error) {
	root, err := ParseJSON(body)
	if err != nil {
		return nil, err
	}
	return WebhookRowsFrom(root)
}

func TestWebhookRowsMatchesTheTree(t *testing.T) {
	long := strings.Repeat("x", 101)
	cases := []string{
		`{"a":1}`, `[{"a":1},{"b":"two"}]`, `{"rows":[{"a":1},{"a":2}]}`, `{"rows":"not a list","b":1}`,
		`{"rows":[{"a":1}],"rows":{"x":1}}`, `{"rows":{"x":1},"rows":[{"a":3}]}`, `{}`, `[{}]`, `[]`, `{"rows":[]}`,
		`[1,2]`, `[{"a":1},"x"]`, `"hello"`, `42`, `null`, `true`,
		`{"a":{"b":{"c":{"d":{"e":1}}}}}`, `{"a":{"b":[1,{"c":2}]},"z":null,"t":true,"f":false}`,
		`{"n":1e21,"m":-0.0000001,"o":10.50,"p":-0,"q":1E+2}`, `{"s":"tab\there \"quoted\" \u00e9 \ud83d\ude00"}`,
		`{"a":1,"a":2,"b":{"a":3},"b.a":4}`, `{"` + long + `":1}`, `{"a":{"` + long + `":1}}`,
		` [ { "a" : { "b" : 1 } , "c" : [ 1 , 2 ] } ] `, `{"deep":{"x":{"y":{"z":{"w":[1, 2, {"v": "s"}]}}}}}`,
		// Not valid JSON: the error, and where, must match too.
		`{"a":1`, `{"a":1,}`, `[{"a":1}`, `{"a" 1}`, `{a:1}`, `{"a":tru}`, `{"a":01}`, `{"a":"x` + "\x01" + `"}`, `{"a":"unterminated`,
		`[{"a":1}] trailing`, `{"a":[1,2,]}`, `{"a":-}`, `{"a":1.}`, `{"a":"\x"}`, ``, `   `, `{"a":{"b":}}`,
		`[` + strings.Repeat(`[`, 600) + strings.Repeat(`]`, 600) + `]`,
	}
	for _, c := range cases {
		want, wantErr := treeRows([]byte(c))
		got, gotErr := WebhookRows([]byte(c))
		if (wantErr == nil) != (gotErr == nil) || wantErr != nil && wantErr.Error() != gotErr.Error() {
			t.Errorf("%.60s: error %v, want %v", c, gotErr, wantErr)
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%.60s:\n got %#v\nwant %#v", c, got, want)
		}
	}
}

func TestWebhookRowsTellsBadJSONFromBadShape(t *testing.T) {
	_, err := WebhookRows([]byte(`{"a":`))
	var je *JSONError
	if !errors.As(err, &je) {
		t.Fatalf("%v is not a JSON syntax error", err)
	}
	_, err = WebhookRows([]byte(`[1]`))
	if errors.As(err, &je) {
		t.Fatalf("%v is a shape error, not a syntax error", err)
	}
}
