package core

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

type fakeProvider struct {
	id     string
	keyEnv string
	calls  int
	run    func(calls int) (ProviderResult, error)
}

func (f *fakeProvider) Info() ProviderInfo {
	return ProviderInfo{ID: f.id, Name: f.id, KeyEnv: f.keyEnv, Recipes: []string{"work_email"}}
}

func (f *fakeProvider) Run(context.Context, string, map[string]string, *ProviderContext) (ProviderResult, error) {
	f.calls++
	return f.run(f.calls)
}

func fixed(id string, res ProviderResult, err error) *fakeProvider {
	return &fakeProvider{id: id, run: func(int) (ProviderResult, error) { return res, err }}
}

func hit(email string, confidence *float64, credits float64) ProviderResult {
	return ProviderResult{Fields: map[string]string{"email": email}, Confidence: confidence, Credits: credits}
}

var miss = ProviderResult{Fields: map[string]string{}}
var wfInput = map[string]string{"first_name": "Ada", "last_name": "Lovelace", "domain": "acme.io"}

func reg(ps ...*fakeProvider) map[string]Provider {
	m := map[string]Provider{}
	for _, p := range ps {
		m[p.id] = p
	}
	return m
}

func wf(providers []string, registry map[string]Provider, mod ...func(*WaterfallOptions)) WaterfallResult {
	o := WaterfallOptions{Recipe: "work_email", Output: "email", Input: wfInput, Providers: providers, PC: &ProviderContext{Keys: map[string]string{}}, Registry: registry,
		Sleep: func(context.Context, time.Duration) error { return nil }}
	for _, m := range mod {
		m(&o)
	}
	return RunWaterfall(context.Background(), o)
}

func outcomes(r WaterfallResult) []string {
	var out []string
	for _, a := range r.Attempts {
		out = append(out, a.Outcome)
	}
	return out
}

type mapCache struct{ m map[string]ProviderResult }

func (c *mapCache) Get(k string) (ProviderResult, bool) { v, ok := c.m[k]; return v, ok }
func (c *mapCache) Set(k string, v ProviderResult)      { c.m[k] = v }

func TestWaterfall(t *testing.T) {
	t.Run("runWaterfall > stops at the first provider that answers, so later (paid) ones are never called", func(t *testing.T) {
		a, b, c := fixed("a", miss, nil), fixed("b", hit("ada@acme.io", fp(90), 1), nil), fixed("c", hit("other@acme.io", fp(99), 1), nil)
		start := time.Now()
		res := wf([]string{"a", "b", "c"}, reg(a, b, c))
		testutil.Within(t, "waterfall over instant providers", time.Since(start), 5*time.Millisecond)
		equal(t, res.Value, "ada@acme.io")
		equal(t, res.Provider, "b")
		equal(t, res.Credits, 1.0)
		equal(t, c.calls, 0)
		equal(t, outcomes(res), []string{"miss", "hit"})
	})
	t.Run("runWaterfall > skips providers with no key and records errors without stopping", func(t *testing.T) {
		paid := fixed("paid", hit("x@acme.io", nil, 1), nil)
		paid.keyEnv = "PAID_KEY"
		broken := fixed("broken", ProviderResult{}, &ProviderError{Message: "rate limited", Status: 429, Retryable: true})
		ok := fixed("ok", hit("ada@acme.io", fp(80), 1), nil)
		res := wf([]string{"paid", "broken", "ok"}, reg(paid, broken, ok))
		equal(t, paid.calls, 0)
		equal(t, broken.calls, 3) // first try + 2 retries for a retryable error
		var got [][3]string
		for _, a := range res.Attempts {
			got = append(got, [3]string{a.Provider, a.Outcome, a.Note})
		}
		equal(t, got, [][3]string{{"paid", "skipped", "no API key"}, {"broken", "error", "rate limited"}, {"ok", "hit", ""}})
		equal(t, res.Value, "ada@acme.io")
	})
	t.Run("runWaterfall > falls through low-confidence answers but uses the best one if nothing beats it", func(t *testing.T) {
		guess, none := fixed("guess", hit("ada@acme.io", fp(30), 0), nil), fixed("none", miss, nil)
		res := wf([]string{"guess", "none"}, reg(guess, none))
		equal(t, none.calls, 1)
		equal(t, [3]any{res.Value, res.Provider, res.LowConfidence}, [3]any{"ada@acme.io", "guess", true})
	})
	t.Run("runWaterfall > does not call anything when required inputs are missing", func(t *testing.T) {
		a := fixed("a", hit("x@acme.io", nil, 1), nil)
		res := wf([]string{"a"}, reg(a), func(o *WaterfallOptions) {
			o.Input = map[string]string{"first_name": "Ada", "last_name": " ", "domain": "acme.io"}
		})
		equal(t, a.calls, 0)
		equal(t, res.Error, "missing input: Last name")
	})
	t.Run("runWaterfall > reuses cached provider results without spending credits again", func(t *testing.T) {
		cache := &mapCache{m: map[string]ProviderResult{}}
		a := fixed("a", hit("ada@acme.io", fp(90), 1), nil)
		run := func() WaterfallResult {
			return wf([]string{"a"}, reg(a), func(o *WaterfallOptions) { o.Cache = cache })
		}
		first, second := run(), run()
		equal(t, a.calls, 1)
		equal(t, first.Credits, 1.0)
		equal(t, second.Credits, 0.0)
		equal(t, [3]any{second.Attempts[0].Outcome, second.Attempts[0].Cached, second.Attempts[0].Credits}, [3]any{"hit", true, 0.0})
		// Same key text as the TypeScript server, so its cache rows are reused.
		equal(t, CacheKey("a", "work_email", wfInput), `a:work_email:[["first_name","ada"],["last_name","lovelace"],["domain","acme.io"]]`)
	})
	t.Run("runWaterfall > explains when no provider could run", func(t *testing.T) {
		paid := fixed("paid", hit("x@acme.io", nil, 1), nil)
		paid.keyEnv = "K"
		equal(t, wf([]string{"paid"}, reg(paid)).Error, "no provider available: add an API key in Settings")
	})

	flaky := func(failures ...error) *fakeProvider {
		return &fakeProvider{id: "p", run: func(calls int) (ProviderResult, error) {
			if calls <= len(failures) {
				return ProviderResult{}, failures[calls-1]
			}
			return hit("ada@acme.io", fp(90), 1), nil
		}}
	}
	recordWaits := func(waits *[]time.Duration) func(*WaterfallOptions) {
		return func(o *WaterfallOptions) {
			o.Sleep = func(_ context.Context, d time.Duration) error { *waits = append(*waits, d); return nil }
		}
	}
	t.Run("retries > retries rate limits with backoff, honouring Retry-After, and then succeeds", func(t *testing.T) {
		var waits []time.Duration
		p := flaky(&ProviderError{Message: "rate limited", Status: 429, Retryable: true, RetryAfter: 3 * time.Second},
			&ProviderError{Message: "server error 503", Status: 503, Retryable: true})
		res := wf([]string{"p"}, reg(p), recordWaits(&waits), func(o *WaterfallOptions) { o.Backoff = 100 * time.Millisecond })
		equal(t, res.Value, "ada@acme.io")
		equal(t, p.calls, 3)
		equal(t, waits, []time.Duration{3 * time.Second, 200 * time.Millisecond})
	})
	t.Run("retries > caps a huge Retry-After so one row can't stall a run", func(t *testing.T) {
		var waits []time.Duration
		wf([]string{"p"}, reg(flaky(&ProviderError{Message: "rate limited", Status: 429, Retryable: true, RetryAfter: time.Hour})), recordWaits(&waits))
		equal(t, waits, []time.Duration{15 * time.Second})
	})
	t.Run("retries > does not retry a rejected key", func(t *testing.T) {
		p := flaky(&ProviderError{Message: "API key rejected", Status: 401})
		res := wf([]string{"p"}, reg(p))
		equal(t, p.calls, 1)
		equal(t, [2]string{res.Attempts[0].Outcome, res.Attempts[0].Note}, [2]string{"error", "API key rejected"})
	})
	t.Run("retries > stops retrying once the run is stopped", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		rl := &ProviderError{Message: "rate limited", Status: 429, Retryable: true}
		p := flaky(rl, rl)
		RunWaterfall(ctx, WaterfallOptions{Recipe: "work_email", Output: "email", Input: wfInput, Providers: []string{"p"},
			PC: &ProviderContext{}, Registry: reg(p), Sleep: func(context.Context, time.Duration) error { cancel(); return nil }})
		equal(t, p.calls, 1)
	})
	t.Run("createLimiter > never runs more than the limit at once for a key", func(t *testing.T) {
		// Best of 3: on a busy machine one round can be slowed by the OS timer, not the limiter.
		_, took := testutil.Fastest(3, func() int32 {
			limit := NewLimiter(map[string]int{"hunter": 2}, 4)
			var running, peak atomic.Int32
			var wg sync.WaitGroup
			for i := 0; i < 7; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					_ = limit(context.Background(), "hunter", func() error {
						n := running.Add(1)
						for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
						}
						time.Sleep(5 * time.Millisecond)
						running.Add(-1)
						return nil
					})
				}()
			}
			wg.Wait()
			equal(t, peak.Load(), int32(2))
			return peak.Load()
		})
		// 7 jobs of 5 ms, 2 at a time: 4 rounds, so about 20 ms, not 35.
		testutil.Within(t, "7 jobs at 2 at a time", took, 30*time.Millisecond)
	})
}

func TestWaterfallKeepsTheHitsOtherFields(t *testing.T) {
	p := fixed("a", ProviderResult{Fields: map[string]string{"email": "ada@acme.io", "title": "CTO", "company_domain": "acme.io", "linkedin_url": ""}}, nil)
	got, took := testutil.Fastest(20, func() WaterfallResult { return wf([]string{"a"}, reg(p)) })
	testutil.Within(t, "a one-provider waterfall", took, 5*time.Millisecond)
	// The output is the value; the rest, minus blanks, rides along for whoever needs it.
	equal(t, got.Value, "ada@acme.io")
	equal(t, got.Fields, map[string]string{"title": "CTO", "company_domain": "acme.io"})
	equal(t, wf([]string{"a"}, reg(fixed("a", miss, nil))).Fields, map[string]string(nil))
}
