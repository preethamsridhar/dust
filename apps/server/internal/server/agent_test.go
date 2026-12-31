package server

// The in-app agent: a chat with Claude that works through Dust's own tools, asking before anything
// that deletes, merges, spends money or reaches outside Dust.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// scripted answers each step with the next function; it records every request.
type scripted struct {
	mu    sync.Mutex
	steps []func(AgentRequest) AgentMessage
	reqs  []AgentRequest
}

func (s *scripted) Step(ctx context.Context, req AgentRequest) (AgentMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs = append(s.reqs, req)
	if len(s.steps) == 0 {
		return AgentMessage{}, fmt.Errorf("the script ran out at step %d", len(s.reqs))
	}
	next := s.steps[0]
	s.steps = s.steps[1:]
	return next(req), nil
}

func (s *scripted) last() AgentRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reqs[len(s.reqs)-1]
}

func call(name, input string) func(AgentRequest) AgentMessage {
	return func(AgentRequest) AgentMessage {
		return AgentMessage{Role: "assistant", Calls: []ToolCall{{ID: "call_" + name, Name: name, Input: json.RawMessage(input)}}}
	}
}

func say(text string) func(AgentRequest) AgentMessage {
	return func(AgentRequest) AgentMessage { return AgentMessage{Role: "assistant", Text: text} }
}

// sse is the events of a server-sent stream, each a JSON object.
func sse(t *testing.T, res response) []map[string]any {
	t.Helper()
	if res.status != 200 || !strings.HasPrefix(res.header.Get("Content-Type"), "text/event-stream") {
		t.Fatal(res.status, res.header.Get("Content-Type"), res.text)
	}
	var out []map[string]any
	for _, line := range strings.Split(res.text, "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			var ev map[string]any
			if err := json.Unmarshal([]byte(data), &ev); err != nil {
				t.Fatal(data, err)
			}
			out = append(out, ev)
		}
	}
	return out
}

func kinds(events []map[string]any) string {
	var k []string
	for _, ev := range events {
		k = append(k, ev["type"].(string))
	}
	return strings.Join(k, " ")
}

func agentEnv(t *testing.T) *appEnv {
	return newAppEnv(t, "", map[string]string{"ANTHROPIC_API_KEY": "sk-ant-test"})
}

func TestAgent(t *testing.T) {
	t.Run("answers from Dust's own tools, and the next message continues the chat", func(t *testing.T) {
		e := agentEnv(t)
		leads := e.importTable()
		m := &scripted{steps: []func(AgentRequest) AgentMessage{
			call("list_tables", `{}`),
			func(req AgentRequest) AgentMessage {
				got := req.Messages[len(req.Messages)-1].Results
				if len(got) != 1 || got[0].ID != "call_list_tables" || got[0].IsError || !strings.Contains(got[0].Content, `"Leads"`) {
					t.Errorf("tool result: %+v", got)
				}
				return AgentMessage{Role: "assistant", Text: "You have one table, Leads, with 3 rows."}
			},
		}}
		e.agentModel = m
		start := time.Now()
		res := e.call("POST", "/agent", map[string]any{"text": "What tables do I have?", "table": leads.id})
		testutil.Within(t, "an agent turn with one tool call (fake model)", time.Since(start), testutil.ColdCall)
		events := sse(t, res)
		if kinds(events) != "chat tool tool text done" {
			t.Fatal(kinds(events), res.text)
		}
		chat := events[0]["id"].(string)
		expectMatch(t, "tool started", events[1], map[string]any{"name": "list_tables", "title": "List tables", "status": "running"})
		expectMatch(t, "tool finished", events[2], map[string]any{"name": "list_tables", "status": "done"})
		expectMatch(t, "answer", events[3], map[string]any{"text": "You have one table, Leads, with 3 rows."})

		if first := m.reqs[0].Messages[0].Text; !strings.HasPrefix(first, "What tables do I have?") || !strings.Contains(first, `(The user is looking at the table "Leads": in tools use its id, `+leads.id+`.)`) {
			t.Fatal(first)
		}
		req := m.last()
		if req.Model != DefaultAIModel || !strings.Contains(req.System, "Dust") || len(req.Tools) != 31 {
			t.Fatal(req.Model, len(req.Tools), req.System)
		}

		m.steps = append(m.steps, func(req AgentRequest) AgentMessage {
			var roles []string
			for _, msg := range req.Messages {
				roles = append(roles, msg.Role)
			}
			if strings.Join(roles, " ") != "user assistant user assistant user" || req.Messages[4].Text != "And how many columns?" {
				t.Errorf("history: %v %+v", roles, req.Messages)
			}
			return AgentMessage{Role: "assistant", Text: "Three."}
		})
		events = sse(t, e.call("POST", "/agent", map[string]any{"chat": chat, "text": "And how many columns?"}))
		if kinds(events) != "chat text done" || events[0]["id"] != chat {
			t.Fatal(kinds(events), events)
		}
	})

	t.Run("asks before deleting, merging, spending or reaching outside Dust", func(t *testing.T) {
		for _, answer := range []string{"approve", "deny"} {
			e := agentEnv(t)
			id := e.call("POST", "/tables/import?name=People", "Email\nada@acme.example\nada@acme.example\ngrace@globex.example\n").obj()["id"].(string)
			m := &scripted{steps: []func(AgentRequest) AgentMessage{call("merge_duplicates", `{"table": "People", "columns": ["Email"]}`)}}
			e.agentModel = m
			events := sse(t, e.call("POST", "/agent", map[string]any{"text": "Merge the duplicate emails in People"}))
			if kinds(events) != "chat confirm done" {
				t.Fatal(kinds(events), events)
			}
			expectMatch(t, "confirm", events[1], map[string]any{"name": "merge_duplicates", "title": "Merge duplicate rows", "input": map[string]any{"table": "People", "columns": []any{"Email"}}})
			if n := len(e.rows(id)); n != 3 {
				t.Fatal("merged before asking:", n)
			}

			m.steps = append(m.steps, func(req AgentRequest) AgentMessage {
				r := req.Messages[len(req.Messages)-1].Results[0]
				if answer == "deny" && (!r.IsError || !strings.Contains(r.Content, "declined")) || answer == "approve" && r.IsError {
					t.Errorf("%s: %+v", answer, r)
				}
				return AgentMessage{Role: "assistant", Text: "Done."}
			})
			start := time.Now()
			events = sse(t, e.call("POST", "/agent", map[string]any{"chat": events[0]["id"], "confirm": answer}))
			testutil.Within(t, "a confirmed step", time.Since(start), testutil.ColdCall)
			want, rows := "chat tool tool text done", 2
			if answer == "deny" {
				want, rows = "chat text done", 3
			}
			if kinds(events) != want {
				t.Fatal(answer, kinds(events), events)
			}
			if n := len(e.rows(id)); n != rows {
				t.Fatal(answer, n)
			}
		}
	})

	t.Run("a new message while a step waits declines it and goes on", func(t *testing.T) {
		e := agentEnv(t)
		e.importTable()
		m := &scripted{steps: []func(AgentRequest) AgentMessage{
			call("run_column", `{"table": "Leads", "column": "Website"}`),
			func(req AgentRequest) AgentMessage {
				last := req.Messages[len(req.Messages)-1]
				if len(last.Results) != 1 || !last.Results[0].IsError || last.Text != "Actually, just count the rows" {
					t.Errorf("%+v", last)
				}
				return AgentMessage{Role: "assistant", Text: "3 rows."}
			},
		}}
		e.agentModel = m
		events := sse(t, e.call("POST", "/agent", map[string]any{"text": "Run the website column"}))
		if kinds(events) != "chat confirm done" {
			t.Fatal(kinds(events))
		}
		events = sse(t, e.call("POST", "/agent", map[string]any{"chat": events[0]["id"], "text": "Actually, just count the rows"}))
		if kinds(events) != "chat text done" {
			t.Fatal(kinds(events), events)
		}
	})

	t.Run("a tool's mistake goes back to the model to fix", func(t *testing.T) {
		e := agentEnv(t)
		m := &scripted{steps: []func(AgentRequest) AgentMessage{
			func(AgentRequest) AgentMessage {
				return AgentMessage{Role: "assistant", Text: "Looking.", Calls: []ToolCall{
					{ID: "a", Name: "read_rows", Input: json.RawMessage(`{"table": "Nope"}`)},
					{ID: "b", Name: "drop_everything", Input: json.RawMessage(`{}`)},
					{ID: "c", Name: "read_rows", Input: json.RawMessage(`{"limit": "lots"}`)},
				}}
			},
			func(req AgentRequest) AgentMessage {
				got := req.Messages[len(req.Messages)-1].Results
				for i, want := range []string{"Nope", "no tool named drop_everything", "invalid arguments"} {
					if len(got) != 3 || !got[i].IsError || !strings.Contains(got[i].Content, want) {
						t.Errorf("%d: %+v", i, got)
					}
				}
				return AgentMessage{Role: "assistant", Text: "There's no table called Nope."}
			},
		}}
		e.agentModel = m
		events := sse(t, e.call("POST", "/agent", map[string]any{"text": "Show me Nope"}))
		if kinds(events) != "chat text tool tool tool tool tool tool text done" {
			t.Fatal(kinds(events), events)
		}
		expectMatch(t, "failed tool", events[3], map[string]any{"name": "read_rows", "status": "error"})
	})

	t.Run("a turn stops after too many steps", func(t *testing.T) {
		e := agentEnv(t)
		m := &scripted{}
		for range MaxAgentSteps + 5 {
			m.steps = append(m.steps, call("list_tables", `{}`))
		}
		e.agentModel = m
		events := sse(t, e.call("POST", "/agent", map[string]any{"text": "Loop"}))
		last := events[len(events)-2]
		if last["type"] != "error" || !strings.Contains(last["error"].(string), fmt.Sprintf("%d steps", MaxAgentSteps)) || len(m.reqs) != MaxAgentSteps {
			t.Fatal(last, len(m.reqs))
		}
	})

	t.Run("a model error ends the turn with what went wrong", func(t *testing.T) {
		e := agentEnv(t)
		e.agentModel = &scripted{}
		events := sse(t, e.call("POST", "/agent", map[string]any{"text": "Hi"}))
		if kinds(events) != "chat error done" || !strings.Contains(events[1]["error"].(string), "ran out") {
			t.Fatal(events)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		e := newAppEnv(t, "", nil)
		e.agentModel = &scripted{}
		start := time.Now()
		res := e.call("POST", "/agent", map[string]any{"text": "Hi"})
		testutil.Within(t, "refusing without a key", time.Since(start), 50*time.Millisecond)
		if res.status != 400 || !strings.Contains(res.text, NoKeyMessage) {
			t.Fatal(res.status, res.text)
		}
		e = agentEnv(t)
		e.agentModel = &scripted{steps: []func(AgentRequest) AgentMessage{say("Hi.")}}
		for body, want := range map[string]string{
			`{}`:                               "400 write a message",
			`{"text": "  "}`:                   "400 write a message",
			`{"chat": "nope", "text": "Hi"}`:   "404 no such chat",
			`{"confirm": "maybe", "text": ""}`: "400 confirm is approve or deny",
		} {
			var b map[string]any
			_ = json.Unmarshal([]byte(body), &b)
			res := e.call("POST", "/agent", b)
			if got := fmt.Sprint(res.status, " ", res.obj()["error"]); !strings.HasPrefix(got, want) {
				t.Errorf("%s: %s", body, got)
			}
		}
		chat := sse(t, e.call("POST", "/agent", map[string]any{"text": "Hi"}))[0]["id"]
		if res := e.call("POST", "/agent", map[string]any{"chat": chat, "confirm": "approve"}); res.status != 409 || !strings.Contains(res.text, "nothing is waiting") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("one turn at a time in a chat", func(t *testing.T) {
		e := agentEnv(t)
		e.agentModel = &scripted{steps: []func(AgentRequest) AgentMessage{say("Hi.")}}
		chat := sse(t, e.call("POST", "/agent", map[string]any{"text": "Hi"}))[0]["id"]
		started, release := make(chan bool), make(chan bool)
		e.agentModel = &scripted{steps: []func(AgentRequest) AgentMessage{func(AgentRequest) AgentMessage {
			started <- true
			<-release
			return AgentMessage{Role: "assistant", Text: "Slow."}
		}}}
		done := make(chan response)
		go func() { done <- e.call("POST", "/agent", map[string]any{"chat": chat, "text": "Slow one"}) }()
		<-started
		res := e.call("POST", "/agent", map[string]any{"chat": chat, "text": "Again"})
		close(release)
		if res.status != 409 || !strings.Contains(res.text, "still answering") {
			t.Fatal(res.status, res.text)
		}
		if kinds(sse(t, <-done)) != "chat text done" {
			t.Fatal("the first turn didn't finish")
		}
	})
}

// Stop (the request ends) keeps the steps not yet run from running: the model hears they were stopped.
func TestAgentStop(t *testing.T) {
	e := agentEnv(t)
	ag := newAgent(&Ops{Store: e.store, Runner: e.runner, Bus: e.bus}, e.settings, nil)
	ctx, cancel := context.WithCancel(context.Background())
	m := &scripted{steps: []func(AgentRequest) AgentMessage{func(AgentRequest) AgentMessage {
		cancel() // the user pressed Stop while the model answered
		return AgentMessage{Role: "assistant", Calls: []ToolCall{{ID: "a", Name: "create_table", Input: json.RawMessage(`{"name": "Should not exist"}`)}}}
	}}}
	c, err := ag.begin("", "")
	if err != nil {
		t.Fatal(err)
	}
	var events []map[string]any
	start := time.Now()
	ag.turn(ctx, c, m, "Make a table", "", func(ev map[string]any) { events = append(events, ev) })
	testutil.Within(t, "a stopped turn", time.Since(start), 50*time.Millisecond)
	if n := len(must(e.store.ListTables())); n != 0 {
		t.Fatal("a step ran after Stop:", n)
	}
	last := c.messages[len(c.messages)-1]
	if len(last.Results) != 1 || !last.Results[0].IsError || !strings.Contains(last.Results[0].Content, "stopped") {
		t.Fatalf("%+v", c.messages)
	}
}

// The model is made once per key, so what it learns (a model that refuses thinking) lasts.
func TestAgentModelPerKey(t *testing.T) {
	made := 0
	mk := modelPerKey(func(key string) (AgentModel, error) { made++; return &scripted{}, nil })
	start := time.Now()
	a1, _ := mk("sk-1")
	a2, _ := mk("sk-1")
	b, _ := mk("sk-2")
	testutil.Within(t, "three lookups", time.Since(start), 5*time.Millisecond)
	if a1 != a2 || a1 == b || made != 2 {
		t.Fatal(made)
	}
}
