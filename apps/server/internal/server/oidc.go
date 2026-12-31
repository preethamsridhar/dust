package server

// Single sign-on with any OpenID Connect provider (Okta, Microsoft Entra ID, Google Workspace,
// Auth0, Keycloak, ...): the authorization code flow with PKCE (S256), state and nonce.
//
// The ID token comes straight from the provider's token endpoint over TLS, so, as OpenID Connect
// Core 3.1.3.7 step 6 allows, TLS vouches for it instead of a signature check; that is why the
// issuer must be https (plain http only on this machine, for development). Its issuer, audience,
// authorized party, expiry and nonce are all checked.
//
// People are matched by the provider's subject once linked. The first time, a verified email links
// the identity to the existing account with that email; someone with no account is refused unless
// their email's domain is in DUST_OIDC_ALLOWED_DOMAINS, when they get DUST_OIDC_DEFAULT_ROLE.
//
// The callback never puts a session in the URL: it hands the browser a one-time code (60 seconds)
// in the fragment, which the app exchanges for the session.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

const (
	oidcFlowTTL     = 10 * time.Minute
	oidcCodeTTL     = 60 * time.Second
	oidcDiscoverTTL = time.Hour
	oidcMaxPending  = 10_000
)

type oidcConfig struct {
	issuer, clientID, secret, name, role string
	domains                              []string
}

// oidcSettings reads single sign-on from the environment; nil when it isn't set up.
func (a *app) oidcSettings() *oidcConfig {
	env := a.Settings.env
	c := &oidcConfig{issuer: strings.TrimRight(strings.TrimSpace(env["DUST_OIDC_ISSUER"]), "/"), clientID: strings.TrimSpace(env["DUST_OIDC_CLIENT_ID"]),
		secret: env["DUST_OIDC_CLIENT_SECRET"], name: strings.TrimSpace(env["DUST_OIDC_NAME"]), role: strings.TrimSpace(env["DUST_OIDC_DEFAULT_ROLE"])}
	if c.issuer == "" || c.clientID == "" || c.secret == "" {
		return nil
	}
	if c.name == "" {
		c.name = "single sign-on"
	}
	if !roles[c.role] {
		c.role = "viewer"
	}
	for _, d := range strings.Split(env["DUST_OIDC_ALLOWED_DOMAINS"], ",") {
		if d = strings.ToLower(strings.TrimSpace(d)); d != "" {
			c.domains = append(c.domains, d)
		}
	}
	return c
}

// trustedIssuer is whether TLS can vouch for the issuer: https, or http on this machine.
func trustedIssuer(issuer string) bool {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return u.Scheme == "http" && (host == "localhost" || (ip != nil && ip.IsLoopback()))
}

type oidcDiscovery struct {
	Issuer        string `json:"issuer"`
	Authorization string `json:"authorization_endpoint"`
	Token         string `json:"token_endpoint"`
	at            time.Time
}

type oidcPending struct {
	verifier, nonce, redirect string
	expires                   time.Time
}

type oidcHandoff struct {
	token   string
	expires time.Time
}

// oidcFlow keeps sign-ins in progress and one-time codes, in memory: a restart only means
// starting a sign-in again.
type oidcFlow struct {
	mu       sync.Mutex
	pending  map[string]oidcPending
	handoffs map[string]oidcHandoff
	disc     map[string]oidcDiscovery
	client   *http.Client
}

func randomToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// sweep drops what has expired, and refuses to grow past oidcMaxPending.
func (f *oidcFlow) sweep(now time.Time) {
	for k, p := range f.pending {
		if now.After(p.expires) {
			delete(f.pending, k)
		}
	}
	for k, h := range f.handoffs {
		if now.After(h.expires) {
			delete(f.handoffs, k)
		}
	}
}

func (f *oidcFlow) getJSON(ctx context.Context, req *http.Request, v any) error {
	res, err := f.client.Do(req.WithContext(ctx))
	if err != nil {
		return fmt.Errorf("the provider didn't answer: %v", err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != 200 {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &e)
		if e.Description != "" {
			return errors.New(e.Description)
		}
		if e.Error != "" {
			return errors.New("the provider said " + e.Error)
		}
		return fmt.Errorf("the provider answered HTTP %d", res.StatusCode)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return errors.New("the provider's answer isn't JSON")
	}
	return nil
}

func (f *oidcFlow) discover(ctx context.Context, issuer string, now time.Time) (oidcDiscovery, error) {
	f.mu.Lock()
	d, ok := f.disc[issuer]
	f.mu.Unlock()
	if ok && now.Sub(d.at) < oidcDiscoverTTL {
		return d, nil
	}
	req, _ := http.NewRequest("GET", issuer+"/.well-known/openid-configuration", nil)
	if err := f.getJSON(ctx, req, &d); err != nil {
		return d, err
	}
	// Discovery 4.3: the document must name the very issuer it was fetched from.
	if strings.TrimRight(d.Issuer, "/") != issuer || d.Authorization == "" || d.Token == "" {
		return d, errors.New("the provider's discovery document doesn't match DUST_OIDC_ISSUER")
	}
	d.at = now
	f.mu.Lock()
	f.disc[issuer] = d
	f.mu.Unlock()
	return d, nil
}

// idClaims are the ID token claims Dust reads.
type idClaims struct {
	Iss           string          `json:"iss"`
	Sub           string          `json:"sub"`
	Aud           json.RawMessage `json:"aud"`
	Azp           string          `json:"azp"`
	Exp           float64         `json:"exp"`
	Nonce         string          `json:"nonce"`
	Email         string          `json:"email"`
	EmailVerified any             `json:"email_verified"`
	Name          string          `json:"name"`
}

func ssoFail(msg string) error { return errors.New("Single sign-on failed: " + msg) }

// checkIDToken applies OpenID Connect Core 3.1.3.7 to an ID token from the token endpoint.
func checkIDToken(raw string, c *oidcConfig, issuer, nonce string, now time.Time) (idClaims, error) {
	var claims idClaims
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return claims, ssoFail("the provider's ID token isn't a JWT.")
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return claims, ssoFail("the provider's ID token can't be read.")
	}
	if strings.TrimRight(claims.Iss, "/") != issuer {
		return claims, ssoFail("the ID token is from another issuer.")
	}
	var auds []string
	var one string
	if json.Unmarshal(claims.Aud, &one) == nil {
		auds = []string{one}
	} else if json.Unmarshal(claims.Aud, &auds) != nil {
		return claims, ssoFail("the ID token is for another app.")
	}
	// The audience must be this app, and only this app: another audience isn't trusted.
	if len(auds) != 1 || auds[0] != c.clientID {
		return claims, ssoFail("the ID token is for another app.")
	}
	if claims.Azp != "" && claims.Azp != c.clientID {
		return claims, ssoFail("the ID token was issued for another app (azp).")
	}
	if claims.Exp == 0 || now.Unix() >= int64(claims.Exp) {
		return claims, ssoFail("the ID token has expired.")
	}
	if claims.Nonce == "" || claims.Nonce != nonce {
		return claims, ssoFail("the ID token doesn't match this sign-in.")
	}
	if claims.Sub == "" {
		return claims, ssoFail("the ID token names nobody.")
	}
	return claims, nil
}

// verified reads email_verified, which some providers send as "true".
func verified(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true")
	}
	return false
}

func (a *app) callbackURL(r *http.Request) string {
	base := strings.TrimRight(a.Settings.env["DUST_PUBLIC_URL"], "/")
	if base == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		base = scheme + "://" + r.Host
	}
	return base + "/api/auth/oidc/callback"
}

// back sends the browser to the app with a one-time code or a problem, in the URL's fragment.
func back(w http.ResponseWriter, r *http.Request, key, value string) {
	http.Redirect(w, r, "/#"+key+"="+url.QueryEscape(value), http.StatusFound)
}

func (a *app) oidcRoutes(mux *http.ServeMux) {
	flow := &oidcFlow{pending: map[string]oidcPending{}, handoffs: map[string]oidcHandoff{}, disc: map[string]oidcDiscovery{},
		client: &http.Client{Timeout: 10 * time.Second}}

	mux.HandleFunc("GET /api/auth/oidc/start", func(w http.ResponseWriter, r *http.Request) {
		c := a.oidcSettings()
		if c == nil {
			_ = WriteJSON(w, 404, map[string]string{"error": "single sign-on isn't set up"})
			return
		}
		if !trustedIssuer(c.issuer) {
			back(w, r, "sso-error", "Single sign-on isn't set up right: DUST_OIDC_ISSUER must be an https URL.")
			return
		}
		if a.Store.CountUsers() == 0 {
			back(w, r, "sso-error", "Single sign-on starts once this Dust has accounts: an admin adds the first one in People.")
			return
		}
		now := a.now()
		d, err := flow.discover(r.Context(), c.issuer, now)
		if err != nil {
			back(w, r, "sso-error", "Single sign-on isn't available: "+err.Error())
			return
		}
		state, nonce, verifier := randomToken(), randomToken(), randomToken()
		redirect := a.callbackURL(r)
		flow.mu.Lock()
		flow.sweep(now)
		if len(flow.pending) >= oidcMaxPending {
			flow.mu.Unlock()
			back(w, r, "sso-error", "Too many sign-ins in progress: try again in a few minutes.")
			return
		}
		flow.pending[state] = oidcPending{verifier: verifier, nonce: nonce, redirect: redirect, expires: now.Add(oidcFlowTTL)}
		flow.mu.Unlock()
		sum := sha256.Sum256([]byte(verifier))
		q := url.Values{"response_type": {"code"}, "client_id": {c.clientID}, "scope": {"openid email profile"}, "redirect_uri": {redirect},
			"state": {state}, "nonce": {nonce}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}}
		sep := "?"
		if strings.Contains(d.Authorization, "?") {
			sep = "&"
		}
		http.Redirect(w, r, d.Authorization+sep+q.Encode(), http.StatusFound)
	})

	mux.HandleFunc("GET /api/auth/oidc/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			msg := q.Get("error_description")
			if msg == "" {
				msg = "the provider said " + e
			}
			back(w, r, "sso-error", "Single sign-on failed: "+msg)
			return
		}
		now := a.now()
		flow.mu.Lock()
		p, ok := flow.pending[q.Get("state")]
		delete(flow.pending, q.Get("state"))
		flow.mu.Unlock()
		c := a.oidcSettings()
		if !ok || now.After(p.expires) || c == nil {
			back(w, r, "sso-error", "Single sign-on failed: this sign-in expired or was already used. Try again.")
			return
		}
		token, err := a.finishSSO(r.Context(), flow, c, p, q.Get("code"), now)
		if err != nil {
			back(w, r, "sso-error", err.Error())
			return
		}
		code := randomToken()
		flow.mu.Lock()
		flow.handoffs[code] = oidcHandoff{token: token, expires: now.Add(oidcCodeTTL)}
		flow.mu.Unlock()
		back(w, r, "sso", code)
	})

	mux.HandleFunc("POST /api/auth/oidc/exchange", serve(func(w http.ResponseWriter, r *http.Request) error {
		var body struct{ Code string }
		if err := readBody(r, &body); err != nil {
			return err
		}
		flow.mu.Lock()
		h, ok := flow.handoffs[body.Code]
		delete(flow.handoffs, body.Code)
		flow.mu.Unlock()
		if !ok || a.now().After(h.expires) {
			return &HTTPError{401, "That sign-in link expired: sign in again."}
		}
		return WriteJSON(w, 200, map[string]string{"token": h.token})
	}))
}

// finishSSO trades the code for an ID token, checks it, finds (or lets in) the person and starts
// their session.
func (a *app) finishSSO(ctx context.Context, flow *oidcFlow, c *oidcConfig, p oidcPending, code string, now time.Time) (string, error) {
	d, err := flow.discover(ctx, c.issuer, now)
	if err != nil {
		return "", ssoFail(err.Error())
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {p.redirect}, "code_verifier": {p.verifier}}
	req, _ := http.NewRequest("POST", d.Token, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	// client_secret_basic, the default: id and secret form-encoded first (RFC 6749 2.3.1).
	req.SetBasicAuth(url.QueryEscape(c.clientID), url.QueryEscape(c.secret))
	var tok struct {
		IDToken string `json:"id_token"`
	}
	if err := flow.getJSON(ctx, req, &tok); err != nil {
		return "", ssoFail(err.Error())
	}
	claims, err := checkIDToken(tok.IDToken, c, c.issuer, p.nonce, now)
	if err != nil {
		return "", err
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	u, err := a.Store.IdentityUser(c.issuer, claims.Sub)
	if err != nil {
		return "", err
	}
	if u == nil {
		if email == "" || !verified(claims.EmailVerified) {
			if email == "" {
				return "", ssoFail("the provider didn't say who you are (no email).")
			}
			return "", ssoFail("the provider hasn't verified " + email + ".")
		}
		if u, err = a.Store.FindUserByEmail(email); err != nil {
			return "", err
		}
		if u == nil {
			_, domain, _ := strings.Cut(email, "@")
			allowed := false
			for _, d := range c.domains {
				allowed = allowed || d == domain
			}
			if !allowed {
				return "", errors.New(email + " has no account in this Dust: ask an admin to add you.")
			}
			// No password: they sign in only through the provider (an admin can set one later).
			nu, err := a.Store.CreateUser(email, claims.Name, c.role, "sso-only")
			if err != nil {
				return "", err
			}
			a.audit(email, "Joined through single sign-on as "+c.role, nu.ID)
			u = &nu
		}
		if err := a.Store.LinkIdentity(c.issuer, claims.Sub, u.ID); err != nil {
			return "", err
		}
	}
	if sc, err := a.Store.UserSCIM(u.ID); err != nil || !sc.Active {
		return "", ssoFail("your account in this Dust is turned off: ask an admin.")
	}
	a.audit(u.Email, "Signed in with single sign-on", "")
	return a.startSession(u, now)
}

// startSession makes a session for u and returns its token.
func (a *app) startSession(u *store.User, now time.Time) (string, error) {
	token := sessionPrefix + randomToken()
	_ = a.Store.PurgeSessions(now.UnixMilli())
	if err := a.Store.CreateSession(hashToken(token), u.ID, now.Add(sessionTTL).UnixMilli()); err != nil {
		return "", err
	}
	return token, nil
}
