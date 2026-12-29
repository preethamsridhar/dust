package core

import (
	"context"
	"net/http"
	"time"
)

// ProviderResult is what one provider found. Fields missing or empty mean not found.
type ProviderResult struct {
	Fields     map[string]string `json:"fields"`
	Confidence *float64          `json:"confidence,omitempty"`
	Credits    float64           `json:"credits"`
}

// MX is one mail exchanger of a domain.
type MX struct {
	Exchange string `json:"exchange"`
	Priority int    `json:"priority"`
}

// ProviderContext is what a provider call may use.
type ProviderContext struct {
	// Fetch sends one request and never follows redirects (callers that do check each hop).
	// Nil means a real HTTP client. Tests pass a fake.
	Fetch func(req *http.Request) (*http.Response, error)
	// Keys are API keys by provider id.
	Keys map[string]string
	// ResolveMx looks up a domain's mail exchangers.
	ResolveMx func(ctx context.Context, domain string) ([]MX, error)
	// ResolveHost returns every address a host resolves to, to refuse private networks.
	ResolveHost func(ctx context.Context, host string) ([]string, error)
	// Timeout per request; 0 means the provider's default.
	Timeout time.Duration
	// Sleep waits between polls of an asynchronous API; nil means a timer that stops when ctx ends.
	Sleep func(ctx context.Context, d time.Duration) error
}

// Provider is one data source.
type Provider interface {
	Info() ProviderInfo
	Run(ctx context.Context, recipe string, input map[string]string, pc *ProviderContext) (ProviderResult, error)
}

// ProviderInfo describes a provider.
type ProviderInfo struct {
	ID          string
	Name        string
	Description string
	// KeyEnv is the env var holding its key; empty for free sources that need none.
	KeyEnv    string
	SignupURL string
	Recipes   []string
}

// Supports reports whether the provider can run a recipe.
func (p ProviderInfo) Supports(recipe string) bool {
	for _, r := range p.Recipes {
		if r == recipe {
			return true
		}
	}
	return false
}

// ProviderError is a failure that is the provider's fault or ours, as opposed to "not found".
type ProviderError struct {
	Message   string
	Status    int
	Retryable bool
	// RetryAfter comes from a Retry-After header, when the provider sent one.
	RetryAfter time.Duration
}

func (e *ProviderError) Error() string { return e.Message }

// SleepCtx waits d, or until ctx ends.
func SleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
