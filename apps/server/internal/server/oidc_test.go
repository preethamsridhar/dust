package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// fakeIdP is a stand-in OpenID provider. Each code it hands out carries the claims the test asked
// for; the token endpoint checks the client's secret and its PKCE verifier like a real one.
type fakeIdP struct {
	srv *httptest.Server
	mu  sync.Mutex
	// claims for the next ID token; "nonce" is filled from the code unless set.
	next  map[string]any
	codes map[string]idpCode
}

type idpCode struct {
	challenge, redirect string
	claims              map[string]any
}

func newFakeIdP(t *testing.T) *fakeIdP {
	f := &fakeIdP{codes: map[string]idpCode{}}
	mux := http.NewServeMux()
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	issuer := f.srv.URL
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
			"token_endpoint": issuer + "/token", "jwks_uri": issuer + "/jwks"})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, ok := r.BasicAuth()
		_ = r.ParseForm()
		f.mu.Lock()
		c, found := f.codes[r.Form.Get("code")]
		delete(f.codes, r.Form.Get("code"))
		f.mu.Unlock()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		switch {
		case !ok || id != "dust-client" || secret != "dust-secret":
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
		case !found || r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("redirect_uri") != c.redirect ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge:
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": fakeJWT(c.claims)})
		}
	})
	return f
}

func fakeJWT(claims map[string]any) string {
	enc := base64.RawURLEncoding
	head, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT"})
	body, _ := json.Marshal(claims)
	return enc.EncodeToString(head) + "." + enc.EncodeToString(body) + "." + enc.EncodeToString([]byte("signature"))
}

// claims are a valid ID token's for this provider, with over replacing or (nil) removing claims.
func (f *fakeIdP) claims(now time.Time, over map[string]any) map[string]any {
	c := map[string]any{"iss": f.srv.URL, "aud": "dust-client", "sub": "idp-ada", "email": "ada@acme.example",
		"email_verified": true, "name": "Ada Lovelace", "exp": now.Add(time.Hour).Unix(), "iat": now.Unix()}
	for k, v := range over {
		if v == nil {
			delete(c, k)
		} else {
			c[k] = v
		}
	}
	return c
}

// signInWithIdP runs the whole round trip: start, the provider's redirect back, the callback and the
// app's exchange of the one-time code. It returns the session token, or the error the app would show.
func signInWithIdP(t *testing.T, e *appEnv, f *fakeIdP, over map[string]any) (token, problem string) {
	t.Helper()
	start := time.Now()
	r := e.call("GET", "/auth/oidc/start", nil, "Host", "dust.example")
	if r.status != 302 {
		t.Fatalf("start: %d %s", r.status, r.text)
	}
	auth, _ := url.Parse(r.header.Get("Location"))
	q := auth.Query()
	claims := f.claims(e.clock(), over)
	if _, set := over["nonce"]; !set {
		claims["nonce"] = q.Get("nonce")
	}
	f.mu.Lock()
	f.codes["code-1"] = idpCode{challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri"), claims: claims}
	f.mu.Unlock()
	cb := e.call("GET", "/auth/oidc/callback?code=code-1&state="+url.QueryEscape(q.Get("state")), nil, "Host", "dust.example")
	testutil.Within(t, "start to signed in, against a local provider", time.Since(start), 500*time.Millisecond)
	if cb.status != 302 {
		t.Fatalf("callback: %d %s", cb.status, cb.text)
	}
	frag, _ := url.ParseQuery(strings.TrimPrefix(cb.header.Get("Location"), "/#"))
	if p := frag.Get("sso-error"); p != "" {
		return "", p
	}
	ex := e.call("POST", "/auth/oidc/exchange", map[string]string{"code": frag.Get("sso")})
	if ex.status != 200 {
		t.Fatalf("exchange: %d %s", ex.status, ex.text)
	}
	return ex.obj()["token"].(string), ""
}

// ssoEnv is a Dust with accounts on (Ada, admin) and single sign-on through a stand-in provider.
func ssoEnv(t *testing.T, extra map[string]string) (*appEnv, *fakeIdP) {
	t.Helper()
	f := newFakeIdP(t)
	env := map[string]string{"DUST_OIDC_ISSUER": f.srv.URL, "DUST_OIDC_CLIENT_ID": "dust-client", "DUST_OIDC_CLIENT_SECRET": "dust-secret", "DUST_OIDC_NAME": "Acme SSO"}
	for k, v := range extra {
		env[k] = v
	}
	e := newAppEnv(t, "", env)
	if r := e.call("POST", "/users", map[string]string{"email": "ada@acme.example", "name": "Ada", "password": "correct horse battery"}); r.status != 201 {
		t.Fatalf("first admin: %d %s", r.status, r.text)
	}
	return e, f
}

func TestSingleSignOn(t *testing.T) {
	t.Run("the sign-in screen learns the provider's name, and start sends the browser there with PKCE", func(t *testing.T) {
		t.Parallel()
		e, f := ssoEnv(t, nil)
		equal(t, e.call("GET", "/auth/status", nil).obj()["oidc"], map[string]any{"name": "Acme SSO"})
		start := time.Now()
		r := e.call("GET", "/auth/oidc/start", nil, "Host", "dust.example")
		testutil.Within(t, "start, discovery included", time.Since(start), testutil.ColdCall)
		equal(t, r.status, 302)
		u, _ := url.Parse(r.header.Get("Location"))
		equal(t, u.Scheme+"://"+u.Host+u.Path, f.srv.URL+"/authorize")
		q := u.Query()
		equal(t, []string{q.Get("response_type"), q.Get("client_id"), q.Get("scope"), q.Get("redirect_uri"), q.Get("code_challenge_method")},
			[]string{"code", "dust-client", "openid email profile", "http://dust.example/api/auth/oidc/callback", "S256"})
		for _, k := range []string{"state", "nonce", "code_challenge"} {
			if len(q.Get(k)) < 43 {
				t.Fatalf("%s %q is too short to be unguessable", k, q.Get(k))
			}
		}
	})

	t.Run("an existing account signs in by its verified email, then by the provider's subject", func(t *testing.T) {
		t.Parallel()
		e, f := ssoEnv(t, nil)
		token, problem := signInWithIdP(t, e, f, nil)
		equal(t, problem, "")
		me := e.call("GET", "/auth/me", nil, bearer(token)...).obj()["user"].(map[string]any)
		equal(t, []any{me["email"], me["role"]}, []any{"ada@acme.example", "admin"})
		// Linked now: a later sign-in finds her by subject even after her email changes at the provider.
		token, problem = signInWithIdP(t, e, f, map[string]any{"email": "ada.lovelace@acme.example"})
		equal(t, problem, "")
		equal(t, e.call("GET", "/auth/me", nil, bearer(token)...).obj()["user"].(map[string]any)["email"], "ada@acme.example")
	})

	t.Run("someone without an account is turned away, unless their domain is allowed in", func(t *testing.T) {
		t.Parallel()
		e, f := ssoEnv(t, nil)
		_, problem := signInWithIdP(t, e, f, map[string]any{"sub": "idp-grace", "email": "grace@acme.example"})
		equal(t, problem, "grace@acme.example has no account in this Dust: ask an admin to add you.")

		e, f = ssoEnv(t, map[string]string{"DUST_OIDC_ALLOWED_DOMAINS": "acme.example, initech.example", "DUST_OIDC_DEFAULT_ROLE": "editor"})
		token, problem := signInWithIdP(t, e, f, map[string]any{"sub": "idp-grace", "email": "Grace@Acme.example", "name": "Grace Hopper"})
		equal(t, problem, "")
		me := e.call("GET", "/auth/me", nil, bearer(token)...).obj()["user"].(map[string]any)
		equal(t, []any{me["email"], me["name"], me["role"]}, []any{"grace@acme.example", "Grace Hopper", "editor"})
		_, problem = signInWithIdP(t, e, f, map[string]any{"sub": "idp-eve", "email": "eve@evil.example"})
		equal(t, problem, "eve@evil.example has no account in this Dust: ask an admin to add you.")
	})

	t.Run("an ID token that isn't for this Dust, or isn't fresh, is refused", func(t *testing.T) {
		t.Parallel()
		e, f := ssoEnv(t, nil)
		for want, over := range map[string]map[string]any{
			"Single sign-on failed: the ID token is from another issuer.":           {"iss": "https://evil.example"},
			"Single sign-on failed: the ID token is for another app.":               {"aud": []any{"dust-client", "someone-else"}},
			"Single sign-on failed: the ID token has expired.":                      {"exp": e.clock().Add(-time.Minute).Unix()},
			"Single sign-on failed: the ID token doesn't match this sign-in.":       {"nonce": "replayed"},
			"Single sign-on failed: the provider hasn't verified ada@acme.example.": {"email_verified": false},
			"Single sign-on failed: the ID token was issued for another app (azp).": {"azp": "someone-else"},
		} {
			_, problem := signInWithIdP(t, e, f, over)
			equal(t, problem, want)
		}
		// A token for this app as one of its audiences, with azp naming it, is fine.
		_, problem := signInWithIdP(t, e, f, map[string]any{"aud": []any{"dust-client"}, "azp": "dust-client"})
		equal(t, problem, "")
	})

	t.Run("a sign-in can't be finished twice, or without having been started here", func(t *testing.T) {
		t.Parallel()
		e, _ := ssoEnv(t, nil)
		r := e.call("GET", "/auth/oidc/callback?code=x&state=never-started", nil)
		equal(t, r.status, 302)
		equal(t, r.header.Get("Location"), "/#sso-error="+url.QueryEscape("Single sign-on failed: this sign-in expired or was already used. Try again."))
		bad := e.call("POST", "/auth/oidc/exchange", map[string]string{"code": "never-issued"})
		equal(t, bad.status, 401)
		// The provider saying no (the person cancelled) is shown in words too.
		r = e.call("GET", "/auth/oidc/callback?error=access_denied&error_description=User+cancelled", nil)
		equal(t, r.header.Get("Location"), "/#sso-error="+url.QueryEscape("Single sign-on failed: User cancelled"))
	})

	t.Run("the one-time code from the callback works once", func(t *testing.T) {
		t.Parallel()
		e, f := ssoEnv(t, nil)
		token, _ := signInWithIdP(t, e, f, nil)
		equal(t, e.call("GET", "/tables", nil, bearer(token)...).status, 200)
		// Exchanging the same code again is refused (signInWithIdP used it).
		equal(t, e.call("POST", "/auth/oidc/exchange", map[string]string{"code": "code-1"}).status, 401)
	})

	t.Run("it waits for accounts to be turned on, and is off without full settings", func(t *testing.T) {
		t.Parallel()
		f := newFakeIdP(t)
		e := newAppEnv(t, "", map[string]string{"DUST_OIDC_ISSUER": f.srv.URL, "DUST_OIDC_CLIENT_ID": "dust-client", "DUST_OIDC_CLIENT_SECRET": "dust-secret"})
		r := e.call("GET", "/auth/oidc/start", nil)
		equal(t, r.header.Get("Location"), "/#sso-error="+url.QueryEscape("Single sign-on starts once this Dust has accounts: an admin adds the first one in People."))

		off := newAppEnv(t, "", map[string]string{"DUST_OIDC_ISSUER": f.srv.URL})
		equal(t, off.call("GET", "/auth/status", nil).obj()["oidc"], nil)
		equal(t, off.call("GET", "/auth/oidc/start", nil).status, 404)

		// A provider reached over plain http is only trusted on this machine.
		remote := newAppEnv(t, "", map[string]string{"DUST_OIDC_ISSUER": "http://idp.example", "DUST_OIDC_CLIENT_ID": "c", "DUST_OIDC_CLIENT_SECRET": "s"})
		_ = remote.call("POST", "/users", map[string]string{"email": "ada@acme.example", "password": "correct horse battery"})
		r = remote.call("GET", "/auth/oidc/start", nil)
		equal(t, r.header.Get("Location"), "/#sso-error="+url.QueryEscape("Single sign-on isn't set up right: DUST_OIDC_ISSUER must be an https URL."))
	})
}
