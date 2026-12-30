package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// Outreach is connected with OAuth: there is no API key. The admin registers an Outreach app (its
// redirect URI is this server's /api/oauth/outreach/callback), puts its client ID and secret in
// Settings, and clicks Connect: the browser goes to Outreach, signs in, and comes back to the
// callback with a code, which is exchanged for an access token (2 hours) and a refresh token
// (14 days, replaced at every refresh). Tokens stay on the server and never go to the browser.

// OAuth endpoints, replaced by tests and the e2e stand-in.
var (
	OutreachAuthorizeURL = "https://api.outreach.io/oauth/authorize"
	OutreachTokenURL     = "https://api.outreach.io/oauth/token"
)

// outreachScopes: find and create prospects, list sequences and mailboxes, add to sequences.
const outreachScopes = "prospects.all sequences.read sequenceStates.all mailboxes.read"

// outreachTokensKey is the setting holding the tokens.
const outreachTokensKey = "oauth:outreach"

const (
	oauthStateTTL = 10 * time.Minute
	maxOAuthState = 50
	// tokenSlack refreshes a little early, so a token doesn't expire mid-request.
	tokenSlack = time.Minute
)

type outreachTokens struct {
	Access      string `json:"access"`
	Refresh     string `json:"refresh"`
	ExpiresAt   string `json:"expiresAt"`
	ConnectedAt string `json:"connectedAt"`
}

type oauthState struct {
	redirect string
	expires  time.Time
}

// OutreachAuth holds the Outreach connection.
type OutreachAuth struct {
	Store    *store.Store
	Settings *Settings
	PC       func() *core.ProviderContext
	Now      func() time.Time
	// AuthorizeURL is where the browser signs in (the stand-in's in stand-in mode); "" is Outreach's.
	AuthorizeURL string

	mu     sync.Mutex
	states map[string]oauthState
}

var errOutreachExpired = httpErr(502, "Outreach: the connection has expired or was revoked. Connect Outreach again in Settings.")

func (o *OutreachAuth) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// Start makes a sign-in link; redirect is this server's callback URL as the browser reaches it.
func (o *OutreachAuth) Start(redirect string) (string, error) {
	app := o.Settings.OutreachApp()
	if app == nil {
		return "", httpErr(400, "Add your Outreach app's client ID and secret in Settings first.")
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	state := hex.EncodeToString(raw)
	o.mu.Lock()
	if o.states == nil {
		o.states = map[string]oauthState{}
	}
	now := o.now()
	for k, s := range o.states {
		if now.After(s.expires) {
			delete(o.states, k)
		}
	}
	if len(o.states) >= maxOAuthState {
		o.mu.Unlock()
		return "", httpErr(429, "Too many Outreach sign-ins started: wait a few minutes.")
	}
	o.states[state] = oauthState{redirect: redirect, expires: now.Add(oauthStateTTL)}
	o.mu.Unlock()
	q := url.Values{"client_id": {app.ClientID}, "redirect_uri": {redirect}, "response_type": {"code"}, "scope": {outreachScopes}, "state": {state}}
	base := OutreachAuthorizeURL
	if o.AuthorizeURL != "" {
		base = o.AuthorizeURL
	}
	return base + "?" + q.Encode(), nil
}

// Finish exchanges the code Outreach sent back for tokens. The state proves the sign-in was
// started here, by someone allowed to (Start needs the API token; the callback can't carry it).
func (o *OutreachAuth) Finish(ctx context.Context, state, code string) error {
	o.mu.Lock()
	s, ok := o.states[state]
	delete(o.states, state)
	o.mu.Unlock()
	if !ok || o.now().After(s.expires) {
		return errors.New("the sign-in link expired or was already used: connect again")
	}
	if code == "" {
		return errors.New("Outreach sent no code back: connect again")
	}
	app := o.Settings.OutreachApp()
	if app == nil {
		return errors.New("the Outreach app's client ID and secret are gone from Settings")
	}
	t, err := o.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.redirect},
		"client_id": {app.ClientID}, "client_secret": {app.ClientSecret}})
	if err != nil {
		return err
	}
	t.ConnectedAt = o.now().UTC().Format(time.RFC3339)
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.save(t)
}

// token asks Outreach's token endpoint; a refused grant is errOutreachExpired. It finishes even if
// the caller gives up: Outreach replaces the refresh token as it answers, so an answer dropped half
// way would leave only a spent one.
func (o *OutreachAuth) token(ctx context.Context, form url.Values) (outreachTokens, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	res, err := core.GetJSON(ctx, o.PC(), core.Request{Method: "POST", URL: OutreachTokenURL,
		Header: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, RawBody: form.Encode()}, 400, 401)
	if err != nil {
		return outreachTokens{}, upstreamText("Outreach", err)
	}
	if res.Status >= 400 {
		return outreachTokens{}, errOutreachExpired
	}
	var body struct {
		Access    string  `json:"access_token"`
		Refresh   string  `json:"refresh_token"`
		ExpiresIn float64 `json:"expires_in"`
	}
	if err := res.Decode(&body); err != nil || body.Access == "" {
		return outreachTokens{}, errors.New("Outreach: unexpected answer from the token endpoint")
	}
	if body.ExpiresIn <= 0 {
		body.ExpiresIn = 7200
	}
	return outreachTokens{Access: body.Access, Refresh: body.Refresh,
		ExpiresAt: o.now().Add(time.Duration(body.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)}, nil
}

func (o *OutreachAuth) load() *outreachTokens {
	raw := o.Store.GetSetting(outreachTokensKey)
	if raw == "" {
		return nil
	}
	var t outreachTokens
	if json.Unmarshal([]byte(raw), &t) != nil || t.Access == "" {
		return nil
	}
	return &t
}

func (o *OutreachAuth) save(t outreachTokens) error {
	raw, _ := json.Marshal(t)
	return o.Store.SetSetting(outreachTokensKey, string(raw))
}

// Token is a current access token, refreshed when it is about to expire. Calls wait for one
// refresh rather than each starting their own: Outreach replaces the refresh token every time.
func (o *OutreachAuth) Token(ctx context.Context) (string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	t := o.load()
	if t == nil {
		return "", httpErr(400, "Connect Outreach in Settings first.")
	}
	if exp, err := time.Parse(time.RFC3339, t.ExpiresAt); err == nil && o.now().Add(tokenSlack).Before(exp) {
		return t.Access, nil
	}
	app := o.Settings.OutreachApp()
	if app == nil || t.Refresh == "" {
		return "", errOutreachExpired
	}
	fresh, err := o.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {t.Refresh},
		"client_id": {app.ClientID}, "client_secret": {app.ClientSecret}})
	if errors.Is(err, errOutreachExpired) {
		_ = o.Store.SetSetting(outreachTokensKey, "")
		return "", err
	}
	if err != nil {
		return "", httpErr(502, "%s", err.Error())
	}
	if fresh.Refresh == "" {
		fresh.Refresh = t.Refresh
	}
	fresh.ConnectedAt = t.ConnectedAt
	if err := o.save(fresh); err != nil {
		return "", err
	}
	return fresh.Access, nil
}

// Disconnect forgets the tokens.
func (o *OutreachAuth) Disconnect() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.Store.SetSetting(outreachTokensKey, "")
}

// callbackURL is where Outreach sends the browser back: DUST_PUBLIC_URL when set (behind a proxy),
// else this request's own scheme and host.
func (o *OutreachAuth) callbackURL(r *http.Request) string {
	base := strings.TrimRight(o.Settings.env["DUST_PUBLIC_URL"], "/")
	if base == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base + "/api/oauth/outreach/callback"
}

// callback is where the browser lands after signing in to Outreach. It has no API token (it is a
// redirect from Outreach), so it is served outside auth: the one-time state is what admits it.
func (a *app) outreachCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	to := "/#outreach=connected"
	if e := q.Get("error"); e != "" {
		to = "/#outreach=" + url.QueryEscape("Outreach said: "+first(q.Get("error_description"), e))
	} else if err := a.ops.Sender.Outreach().Finish(r.Context(), q.Get("state"), q.Get("code")); err != nil {
		to = "/#outreach=" + url.QueryEscape(err.Error())
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}
