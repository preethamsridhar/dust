package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
)

// ResultCache keeps provider answers so the same lookup isn't paid for twice.
type ResultCache interface {
	Get(key string) (ProviderResult, bool)
	Set(key string, v ProviderResult)
}

// WaterfallOptions is one enrichment of one row.
type WaterfallOptions struct {
	Recipe        string
	Output        string
	Input         map[string]string
	Providers     []string
	MinConfidence *float64
	PC            *ProviderContext
	// Registry defaults to the built-in providers.
	Registry map[string]Provider
	Cache    ResultCache
	Limiter  Limiter
	// Retries for rate limits, timeouts and 5xx (default 2); Backoff doubles per retry (default 500ms).
	Retries *int
	Backoff time.Duration
	Sleep   func(ctx context.Context, d time.Duration) error
	Now     func() time.Time
	// Gate, when set, is asked before each paid call (a provider that needs a key, answer not
	// cached). It returns false to skip the call and stop the waterfall, or done, which must be
	// told what the call spent. A credit budget uses it to stop between two paid calls.
	Gate func(ctx context.Context, provider string) (done func(credits float64), ok bool)
}

const maxRetryWait = 15 * time.Second

// WaterfallResult is what the waterfall found for a row.
type WaterfallResult struct {
	Value         string
	Provider      string
	Confidence    *float64
	LowConfidence bool
	Attempts      []Attempt
	Credits       float64
	// Error is set when the row can't be enriched (missing inputs) or every provider failed.
	Error string
	// Fields are the answer's other non-empty fields (a person's company domain beside their
	// company's name, say): champion tracking reads them.
	Fields map[string]string
}

// otherFields is a result's non-empty fields besides output, or nil.
func otherFields(all map[string]string, output string) map[string]string {
	var out map[string]string
	for k, v := range all {
		if k == output || v == "" {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[k] = v
	}
	return out
}

// CacheKey identifies a provider answer: provider, recipe and the recipe's inputs, normalized.
// Same text as the TypeScript server's key, so existing cache rows are reused.
func CacheKey(providerID, recipe string, input map[string]string) string {
	spec := [][2]string{}
	for _, in := range Recipes[recipe].Inputs {
		spec = append(spec, [2]string{in.Name, strings.ToLower(strings.TrimSpace(input[in.Name]))})
	}
	return providerID + ":" + recipe + ":" + JSONString(spec)
}

// JSONString encodes v like JavaScript's JSON.stringify: no HTML escaping, no trailing newline.
func JSONString(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// MissingInputs lists the labels of required inputs that are blank.
func MissingInputs(recipe string, input map[string]string) []string {
	var out []string
	for _, in := range Recipes[recipe].Inputs {
		if in.Required && strings.TrimSpace(input[in.Name]) == "" {
			out = append(out, in.Label)
		}
	}
	return out
}

func withRetries(ctx context.Context, o *WaterfallOptions, fn func() error) error {
	retries := 2
	if o.Retries != nil {
		retries = *o.Retries
	}
	base := o.Backoff
	if base == 0 {
		base = 500 * time.Millisecond
	}
	sleep := o.Sleep
	if sleep == nil {
		sleep = SleepCtx
	}
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil {
			return nil
		}
		var pe *ProviderError
		if !errors.As(err, &pe) || !pe.Retryable || attempt >= retries || ctx.Err() != nil {
			return err
		}
		wait := pe.RetryAfter
		if wait == 0 {
			wait = base * time.Duration(math.Pow(2, float64(attempt)))
		}
		if wait > maxRetryWait {
			wait = maxRetryWait
		}
		_ = sleep(ctx, wait)
		if ctx.Err() != nil {
			return err
		}
	}
}

// RunWaterfall tries providers in order and stops at the first that returns the wanted field
// with enough confidence. Free and cheap sources go first, so paid credits are only spent on
// rows they couldn't answer.
func RunWaterfall(ctx context.Context, o WaterfallOptions) WaterfallResult {
	registry := o.Registry
	if registry == nil {
		registry = Providers
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	min := Recipes[o.Recipe].MinConfidence
	if o.MinConfidence != nil {
		min = *o.MinConfidence
	}
	input := make(map[string]string, len(o.Input))
	for k, v := range o.Input {
		input[k] = strings.TrimSpace(v)
	}
	if missing := MissingInputs(o.Recipe, input); len(missing) > 0 {
		return WaterfallResult{Attempts: []Attempt{}, Error: "missing input: " + strings.Join(missing, ", ")}
	}

	attempts := []Attempt{}
	credits := 0.0
	var fallback *WaterfallResult
	ms := func(start time.Time) float64 {
		return math.Round(float64(now().Sub(start)) / float64(time.Millisecond))
	}

	for _, id := range o.Providers {
		if ctx.Err() != nil {
			break
		}
		p, ok := registry[id]
		if !ok || !p.Info().Supports(o.Recipe) {
			attempts = append(attempts, Attempt{Provider: id, Outcome: "skipped", Note: "doesn't support this enrichment"})
			continue
		}
		if p.Info().KeyEnv != "" && o.PC.Keys[id] == "" {
			attempts = append(attempts, Attempt{Provider: id, Outcome: "skipped", Note: "no API key"})
			continue
		}
		key := CacheKey(id, o.Recipe, input)
		start := now()
		var res ProviderResult
		cached := false
		if o.Cache != nil {
			res, cached = o.Cache.Get(key)
		}
		if !cached {
			var done func(float64)
			if o.Gate != nil && p.Info().KeyEnv != "" {
				d, ok := o.Gate(ctx, id)
				if !ok {
					attempts = append(attempts, Attempt{Provider: id, Outcome: "skipped", Note: "the column's credit budget is used up"})
					break
				}
				done = d
			}
			err := withRetries(ctx, &o, func() error {
				call := func() error {
					var err error
					res, err = p.Run(ctx, o.Recipe, input, o.PC)
					return err
				}
				if o.Limiter != nil {
					return o.Limiter(ctx, id, call)
				}
				return call()
			})
			if done != nil {
				spent := 0.0
				if err == nil {
					spent = res.Credits
				}
				done(spent)
			}
			if err != nil {
				attempts = append(attempts, Attempt{Provider: id, Outcome: "error", Ms: ms(start), Note: err.Error()})
				continue
			}
			if o.Cache != nil {
				o.Cache.Set(key, res)
			}
			credits += res.Credits
		}
		spent := res.Credits
		if cached {
			spent = 0
		}
		value := res.Fields[o.Output]
		if value == "" {
			attempts = append(attempts, Attempt{Provider: id, Outcome: "miss", Ms: ms(start), Cached: cached, Credits: spent})
			continue
		}
		if res.Confidence != nil && *res.Confidence < min {
			attempts = append(attempts, Attempt{Provider: id, Outcome: "low_confidence", Ms: ms(start), Cached: cached, Credits: spent, Confidence: res.Confidence})
			if fallback == nil || *res.Confidence > conf(fallback.Confidence) {
				fallback = &WaterfallResult{Value: value, Provider: id, Confidence: res.Confidence, Fields: otherFields(res.Fields, o.Output)}
			}
			continue
		}
		attempts = append(attempts, Attempt{Provider: id, Outcome: "hit", Ms: ms(start), Cached: cached, Credits: spent, Confidence: res.Confidence})
		return WaterfallResult{Value: value, Provider: id, Confidence: res.Confidence, Attempts: attempts, Credits: credits, Fields: otherFields(res.Fields, o.Output)}
	}

	if fallback != nil {
		fallback.LowConfidence, fallback.Attempts, fallback.Credits = true, attempts, credits
		return *fallback
	}
	allFailed, anyError := len(attempts) > 0, false
	for _, a := range attempts {
		allFailed = allFailed && (a.Outcome == "error" || a.Outcome == "skipped")
		anyError = anyError || a.Outcome == "error"
	}
	out := WaterfallResult{Attempts: attempts, Credits: credits}
	if allFailed {
		out.Error = "no provider available: add an API key in Settings"
		if anyError {
			out.Error = "every provider failed"
			// One reason for all of them (an input no provider accepts, say): say it.
			reason := ""
			for _, a := range attempts {
				if a.Outcome != "error" {
					continue
				}
				if reason == "" {
					reason = a.Note
				} else if a.Note != reason {
					reason = ""
					break
				}
			}
			if reason != "" {
				out.Error += ": " + reason
			}
		}
	}
	return out
}

func conf(c *float64) float64 {
	if c == nil {
		return 0
	}
	return *c
}
