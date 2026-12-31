package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestExplainAuthError(t *testing.T) {
	t.Run("explainAuthError > turns the SDK's missing-credentials error into a fix-it message", func(t *testing.T) {
		sdk := errors.New("Could not resolve authentication method. Expected one of apiKey, authToken, credentials, config, or profile to be set.")
		// Fastest of 3: one cold call under parallel test packages can take longer than the work.
		got, took := testutil.Fastest(3, func() error { return ExplainAuthError(sdk) })
		testutil.Within(t, "explain", took, time.Millisecond)
		if got.Error() != NoKeyMessage {
			t.Fatal(got)
		}
	})

	t.Run("the Go SDK's own no-credentials error becomes the fix-it message", func(t *testing.T) {
		// No key anywhere the SDK looks: environment, federation or a profile file.
		home := t.TempDir()
		for _, k := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_IDENTITY_TOKEN_FILE"} {
			t.Setenv(k, "")
		}
		for _, k := range []string{"HOME", "USERPROFILE", "XDG_CONFIG_HOME", "APPDATA", "LOCALAPPDATA"} {
			t.Setenv(k, home)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
		defer srv.Close()
		// The SDK's default retries stay on: a missing key must not be retried like a network error.
		r, err := NewClaudeResearcher("", option.WithBaseURL(srv.URL))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = r.Research(context.Background(), ResearchRequest{Prompt: "hi", Model: DefaultAIModel})
		testutil.Within(t, "failing without credentials", time.Since(start), testutil.ColdCall)
		if err == nil || ExplainAuthError(err).Error() != NoKeyMessage {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("explainAuthError > passes other errors through unchanged", func(t *testing.T) {
		other := errors.New("socket hang up")
		if got := ExplainAuthError(other); got != other {
			t.Fatal(got)
		}
	})
}

// A fake Messages API: checks the request Dust sends, pauses once, then answers with a citation.
func TestClaudeResearcher(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var betas []string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		betas = append(betas, r.Header.Get("anthropic-beta"))
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if status != 200 {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		if n == 1 {
			_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","container":{"id":"ctr_1","expires_at":"2026-12-30T00:00:00Z"},"content":[{"type":"text","text":"Searching"}],"stop_reason":"pause_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"msg_2","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":" Series B, 2025 ","citations":[{"type":"web_search_result_location","url":"javascript:alert(1)","title":"Bad","cited_text":"x","encrypted_index":"e"},{"type":"web_search_result_location","url":"https://news.example/acme","title":"Acme","cited_text":"x","encrypted_index":"e"}]}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()

	r := must(NewClaudeResearcher("sk-ant-test", option.WithBaseURL(srv.URL), option.WithMaxRetries(0)))
	start := time.Now()
	out, err := r.Research(context.Background(), ResearchRequest{Prompt: "Funding of Acme", WebSearch: true, Model: "claude-opus-5-5", Effort: "low"})
	testutil.Within(t, "research against a local fake", time.Since(start), testutil.ColdCall)
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "Searching Series B, 2025" && out.Text != "Series B, 2025" {
		t.Fatalf("text %q", out.Text)
	}
	if len(out.Sources) != 1 || out.Sources[0] != "https://news.example/acme" {
		t.Fatal(out.Sources)
	}
	if len(bodies) != 2 {
		t.Fatalf("%d requests", len(bodies))
	}
	first := bodies[0]
	if path(first, "tools", 0, "type") != "web_search_20260318" || path(first, "tools", 0, "max_uses") != 5.0 {
		t.Fatal(first["tools"])
	}
	if first["fallbacks"] != "default" || path(first, "output_config", "effort") != "low" || first["model"] != "claude-opus-5-5" {
		t.Fatal(first)
	}
	if !strings.Contains(betas[0], "server-side-fallback-2026-07-01") {
		t.Fatal(betas[0])
	}
	// The paused turn goes back unchanged, in the same container.
	if bodies[1]["container"] != "ctr_1" || len(path(bodies[1], "messages").([]any)) != 2 {
		t.Fatal(bodies[1])
	}

	// The cell-filling instructions, unless the request brings its own.
	if !strings.Contains(path(first, "system", 0, "text").(string), "one cell") {
		t.Fatal(first["system"])
	}
	mu.Lock()
	bodies = nil
	mu.Unlock()
	if _, err := r.Research(context.Background(), ResearchRequest{Prompt: "x", System: "You write formulas.", Model: "claude-opus-5-5"}); err != nil {
		t.Fatal(err)
	}
	if got := path(bodies[0], "system", 0, "text"); got != "You write formulas." {
		t.Fatal(got)
	}

	status = 401
	if _, err := r.Research(context.Background(), ResearchRequest{Prompt: "x", Model: "claude-opus-5-5"}); err == nil || !strings.Contains(err.Error(), "rejected the API key") {
		t.Fatal(err)
	}
}

// An overloaded API (529) is still retried: failing fast is only for errors a retry can't fix.
func TestClaudeResearcherRetriesOverload(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		n := hits
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			w.Header().Set("retry-after-ms", "10")
			w.WriteHeader(529)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()
	r := must(NewClaudeResearcher("sk-ant-test", option.WithBaseURL(srv.URL)))
	start := time.Now()
	out, err := r.Research(context.Background(), ResearchRequest{Prompt: "hi", Model: "claude-opus-5-5"})
	testutil.Within(t, "one retry after an overload", time.Since(start), testutil.ColdCall)
	if err != nil || out.Text != "ok" || hits != 2 {
		t.Fatal(err, out, hits)
	}
}

// The model's summarized thinking comes back as the cell's reasoning, capped, and a column can
// turn it off: then no thinking setting is sent at all.
func TestClaudeResearcherReasoning(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	long := strings.Repeat("checked the press page. ", 400)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		bodies = append(bodies, body)
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		thinking := "The careers page lists 40 roles; the About page says 2019.\n\nSo the founding year is 2019."
		if n == 3 {
			thinking = long
		}
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[`+
			`{"type":"thinking","thinking":`+string(must(json.Marshal(thinking)))+`,"signature":"sig"},`+
			`{"type":"text","text":"2019"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()
	r := must(NewClaudeResearcher("sk-ant-test", option.WithBaseURL(srv.URL), option.WithMaxRetries(0)))

	start := time.Now()
	out, err := r.Research(context.Background(), ResearchRequest{Prompt: "Founding year of Acme", Model: "claude-opus-5-5", Reasoning: true})
	testutil.Within(t, "research with reasoning against a local fake", time.Since(start), testutil.ColdCall)
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "2019" || out.Reasoning != "The careers page lists 40 roles; the About page says 2019.\n\nSo the founding year is 2019." {
		t.Fatalf("%q / %q", out.Text, out.Reasoning)
	}
	if path(bodies[0], "thinking", "type") != "adaptive" || path(bodies[0], "thinking", "display") != "summarized" {
		t.Fatal(bodies[0]["thinking"])
	}

	out, err = r.Research(context.Background(), ResearchRequest{Prompt: "Founding year of Acme", Model: "claude-opus-5-5"})
	if err != nil || out.Text != "2019" {
		t.Fatal(out, err)
	}
	if _, sent := bodies[1]["thinking"]; sent {
		t.Fatal("thinking sent with reasoning off:", bodies[1]["thinking"])
	}
	if out.Reasoning != "" {
		t.Fatal("reasoning kept with reasoning off:", out.Reasoning)
	}

	out, _ = r.Research(context.Background(), ResearchRequest{Prompt: "x", Model: "claude-opus-5-5", Reasoning: true})
	if n := len([]rune(out.Reasoning)); n > MaxReasoning+1 || !strings.HasSuffix(out.Reasoning, "…") {
		t.Fatalf("%d runes, ends %q", n, out.Reasoning[len(out.Reasoning)-10:])
	}
}

// A model that doesn't take adaptive thinking still answers: the cell is asked again without it,
// and later cells on that model skip it from the start.
func TestClaudeResearcherWithoutThinkingSupport(t *testing.T) {
	var mu sync.Mutex
	var withThinking, without int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		if _, ok := body["thinking"]; ok {
			withThinking++
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"thinking.type: adaptive thinking is not supported on this model"}}`)
			return
		}
		without++
		_, _ = io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-old","content":[{"type":"text","text":"2019"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	defer srv.Close()
	r := must(NewClaudeResearcher("sk-ant-test", option.WithBaseURL(srv.URL), option.WithMaxRetries(0)))
	for i := range 3 {
		start := time.Now()
		out, err := r.Research(context.Background(), ResearchRequest{Prompt: "Founding year of Acme", Model: "claude-old", Reasoning: true})
		testutil.Within(t, "research on a model without thinking", time.Since(start), testutil.ColdCall)
		if err != nil || out.Text != "2019" || out.Reasoning != "" {
			t.Fatal(i, err, out)
		}
	}
	if withThinking != 1 || without != 3 {
		t.Fatalf("%d requests with thinking, %d without", withThinking, without)
	}
}
