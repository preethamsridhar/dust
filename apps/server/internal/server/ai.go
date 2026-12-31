package server

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"
)

// ResearchRequest is one AI cell.
type ResearchRequest struct {
	Prompt    string
	WebSearch bool
	Model     string
	Effort    string // low, medium, high or ""
	// Reasoning asks for the model's summarized thinking, kept with the cell.
	Reasoning bool
	// System replaces the cell-filling instructions (the formula helper brings its own).
	System string
}

// ResearchResult is the model's answer, the pages it cited and, when asked for, how it got there.
type ResearchResult struct {
	Text      string
	Sources   []string
	Reasoning string
}

// MaxReasoning is how many characters of reasoning a cell keeps; longer reasoning ends in "…".
const MaxReasoning = 4000

// Researcher fills an AI cell. The ctx ends when the run is stopped.
type Researcher interface {
	Research(ctx context.Context, req ResearchRequest) (ResearchResult, error)
}

const researchSystem = `You fill in one cell of a sales research spreadsheet.
Answer with only the value for the cell: no preamble, no restating the question, no markdown headings.
Keep it short (a phrase or one to three sentences) unless the request asks for more.
If you can't find a reliable answer, reply exactly: Not found
Never invent people, numbers, emails or URLs.`

// NoKeyMessage tells a spreadsheet user how to give Dust an Anthropic key.
const NoKeyMessage = "No Anthropic API key: add one in Settings or set ANTHROPIC_API_KEY"

var credentialsError = regexp.MustCompile(`(?i)no anthropic credentials|resolve authentication method|apiKey|authToken|x-api-key`)

// ExplainAuthError turns the SDK's credential errors into something a spreadsheet user can act on,
// and passes other errors through unchanged.
func ExplainAuthError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusUnauthorized:
			return errors.New("Anthropic rejected the API key: check it in Settings")
		case http.StatusForbidden:
			return errors.New("This Anthropic key can't use that model")
		}
		return err
	}
	if credentialsError.MatchString(err.Error()) {
		return errors.New(NoKeyMessage)
	}
	return err
}

// ClaudeResearcher answers with Claude, optionally searching the web.
type ClaudeResearcher struct {
	client anthropic.Client
	// noThinking holds the models that refused adaptive thinking: their cells are asked without it.
	noThinking sync.Map
}

// NewClaudeResearcher uses apiKey, or without one ANTHROPIC_API_KEY. Extra options are for tests.
func NewClaudeResearcher(apiKey string, opts ...option.RequestOption) (*ClaudeResearcher, error) {
	if apiKey != "" {
		opts = append([]option.RequestOption{option.WithAPIKey(apiKey)}, opts...)
	}
	return &ClaudeResearcher{client: anthropic.NewClient(opts...)}, nil
}

// Research asks Claude for one cell.
func (r *ClaudeResearcher) Research(ctx context.Context, req ResearchRequest) (ResearchResult, error) {
	messages := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(req.Prompt))}
	params := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(req.Model),
		MaxTokens: 16000,
		System:    []anthropic.BetaTextBlockParam{{Text: cmp.Or(req.System, researchSystem)}},
		// Retry a safety decline on another model instead of failing the cell.
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()},
	}
	if req.WebSearch {
		params.Tools = []anthropic.BetaToolUnionParam{{OfWebSearchTool20260318: &anthropic.BetaWebSearchTool20260318Param{MaxUses: param.NewOpt[int64](5)}}}
	}
	reasoning := req.Reasoning
	if _, refused := r.noThinking.Load(req.Model); refused {
		reasoning = false
	}
	if reasoning {
		params.Thinking = anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{Display: anthropic.BetaThinkingConfigAdaptiveDisplaySummarized}}
	}
	if req.Effort != "" {
		params.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(req.Effort)}
	}
	send := func() (*anthropic.BetaMessage, error) {
		params.Messages = messages
		// First try without the SDK's retries: it reports a missing key from inside its HTTP
		// stack, so it would back off and retry that (about 1.3 s per cell) like a network error.
		msg, err := r.client.Beta.Messages.New(ctx, params, option.WithMaxRetries(0))
		if err != nil && retryable(err) && ctx.Err() == nil {
			msg, err = r.client.Beta.Messages.New(ctx, params)
		}
		return msg, ExplainAuthError(err)
	}
	msg, err := send()
	// An older model may not take adaptive thinking: ask again without it, and remember the model.
	if reasoning && refusesThinking(err) && ctx.Err() == nil {
		r.noThinking.Store(req.Model, true)
		params.Thinking = anthropic.BetaThinkingConfigParamUnion{}
		msg, err = send()
	}
	// Server tools can pause a long turn; send it back unchanged to resume.
	for i := 0; err == nil && i < 5 && msg.StopReason == anthropic.BetaStopReasonPauseTurn; i++ {
		if msg.Container.ID != "" {
			params.Container = anthropic.BetaMessageNewParamsContainerUnion{OfString: param.NewOpt(msg.Container.ID)}
		}
		messages = append(messages, msg.ToParam())
		msg, err = send()
	}
	if err != nil {
		return ResearchResult{}, err
	}
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return ResearchResult{}, errors.New("the model declined this request")
	case anthropic.BetaStopReasonPauseTurn:
		return ResearchResult{}, errors.New("research did not finish")
	}
	var text, thinking strings.Builder
	sources := []string{}
	seen := map[string]bool{}
	for _, b := range msg.Content {
		if b.Type == "thinking" && req.Reasoning && strings.TrimSpace(b.Thinking) != "" {
			if thinking.Len() > 0 {
				thinking.WriteString("\n\n")
			}
			thinking.WriteString(strings.TrimSpace(b.Thinking))
		}
		if b.Type != "text" {
			continue
		}
		text.WriteString(b.Text)
		for _, c := range b.Citations {
			if webURL(c.URL) && !seen[c.URL] && len(sources) < 5 {
				seen[c.URL] = true
				sources = append(sources, c.URL)
			}
		}
	}
	return ResearchResult{Text: strings.TrimSpace(text.String()), Sources: sources, Reasoning: ellipsize(thinking.String(), MaxReasoning)}, nil
}

// retryable says whether a failed request is worth the SDK's retries: an overload, a rate limit,
// a server error or a network failure, but never missing credentials or another 4xx.
func retryable(err error) bool {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		s := apiErr.StatusCode
		return s == http.StatusRequestTimeout || s == http.StatusConflict || s == http.StatusTooManyRequests || s >= 500
	}
	return !credentialsError.MatchString(err.Error())
}

// ellipsize cuts s to at most n characters, ending a cut one with "…".
func ellipsize(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimRight(string(r[:n]), " \n") + "…"
}

// refusesThinking is true for a 400 that is about the thinking setting.
func refusesThinking(err error) bool {
	var apiErr *anthropic.Error
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusBadRequest && strings.Contains(strings.ToLower(apiErr.Error()), "thinking")
}

// webURL is whether s is an http(s) address: a source is shown as a link, and a javascript: or data:
// one would run script when clicked.
func webURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
