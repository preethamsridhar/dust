package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// pairs flattens rows to [[k, v, k, v...]] so order is checked too.
func pairs(rows []Fields) [][]string {
	out := [][]string{}
	for _, r := range rows {
		var kv []string
		for _, k := range r.Keys {
			kv = append(kv, k, r.Values[k])
		}
		out = append(out, kv)
	}
	return out
}

func mustRows(t *testing.T, body string) [][]string {
	t.Helper()
	rows, err := WebhookRows([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return pairs(rows)
}

func TestWebhookRows(t *testing.T) {
	t.Run("webhookRows > takes one object, an array, or { rows: [...] }", func(t *testing.T) {
		equal(t, mustRows(t, `{"Name":"Ada"}`), [][]string{{"Name", "Ada"}})
		equal(t, mustRows(t, `[{"Name":"Ada"},{"Name":"Grace"}]`), [][]string{{"Name", "Ada"}, {"Name", "Grace"}})
		equal(t, mustRows(t, `{"rows":[{"Name":"Ada"}]}`), [][]string{{"Name", "Ada"}})
	})
	t.Run("webhookRows > flattens nested objects into dotted names and turns values into text", func(t *testing.T) {
		body := `{"email":"ada@acme.example","company":{"name":"Acme","domain":"acme.example","size":{"min":51,"max":200}},"score":87.5,"vip":true,"tags":["a", "b"],"empty":null}`
		equal(t, mustRows(t, body), [][]string{{
			"email", "ada@acme.example", "company.name", "Acme", "company.domain", "acme.example",
			"company.size.min", "51", "company.size.max", "200", "score", "87.5", "vip", "true", "tags", `["a","b"]`, "empty", "",
		}})
	})
	t.Run("webhookRows > stops flattening three levels down and keeps the rest as JSON", func(t *testing.T) {
		equal(t, mustRows(t, `{"a":{"b":{"c":{"d":{"e":1}}}}}`), [][]string{{"a.b.c", `{"d":{"e":1}}`}})
	})
	t.Run("webhookRows > refuses what it can't turn into rows", func(t *testing.T) {
		fails := func(body, want string) {
			t.Helper()
			_, err := WebhookRows([]byte(body))
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: got %v, want %q", body, err, want)
			}
		}
		fails(`"hello"`, "JSON object")
		fails(`[1,2]`, "row 1")
		fails(`[]`, "no rows")
		fails("["+strings.TrimSuffix(strings.Repeat(`{"a":1},`, WebhookMaxRows+1), ",")+"]", "1,000")
		fails(`{"`+strings.Repeat("x", 101)+`":1}`, "too long")
	})
	t.Run("webhookRows > turns 1,000 rows of 20 fields into rows in under 30 ms", func(t *testing.T) {
		rows := make([]map[string]map[string]string, 1000)
		for i := range rows {
			rows[i] = map[string]map[string]string{}
			for j := 0; j < 20; j++ {
				rows[i][fmt.Sprintf("f%d", j)] = map[string]string{"v": fmt.Sprintf("%d-%d", i, j)}
			}
		}
		body, _ := json.Marshal(rows)
		out, d := testutil.Fastest(3, func() []Fields { r, _ := WebhookRows(body); return r })
		equal(t, len(out), 1000)
		equal(t, len(out[0].Keys), 20)
		testutil.Within(t, "1,000 rows", d, 30*time.Millisecond)
	})
}
