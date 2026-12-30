// Package standin sends every outside call a provider, an HTTP column or a signal makes to one
// local stand-in server instead (DUST_STANDIN_URL), for demos and browser tests: no real API is
// called and no key is spent. https://api.hunter.io/v2/x?q becomes {stand-in}/api.hunter.io/v2/x?q,
// every host resolves to a public-looking documentation address, and mail exchangers come from
// {stand-in}/_mx?domain=. Never set it on a real server.
package standin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
)

// StandIn is the stand-in server.
type StandIn struct {
	base   *url.URL
	client *http.Client
}

// New checks the stand-in's URL.
func New(raw string) (*StandIn, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("DUST_STANDIN_URL: %q isn't an http(s) URL", raw)
	}
	return &StandIn{base: u, client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Fetch sends the request to the stand-in, the original host first in its path.
func (s *StandIn) Fetch(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	u := *s.base
	u.Path = s.base.Path + "/" + req.URL.Host + req.URL.EscapedPath()
	u.RawPath = ""
	u.RawQuery = req.URL.RawQuery
	out.URL = &u
	out.Host = u.Host
	out.RequestURI = ""
	return s.client.Do(out)
}

// ResolveHost says every host is at 203.0.113.10 (a documentation address, never private).
func (s *StandIn) ResolveHost(context.Context, string) ([]string, error) {
	return []string{"203.0.113.10"}, nil
}

// ResolveMx asks the stand-in for a domain's mail exchangers.
func (s *StandIn) ResolveMx(ctx context.Context, domain string) ([]core.MX, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", s.base.String()+"/_mx?domain="+url.QueryEscape(domain), nil)
	if err != nil {
		return nil, err
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("no mail exchangers")
	}
	var mx []core.MX
	return mx, json.NewDecoder(res.Body).Decode(&mx)
}
