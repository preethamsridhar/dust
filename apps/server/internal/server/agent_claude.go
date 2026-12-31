package server

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// claudeAgent is the in-app agent's model: Claude, with adaptive thinking, through the Messages API.
type claudeAgent struct {
	client anthropic.Client
	// noThinking holds the models that refused adaptive thinking.
	noThinking sync.Map

	mu        sync.Mutex
	toolsFor  []*toolDef
	toolParam []anthropic.ToolUnionParam
}

// agentMaxTokens bounds one step: room for thinking, a short answer and a few tool calls.
const agentMaxTokens = 16_000

// NewClaudeAgent uses apiKey, or without one ANTHROPIC_API_KEY. Extra options are for tests.
func NewClaudeAgent(apiKey string, opts ...option.RequestOption) (AgentModel, error) {
	if apiKey != "" {
		opts = append([]option.RequestOption{option.WithAPIKey(apiKey)}, opts...)
	}
	return &claudeAgent{client: anthropic.NewClient(opts...)}, nil
}

// tools is Dust's tools as Claude takes them, built once for the same list.
func (c *claudeAgent) tools(defs []*toolDef) []anthropic.ToolUnionParam {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.toolsFor) == len(defs) && (len(defs) == 0 || &c.toolsFor[0] == &defs[0]) {
		return c.toolParam
	}
	out := make([]anthropic.ToolUnionParam, 0, len(defs))
	for _, d := range defs {
		raw, _ := json.Marshal(d.Input)
		var schema map[string]any
		_ = json.Unmarshal(raw, &schema)
		in := anthropic.ToolInputSchemaParam{Properties: schema["properties"], ExtraFields: map[string]any{}}
		if req, ok := schema["required"].([]any); ok {
			for _, r := range req {
				if s, ok := r.(string); ok {
					in.Required = append(in.Required, s)
				}
			}
		}
		for k, v := range schema {
			if k != "type" && k != "properties" && k != "required" {
				in.ExtraFields[k] = v
			}
		}
		out = append(out, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{Name: d.Name, Description: anthropic.String(d.Desc), InputSchema: in}})
	}
	c.toolsFor, c.toolParam = defs, out
	return out
}

func (c *claudeAgent) Step(ctx context.Context, req AgentRequest) (AgentMessage, error) {
	var msgs []anthropic.MessageParam
	for _, m := range req.Messages {
		if m.Role == "assistant" {
			if native, ok := m.native.(anthropic.MessageParam); ok {
				msgs = append(msgs, native)
				continue
			}
			var blocks []anthropic.ContentBlockParamUnion
			if m.Text != "" {
				blocks = append(blocks, anthropic.NewTextBlock(m.Text))
			}
			for _, call := range m.Calls {
				blocks = append(blocks, anthropic.NewToolUseBlock(call.ID, rawInput(call.Input), call.Name))
			}
			if len(blocks) > 0 {
				msgs = append(msgs, anthropic.NewAssistantMessage(blocks...))
			}
			continue
		}
		var blocks []anthropic.ContentBlockParamUnion
		for _, r := range m.Results {
			blocks = append(blocks, anthropic.NewToolResultBlock(r.ID, r.Content, r.IsError))
		}
		if m.Text != "" {
			blocks = append(blocks, anthropic.NewTextBlock(m.Text))
		}
		if len(blocks) > 0 {
			msgs = append(msgs, anthropic.NewUserMessage(blocks...))
		}
	}
	params := anthropic.MessageNewParams{
		Model:     anthropic.Model(req.Model),
		MaxTokens: agentMaxTokens,
		// The instructions and tools are the same every step: cached, they cost a tenth.
		System:   []anthropic.TextBlockParam{{Text: req.System, CacheControl: anthropic.NewCacheControlEphemeralParam()}},
		Tools:    c.tools(req.Tools),
		Messages: msgs,
	}
	if _, refused := c.noThinking.Load(req.Model); !refused {
		params.Thinking = anthropic.ThinkingConfigParamUnion{OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{}}
	}
	send := func() (*anthropic.Message, error) {
		// First without the SDK's retries (a missing key would be retried like a network error).
		msg, err := c.client.Messages.New(ctx, params, option.WithMaxRetries(0))
		if err != nil && retryable(err) && ctx.Err() == nil {
			msg, err = c.client.Messages.New(ctx, params)
		}
		return msg, ExplainAuthError(err)
	}
	msg, err := send()
	if err != nil && refusesThinking(err) && ctx.Err() == nil && params.Thinking.OfAdaptive != nil {
		c.noThinking.Store(req.Model, true)
		params.Thinking = anthropic.ThinkingConfigParamUnion{}
		msg, err = send()
	}
	if err != nil {
		return AgentMessage{}, err
	}
	out := AgentMessage{Role: "assistant", native: msg.ToParam()}
	var texts []string
	for _, block := range msg.Content {
		switch b := block.AsAny().(type) {
		case anthropic.TextBlock:
			texts = append(texts, b.Text)
		case anthropic.ToolUseBlock:
			out.Calls = append(out.Calls, ToolCall{ID: b.ID, Name: b.Name, Input: b.Input})
		}
	}
	out.Text = strings.Join(texts, "\n\n")
	switch msg.StopReason {
	case anthropic.StopReasonRefusal:
		return AgentMessage{}, errors.New("Claude declined to help with this: try asking differently")
	case anthropic.StopReasonMaxTokens:
		if len(out.Calls) > 0 {
			return AgentMessage{}, errors.New("Claude's answer was cut off: ask for one thing at a time")
		}
	}
	return out, nil
}
