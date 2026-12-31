package fivetran

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/pgexport"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const hook = "https://webhooks.fivetran.com/webhooks/7f1c2a9e-0b1d-4c3e-9a6f-123456789abc"

type got struct {
	header http.Header
	body   []map[string]any
}

// fake is a Fivetran webhook: it answers with the statuses given in turn (then 200), and keeps what it got.
func fake(statuses ...int) (*core.ProviderContext, func() []got) {
	var mu sync.Mutex
	var all []got
	n := 0
	pc := &core.ProviderContext{Sleep: func(context.Context, time.Duration) error { return nil }, Fetch: func(req *http.Request) (*http.Response, error) {
		raw, _ := io.ReadAll(req.Body)
		var body []map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader("not an array"))}, nil
		}
		mu.Lock()
		defer mu.Unlock()
		status := 200
		if n < len(statuses) {
			status = statuses[n]
		}
		n++
		if status == 200 {
			all = append(all, got{req.Header.Clone(), body})
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(`{"status":"ok"}`))}, nil
	}}
	return pc, func() []got { mu.Lock(); defer mu.Unlock(); return append([]got(nil), all...) }
}

func str(s string) *string { return &s }

func rows(n int) []pgexport.Row {
	out := make([]pgexport.Row, n)
	for i := range out {
		out[i] = pgexport.Row{ID: "row_" + string(rune('a'+i%26)) + strings.Repeat("x", i/26), Values: []*string{str("Ada"), nil, str("ada@acme.example")}}
	}
	return out
}

var cols = []pgexport.Column{{Key: "c1", Name: "Name"}, {Key: "c2", Name: "Phone"}, {Key: "c3", Name: "Email"}}

func TestSend(t *testing.T) {
	now := time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)

	t.Run("one JSON object per row, in batches, with the row id and time to keep the latest copy", func(t *testing.T) {
		pc, sent := fake()
		start := time.Now()
		res, err := Send(context.Background(), pc, Target{URL: hook}, "Leads", cols, rows(1200), now)
		testutil.Within(t, "sending 1,200 rows to a local stand-in", time.Since(start), testutil.ColdCall)
		if err != nil {
			t.Fatal(err)
		}
		if res.Rows != 1200 || res.Batches != 3 {
			t.Fatal(res)
		}
		b := sent()
		if len(b) != 3 || len(b[0].body) != 500 || len(b[2].body) != 200 {
			t.Fatal(len(b))
		}
		if b[0].header.Get("Content-Type") != "application/json" {
			t.Fatal(b[0].header)
		}
		first := b[0].body[0]
		want := map[string]any{"_dust_row_id": "row_a", "_dust_table": "Leads", "_dust_exported_at": "2026-12-31T16:00:00Z", "Name": "Ada", "Email": "ada@acme.example"}
		if len(first) != len(want) {
			t.Fatal(first)
		}
		for k, v := range want {
			if first[k] != v {
				t.Fatal(k, first)
			}
		}
	})

	t.Run("two columns with one name keep both values", func(t *testing.T) {
		pc, sent := fake()
		dup := []pgexport.Column{{Key: "a", Name: "Email"}, {Key: "b", Name: "Email"}}
		_, err := Send(context.Background(), pc, Target{URL: hook}, "Leads", dup, []pgexport.Row{{ID: "r1", Values: []*string{str("a@x.example"), str("b@x.example")}}}, now)
		if err != nil {
			t.Fatal(err)
		}
		row := sent()[0].body[0]
		if row["Email"] != "a@x.example" || row["Email (2)"] != "b@x.example" {
			t.Fatal(row)
		}
	})

	t.Run("the secret goes in the header Fivetran checks", func(t *testing.T) {
		pc, sent := fake()
		_, err := Send(context.Background(), pc, Target{URL: hook, Header: "X-Dust-Secret", Secret: "s3cret"}, "Leads", cols, rows(1), now)
		if err != nil || sent()[0].header.Get("X-Dust-Secret") != "s3cret" {
			t.Fatal(err)
		}
	})

	t.Run("rate limits and server errors are retried; a refusal says so and how far it got", func(t *testing.T) {
		pc, sent := fake(429, 503)
		res, err := Send(context.Background(), pc, Target{URL: hook}, "Leads", cols, rows(10), now)
		if err != nil || res.Rows != 10 || len(sent()) != 1 {
			t.Fatal(res, err)
		}
		pc, _ = fake(200, 401)
		res, err = Send(context.Background(), pc, Target{URL: hook}, "Leads", cols, rows(700), now)
		if err == nil || err.Error() != "Fivetran refused the rows (HTTP 401): check the webhook URL and secret (500 of 700 rows were sent)" || res.Rows != 500 {
			t.Fatal(res, err)
		}
	})

	t.Run("nothing to send is not an error", func(t *testing.T) {
		pc, sent := fake()
		res, err := Send(context.Background(), pc, Target{URL: hook}, "Leads", cols, nil, now)
		if err != nil || res.Rows != 0 || len(sent()) != 0 {
			t.Fatal(res, err)
		}
	})
}

func TestCheck(t *testing.T) {
	for _, c := range []struct {
		t    Target
		want string
	}{
		{Target{URL: hook}, ""},
		{Target{URL: " " + hook + " "}, ""},
		{Target{URL: "http://webhooks.fivetran.com/webhooks/abc"}, "a Fivetran webhook URL looks like https://webhooks.fivetran.com/webhooks/<id>"},
		{Target{URL: "https://evil.example/webhooks/abc"}, "a Fivetran webhook URL looks like https://webhooks.fivetran.com/webhooks/<id>"},
		{Target{URL: "https://webhooks.fivetran.com/webhooks/"}, "a Fivetran webhook URL looks like https://webhooks.fivetran.com/webhooks/<id>"},
		{Target{URL: "https://webhooks.fivetran.com/webhooks/abc?x=1"}, "a Fivetran webhook URL looks like https://webhooks.fivetran.com/webhooks/<id>"},
		{Target{URL: hook, Header: "X Secret", Secret: "s"}, "the secret's header name can't have spaces or symbols other than - and _"},
		{Target{URL: hook, Header: "X-Secret"}, "give the secret for the X-Secret header, or leave both empty"},
		{Target{URL: hook, Secret: "s"}, "name the header the secret goes in, as set in Fivetran"},
	} {
		start := time.Now()
		got, err := c.t.Check()
		testutil.Within(t, "checking a target", time.Since(start), 5*time.Millisecond)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if msg != c.want {
			t.Errorf("%+v: got %q, want %q", c.t, msg, c.want)
		}
		if err == nil && got.URL != hook {
			t.Errorf("not trimmed: %q", got.URL)
		}
	}
}
