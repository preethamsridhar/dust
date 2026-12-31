package server

import (
	"context"
	"encoding/json"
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

// The agent's Claude client: Dust's tools and instructions go with every step, and the assistant's
// message (thinking included) goes back exactly as it came, followed by the tools' results.
func TestClaudeAgent(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	answers := []string{
		`{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"thinking","thinking":"Check the tables.","signature":"sig-1"},{"type":"text","text":"Let me look."},{"type":"tool_use","id":"toolu_1","name":"list_tables","input":{}}],"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}`,
		`{"id":"msg_2","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"One table."}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`,
		`{"id":"msg_3","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"stop_reason":"refusal","usage":{"input_tokens":1,"output_tokens":1}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var b map[string]any
		_ = json.Unmarshal(raw, &b)
		mu.Lock()
		bodies = append(bodies, b)
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, answers[n-1])
	}))
	defer srv.Close()

	e := agentEnv(t)
	tools := newAgent(&Ops{Store: e.store}, e.settings, nil).tools
	m := must(NewClaudeAgent("sk-ant-test", option.WithBaseURL(srv.URL)))
	req := AgentRequest{Model: "claude-opus-5-5", System: agentSystem, Tools: tools, Messages: []AgentMessage{{Role: "user", Text: "What tables do I have?"}}}
	start := time.Now()
	first, err := m.Step(context.Background(), req)
	testutil.Within(t, "one agent step against a local fake", time.Since(start), testutil.ColdCall)
	if err != nil || first.Text != "Let me look." || len(first.Calls) != 1 || first.Calls[0].ID != "toolu_1" || first.Calls[0].Name != "list_tables" {
		t.Fatal(err, first)
	}
	b := bodies[0]
	expectMatch(t, "first request", b, map[string]any{"model": "claude-opus-5-5", "thinking": map[string]any{"type": "adaptive"}})
	if sys := path(b, "system", 0, "text").(string); !strings.Contains(sys, "assistant inside Dust") || path(b, "system", 0, "cache_control", "type") != "ephemeral" {
		t.Fatal(b["system"])
	}
	if n := len(b["tools"].([]any)); n != 31 {
		t.Fatal("tools:", n)
	}
	expectMatch(t, "a tool", path(b, "tools", 0), map[string]any{"name": "list_tables", "input_schema": map[string]any{"type": "object"}})
	if !strings.Contains(path(b, "tools", 0, "description").(string), "Lists every table") {
		t.Fatal(path(b, "tools", 0))
	}

	req.Messages = append(req.Messages, first, AgentMessage{Role: "user", Results: []ToolResult{{ID: "toolu_1", Content: `[{"name":"Leads"}]`}}})
	second, err := m.Step(context.Background(), req)
	if err != nil || second.Text != "One table." || len(second.Calls) != 0 {
		t.Fatal(err, second)
	}
	msgs := bodies[1]["messages"].([]any)
	expectMatch(t, "the assistant's message as it came", msgs[1], map[string]any{"role": "assistant", "content": []any{
		map[string]any{"type": "thinking", "thinking": "Check the tables.", "signature": "sig-1"},
		map[string]any{"type": "text", "text": "Let me look."},
		map[string]any{"type": "tool_use", "id": "toolu_1", "name": "list_tables"},
	}})
	expectMatch(t, "the tool's result", msgs[2], map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": "toolu_1", "content": []any{map[string]any{"type": "text", "text": `[{"name":"Leads"}]`}}},
	}})

	if _, err := m.Step(context.Background(), req); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Fatal(err)
	}
}
