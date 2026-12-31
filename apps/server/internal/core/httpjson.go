package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// JSONResponse is a provider's answer: its status and parsed body (nil when empty or not JSON).
type JSONResponse struct {
	Status int
	Body   *JNode // nil when empty or not JSON
	Raw    []byte
	Header http.Header
}

// Decode parses the raw body into v.
func (r JSONResponse) Decode(v any) error { return json.Unmarshal(r.Raw, v) }

// Request describes one provider API call.
type Request struct {
	Method  string
	URL     string
	Header  map[string]string
	Body    any // marshalled as JSON when not nil
	RawBody string
}

// GetJSON sends a request with a timeout and parses a JSON answer. Statuses in accept (404 by
// default, "no match" for several providers) come back as answers. Auth, credit, rate-limit and
// server errors become ProviderErrors, so the waterfall records them as errors, not misses.
func GetJSON(ctx context.Context, pc *ProviderContext, r Request, accept ...int) (JSONResponse, error) {
	if len(accept) == 0 {
		accept = []int{404}
	}
	timeout := pc.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	if r.Body != nil {
		b, err := json.Marshal(r.Body)
		if err != nil {
			return JSONResponse{}, err
		}
		body = strings.NewReader(string(b))
	} else if r.RawBody != "" {
		body = strings.NewReader(r.RawBody)
	}
	method := r.Method
	if method == "" {
		method = "GET"
	}
	req, err := http.NewRequestWithContext(ctx, method, r.URL, body)
	if err != nil {
		return JSONResponse{}, &ProviderError{Message: "request failed: " + err.Error()}
	}
	if r.Body != nil {
		req.Header.Set("content-type", "application/json")
	}
	for k, v := range r.Header {
		req.Header.Set(k, v)
	}
	res, err := pc.Do(req)
	if err != nil {
		// Some providers take their key in the query string: say only the host and what went wrong.
		msg := req.URL.Host + ": " + NetErrorText(err)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			msg = "timed out"
		}
		return JSONResponse{}, &ProviderError{Message: "request failed: " + msg, Retryable: true}
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 10<<20))
	out := JSONResponse{Status: res.StatusCode, Raw: raw, Header: res.Header}
	if len(raw) > 0 {
		out.Body, _ = ParseJSON(raw)
	}
	for _, s := range accept {
		if s == res.StatusCode {
			return out, nil
		}
	}
	switch s := res.StatusCode; {
	case s == 401 || s == 403:
		return out, &ProviderError{Message: "API key rejected", Status: s}
	case s == 402:
		return out, &ProviderError{Message: "out of credits", Status: s}
	case s == 429:
		return out, &ProviderError{Message: "rate limited", Status: s, Retryable: true, RetryAfter: ParseRetryAfter(res.Header.Get("retry-after"), time.Now())}
	case s >= 500:
		return out, &ProviderError{Message: fmt.Sprintf("server error %d", s), Status: s, Retryable: true}
	case s >= 400:
		text := []rune(string(raw))
		if len(text) > 200 {
			text = text[:200]
		}
		return out, &ProviderError{Message: fmt.Sprintf("HTTP %d: %s", s, string(text)), Status: s}
	}
	return out, nil
}

// ParseRetryAfter reads Retry-After as seconds or an HTTP date; 0 when absent or unreadable.
func ParseRetryAfter(value string, now time.Time) time.Duration {
	if value == "" {
		return 0
	}
	if secs, err := strconv.ParseFloat(strings.TrimSpace(value), 64); err == nil {
		return max(0, time.Duration(secs*float64(time.Second)))
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, at.Sub(now))
	}
	return 0
}

// Pause waits d, or less if the run is stopped. Tests set pc.Sleep.
func Pause(ctx context.Context, pc *ProviderContext, d time.Duration) {
	if pc.Sleep != nil {
		_ = pc.Sleep(ctx, d)
		return
	}
	_ = SleepCtx(ctx, d)
}

// RequireKey returns the provider's key, or an error when none is set.
func RequireKey(pc *ProviderContext, id string) (string, error) {
	if k := pc.Keys[id]; k != "" {
		return k, nil
	}
	return "", &ProviderError{Message: "no API key configured"}
}
