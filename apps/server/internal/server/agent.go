package server

// The in-app agent: a chat with Claude that works through the same tools as the MCP server. Steps
// that delete or merge, spend money or reach outside Dust wait for the user's yes.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// MaxAgentSteps is how many times one turn may ask the model before it stops to let the user decide.
const MaxAgentSteps = 12

const (
	// maxToolResult is how much of a tool's answer the model sees.
	maxToolResult = 40_000
	// maxHistory is how much of a chat (in characters) is sent; older turns go first.
	maxHistory = 600_000
	// maxAgentChats is how many chats are kept (in memory); the least recently used goes first.
	maxAgentChats = 200
	// agentChatIdle is how long an untouched chat is kept.
	agentChatIdle = 24 * time.Hour
)

const agentSystem = `You are the assistant inside Dust, which the user is looking at right now.

` + mcpInstructions + `

Work with the tools rather than describing what the user could do. Read before you write: find the
table, look at its columns and a few rows, then act. Never invent people, companies, emails or
numbers: everything you report comes from a tool's answer.

Some steps wait for the user to approve them (deleting or merging rows, running columns that call
outside services, searching providers, sending, syncing, exporting and warehouse queries). Ask for
them directly: Dust shows the user what you want to run and asks. If the user declines, don't try
again unless they ask.

Answer briefly, in plain sentences: what you did, what you found, and what to do next if anything.
Name tables and columns as the user sees them. No markdown headings or tables.`

// AgentModel takes one step of a chat: given everything so far, the assistant's next message.
type AgentModel interface {
	Step(ctx context.Context, req AgentRequest) (AgentMessage, error)
}

// AgentRequest is one step: the model to ask, the instructions, the tools and the chat so far.
type AgentRequest struct {
	Model    string
	System   string
	Tools    []*toolDef
	Messages []AgentMessage
}

// AgentMessage is one message of a chat. The user's carry what they wrote and what the tools
// returned; the assistant's what it said and the tools it wants run.
type AgentMessage struct {
	Role    string // user or assistant
	Text    string
	Calls   []ToolCall
	Results []ToolResult
	// native is the model's own form of an assistant message (with its thinking), sent back unchanged.
	native any
}

// ToolCall is a tool the model wants run.
type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// ToolResult is what a tool returned, or why it didn't run.
type ToolResult struct {
	ID      string
	Content string
	IsError bool
}

type agentChat struct {
	id       string
	messages []AgentMessage
	// pending is the calls of the last assistant message still to run, the first waiting for the user.
	pending *agentPending
	busy    bool
	used    time.Time
	// unattended is set for a scheduled task's run: no one is there to say yes, so a step that
	// would wait runs only if the task allows it, and is refused otherwise.
	unattended *unattendedRun
}

type unattendedRun struct {
	allowed  map[string]bool
	maxSteps int
}

type agentPending struct {
	calls   []ToolCall
	results []ToolResult
}

type agent struct {
	settings *Settings
	model    func(apiKey string) (AgentModel, error)
	tools    []*toolDef
	byName   map[string]*toolDef

	mu    sync.Mutex
	chats map[string]*agentChat
}

func newAgent(ops *Ops, settings *Settings, model func(string) (AgentModel, error)) *agent {
	ag := &agent{settings: settings, model: model, tools: dustTools(ops, settings), byName: map[string]*toolDef{}, chats: map[string]*agentChat{}}
	for _, d := range ag.tools {
		ag.byName[d.Name] = d
	}
	return ag
}

// needsApproval is whether the user says yes before a tool runs: it deletes or merges, spends money
// or reaches outside Dust, or approves changes (which can reach a CRM).
func needsApproval(d *toolDef) bool {
	if d.Ann == nil || d.Ann.ReadOnlyHint {
		return false
	}
	if d.Ann.DestructiveHint != nil && *d.Ann.DestructiveHint || d.Ann.OpenWorldHint != nil && *d.Ann.OpenWorldHint {
		return true
	}
	return d.Name == "review_proposals"
}

// begin takes a chat for one turn (a new one when id is ""), or says why not.
func (ag *agent) begin(id, confirm string) (*agentChat, error) {
	ag.mu.Lock()
	defer ag.mu.Unlock()
	now := time.Now()
	if id == "" {
		for k, c := range ag.chats {
			if !c.busy && now.Sub(c.used) > agentChatIdle {
				delete(ag.chats, k)
			}
		}
		for len(ag.chats) >= maxAgentChats {
			var oldest *agentChat
			for _, c := range ag.chats {
				if !c.busy && (oldest == nil || c.used.Before(oldest.used)) {
					oldest = c
				}
			}
			if oldest == nil {
				return nil, httpErr(503, "too many chats are answering at once: try again in a moment")
			}
			delete(ag.chats, oldest.id)
		}
		b := make([]byte, 12)
		_, _ = rand.Read(b)
		c := &agentChat{id: "chat_" + hex.EncodeToString(b)}
		ag.chats[c.id] = c
		id = c.id
	}
	c := ag.chats[id]
	switch {
	case c == nil:
		return nil, httpErr(404, "no such chat: it may have ended when Dust restarted; start a new one")
	case c.busy:
		return nil, httpErr(409, "Dust is still answering in this chat: wait for it, or stop it")
	case confirm != "" && c.pending == nil:
		return nil, httpErr(409, "nothing is waiting for approval in this chat")
	}
	c.busy, c.used = true, now
	return c, nil
}

func (ag *agent) end(c *agentChat) {
	ag.mu.Lock()
	defer ag.mu.Unlock()
	c.busy, c.used = false, time.Now()
}

type emitter func(ev map[string]any)

// turn answers one message or approval: it runs what was waiting, then asks the model and runs its
// tools until it answers, needs the user's yes, or has taken MaxAgentSteps steps.
func (ag *agent) turn(ctx context.Context, c *agentChat, model AgentModel, text, confirm string, emit emitter) {
	var results []ToolResult
	if p := c.pending; p != nil {
		c.pending = nil
		results = p.results
		for i, call := range p.calls {
			switch {
			case i == 0 && confirm == "approve":
				results = append(results, ag.run(ctx, call, emit))
			case i == 0 && confirm == "deny" || confirm == "":
				results = append(results, ToolResult{ID: call.ID, IsError: true, Content: "The user declined this step. Don't try it again unless they ask."})
			default:
				if ag.waits(c, p.calls[i:], results, emit) {
					return
				}
				results = append(results, ag.run(ctx, call, emit))
			}
		}
	}
	ag.addUser(c, AgentMessage{Role: "user", Text: text, Results: results})
	for step := 0; ; step++ {
		system := agentSystem
		if u := c.unattended; u != nil {
			if step == u.maxSteps {
				emit(map[string]any{"type": "error", "error": fmt.Sprintf("Stopped after %d steps.", u.maxSteps)})
				return
			}
			system += taskSystem
		} else if step == MaxAgentSteps {
			emit(map[string]any{"type": "error", "error": fmt.Sprintf("Stopped after %d steps: say \"go on\" to let it continue.", MaxAgentSteps)})
			return
		}
		reply, err := model.Step(ctx, AgentRequest{Model: ag.settings.AIModel(), System: system, Tools: ag.tools, Messages: trimHistory(c.messages)})
		if err != nil {
			emit(map[string]any{"type": "error", "error": err.Error()})
			return
		}
		reply.Role, reply.Results = "assistant", nil
		c.messages = append(c.messages, reply)
		if strings.TrimSpace(reply.Text) != "" {
			emit(map[string]any{"type": "text", "text": strings.TrimSpace(reply.Text)})
		}
		if len(reply.Calls) == 0 {
			return
		}
		var results []ToolResult
		for i, call := range reply.Calls {
			if ag.waits(c, reply.Calls[i:], results, emit) {
				return
			}
			if r, refused := ag.refuse(c, call, emit); refused {
				results = append(results, r)
				continue
			}
			results = append(results, ag.run(ctx, call, emit))
		}
		ag.addUser(c, AgentMessage{Role: "user", Results: results})
	}
}

// waits is whether the first of calls needs the user's yes; if so it is kept, and the user asked.
func (ag *agent) waits(c *agentChat, calls []ToolCall, results []ToolResult, emit emitter) bool {
	d := ag.byName[calls[0].Name]
	if d == nil || !needsApproval(d) || c.unattended != nil {
		return false
	}
	c.pending = &agentPending{calls: calls, results: results}
	emit(map[string]any{"type": "confirm", "id": calls[0].ID, "name": d.Name, "title": d.Title, "input": rawInput(calls[0].Input)})
	return true
}

// addUser adds a user message, joining it to the last one if that is the user's too (a turn that
// ended in an error), so the roles keep alternating.
func (ag *agent) addUser(c *agentChat, m AgentMessage) {
	if n := len(c.messages); n > 0 && c.messages[n-1].Role == "user" {
		last := &c.messages[n-1]
		last.Results = append(last.Results, m.Results...)
		last.Text = strings.TrimSpace(last.Text + "\n\n" + m.Text)
		return
	}
	c.messages = append(c.messages, m)
}

func rawInput(in json.RawMessage) json.RawMessage {
	if len(in) == 0 || !json.Valid(in) {
		return json.RawMessage(`{}`)
	}
	return in
}

// run runs one tool call, telling the user as it starts and ends.
func (ag *agent) run(ctx context.Context, call ToolCall, emit emitter) ToolResult {
	if ctx.Err() != nil {
		return ToolResult{ID: call.ID, IsError: true, Content: "The user stopped the chat before this step ran."}
	}
	d := ag.byName[call.Name]
	title := call.Name
	if d != nil {
		title = d.Title
	}
	emit(map[string]any{"type": "tool", "id": call.ID, "name": call.Name, "title": title, "input": rawInput(call.Input), "status": "running"})
	var text string
	err := fmt.Errorf("there's no tool named %s", call.Name)
	if d != nil {
		text, err = d.call(ctx, call.Input)
	}
	if err != nil {
		emit(map[string]any{"type": "tool", "id": call.ID, "name": call.Name, "title": title, "status": "error", "error": err.Error()})
		return ToolResult{ID: call.ID, Content: err.Error(), IsError: true}
	}
	emit(map[string]any{"type": "tool", "id": call.ID, "name": call.Name, "title": title, "status": "done"})
	if len(text) > maxToolResult {
		text = text[:maxToolResult] + fmt.Sprintf("\n[cut: the answer was %d characters; ask for fewer rows or columns]", len(text))
	}
	return ToolResult{ID: call.ID, Content: text}
}

// trimHistory drops the oldest turns while the chat is longer than maxHistory, cutting only where
// the user wrote something new, so every tool call keeps its result.
func trimHistory(msgs []AgentMessage) []AgentMessage {
	size := func(m AgentMessage) int {
		n := len(m.Text)
		for _, c := range m.Calls {
			n += len(c.Input)
		}
		for _, r := range m.Results {
			n += len(r.Content)
		}
		return n
	}
	total := 0
	for _, m := range msgs {
		total += size(m)
	}
	for total > maxHistory {
		cut := -1
		for i := 1; i < len(msgs); i++ {
			if msgs[i].Role == "user" && msgs[i].Text != "" && len(msgs[i].Results) == 0 {
				cut = i
				break
			}
		}
		if cut < 0 {
			break
		}
		for _, m := range msgs[:cut] {
			total -= size(m)
		}
		msgs = msgs[cut:]
	}
	return msgs
}

// serveAgent is POST /api/agent {chat?, text?, confirm?: approve|deny}: one turn, streamed as
// server-sent events (chat, text, tool, confirm, error, done).
func (a *app) serveAgent(w http.ResponseWriter, r *http.Request) error {
	if hidden, err := a.hiddenTables(principalOf(r)); err != nil || len(hidden) > 0 {
		return errAskDustOff
	}
	body, err := ReadJSON(r, false)
	if err != nil {
		return err
	}
	key := a.Settings.AnthropicKey()
	if key == "" {
		return httpErr(400, "%s", NoKeyMessage)
	}
	chatID, _ := body["chat"].(string)
	text, _ := body["text"].(string)
	confirm, _ := body["confirm"].(string)
	text = strings.TrimSpace(text)
	if confirm != "" && confirm != "approve" && confirm != "deny" {
		return httpErr(400, "confirm is approve or deny")
	}
	if confirm == "" && text == "" {
		return httpErr(400, "write a message")
	}
	if len(text) > 20_000 {
		return httpErr(400, "the message is too long: at most 20,000 characters")
	}
	// What "this table" means: the table the user is looking at, if it still exists.
	if id, _ := body["table"].(string); id != "" && text != "" {
		if t, err := a.Store.GetTable(id); err == nil && t != nil {
			text += fmt.Sprintf("\n\n(The user is looking at the table %q: in tools use its id, %s.)", t.Name, t.ID)
		}
	}
	model, err := a.agent.model(key)
	if err != nil {
		return httpErr(400, "%s", err.Error())
	}
	c, err := a.agent.begin(chatID, confirm)
	if err != nil {
		return err
	}
	defer a.agent.end(c)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	var mu sync.Mutex
	rc := http.NewResponseController(w)
	write := func(s string) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = fmt.Fprint(w, s)
		_ = rc.Flush()
	}
	emit := func(ev map[string]any) {
		raw, _ := json.Marshal(ev)
		write("data: " + string(raw) + "\n\n")
	}
	// A comment every 15 seconds keeps proxies from closing the stream while a tool runs.
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				write(": still working\n\n")
			}
		}
	}()
	emit(map[string]any{"type": "chat", "id": c.id})
	a.agent.turn(r.Context(), c, model, text, confirm, emit)
	emit(map[string]any{"type": "done"})
	return nil
}

// modelPerKey makes the model once per Anthropic key and keeps it, so what it learns lasts.
func modelPerKey(make func(string) (AgentModel, error)) func(string) (AgentModel, error) {
	var mu sync.Mutex
	var lastKey string
	var last AgentModel
	return func(key string) (AgentModel, error) {
		mu.Lock()
		defer mu.Unlock()
		if last != nil && key == lastKey {
			return last, nil
		}
		m, err := make(key)
		if err == nil {
			last, lastKey = m, key
		}
		return m, err
	}
}

// taskSystem is added to the instructions when a scheduled task runs.
const taskSystem = `

This is a scheduled task: no one is watching, and no one can answer a question or approve a step.
Do what the task asks with the tools, then end with a short report of what you did and found. A
step the task isn't allowed to take is refused: say what you would have done, and go on with the
rest.`

// refuse is whether an unattended run may not take this step, and the answer the model gets.
func (ag *agent) refuse(c *agentChat, call ToolCall, emit emitter) (ToolResult, bool) {
	d := ag.byName[call.Name]
	if c.unattended == nil || d == nil || !needsApproval(d) || c.unattended.allowed[d.Name] {
		return ToolResult{}, false
	}
	why := "This scheduled task isn't allowed to " + strings.ToLower(d.Title[:1]) + d.Title[1:] + ": allow it in the task, or ask in Ask Dust."
	emit(map[string]any{"type": "tool", "id": call.ID, "name": d.Name, "title": d.Title, "input": rawInput(call.Input), "status": "refused", "error": why})
	return ToolResult{ID: call.ID, IsError: true, Content: why}, true
}
