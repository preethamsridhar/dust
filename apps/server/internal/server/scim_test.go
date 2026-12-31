package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const scimToken = "scim-secret-token"

// scim calls /scim/v2 as an identity provider would, timing each call against a cold-call budget.
func scim(t *testing.T, e *appEnv, method, path string, body any) response {
	t.Helper()
	start := time.Now()
	r := scimRaw(e, method, "/scim/v2"+path, body, "Bearer "+scimToken)
	testutil.Within(t, method+" "+path, time.Since(start), testutil.ColdCall)
	return r
}

// scimRaw sends a request outside /api, with this Authorization header ("" for none).
func scimRaw(e *appEnv, method, path string, body any, auth string) response {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/scim+json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	e.caller.handler.ServeHTTP(rec, req)
	res := response{status: rec.Code, text: rec.Body.String(), header: rec.Header()}
	if res.text != "" {
		_ = json.Unmarshal([]byte(res.text), &res.json)
	}
	return res
}

func scimEnv(t *testing.T) *appEnv {
	t.Helper()
	e := newAppEnv(t, "", map[string]string{"DUST_SCIM_TOKEN": scimToken, "DUST_SCIM_DEFAULT_ROLE": "editor"})
	if r := e.call("POST", "/users", map[string]string{"email": "ada@acme.example", "name": "Ada", "password": "correct horse battery"}); r.status != 201 {
		t.Fatalf("first admin: %d %s", r.status, r.text)
	}
	return e
}

var graceSCIM = map[string]any{
	"schemas":    []string{"urn:ietf:params:scim:schemas:core:2.0:User"},
	"externalId": "00u-grace",
	"userName":   "Grace@Acme.example",
	"name":       map[string]any{"givenName": "Grace", "familyName": "Hopper"},
	"emails":     []any{map[string]any{"value": "grace@acme.example", "type": "work", "primary": true}},
	"active":     true,
	// Okta sends a placeholder password; Dust ignores it.
	"password": "placeholder",
}

func wantSCIMError(t *testing.T, r response, status, scimType string) {
	t.Helper()
	equal(t, r.status, atoi(status))
	equal(t, r.obj()["schemas"], []any{"urn:ietf:params:scim:api:messages:2.0:Error"})
	equal(t, r.obj()["status"], status)
	if scimType != "" {
		equal(t, r.obj()["scimType"], scimType)
	}
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func TestSCIM(t *testing.T) {
	t.Run("off without DUST_SCIM_TOKEN, and refuses any other token", func(t *testing.T) {
		t.Parallel()
		off := newAppEnv(t, "", nil)
		equal(t, scimRaw(off, "GET", "/scim/v2/Users", nil, "").status, 404)
		e := scimEnv(t)
		r := scimRaw(e, "GET", "/scim/v2/Users", nil, "Bearer nope")
		wantSCIMError(t, r, "401", "")
		// A signed-in admin's session isn't a provisioning token either.
		r = scimRaw(e, "GET", "/scim/v2/Users", nil, "")
		wantSCIMError(t, r, "401", "")
	})

	t.Run("a lookup that finds nobody is an empty list (Entra's connection test)", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		r := scim(t, e, "GET", "/Users?filter="+url.QueryEscape(`userName eq "5c1f-not-a-user"`), nil)
		equal(t, r.status, 200)
		equal(t, r.header.Get("Content-Type"), "application/scim+json")
		equal(t, r.obj()["schemas"], []any{"urn:ietf:params:scim:api:messages:2.0:ListResponse"})
		equal(t, r.obj()["totalResults"], 0.0)
		equal(t, r.obj()["Resources"], []any{})
	})

	t.Run("creates a person, who is then found by userName in any case, or by externalId", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		r := scim(t, e, "POST", "/Users", graceSCIM)
		equal(t, r.status, 201)
		u := r.obj()
		id := u["id"].(string)
		equal(t, r.header.Get("Location"), "/scim/v2/Users/"+id)
		equal(t, []any{u["userName"], u["displayName"], u["externalId"], u["active"]}, []any{"grace@acme.example", "Grace Hopper", "00u-grace", true})
		equal(t, u["roles"], []any{map[string]any{"value": "editor", "primary": true}})
		equal(t, u["meta"].(map[string]any)["resourceType"], "User")
		// The person exists in Dust with the default role, and signs in through single sign-on.
		equal(t, e.store.CountUsers(), 2)
		for _, filter := range []string{`userName eq "GRACE@acme.example"`, `externalId eq "00u-grace"`, `emails[type eq "work"].value eq "grace@acme.example"`} {
			found := scim(t, e, "GET", "/Users?filter="+url.QueryEscape(filter), nil)
			equal(t, found.obj()["totalResults"], 1.0)
			equal(t, found.obj()["Resources"].([]any)[0].(map[string]any)["id"], id)
		}
		equal(t, scim(t, e, "GET", "/Users/"+id, nil).obj()["userName"], "grace@acme.example")
		wantSCIMError(t, scim(t, e, "POST", "/Users", graceSCIM), "409", "uniqueness")
	})

	t.Run("Entra turns someone off with a capitalised Replace on active; they're signed out and can't sign in", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		admin := signIn(t, e, "ada@acme.example", "correct horse battery")
		r := e.call("POST", "/users", map[string]string{"email": "alan@acme.example", "role": "viewer", "password": "a long enough password"}, bearer(admin)...)
		id := r.obj()["id"].(string)
		alan := signIn(t, e, "alan@acme.example", "a long enough password")
		off := scim(t, e, "PATCH", "/Users/"+id, map[string]any{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
			"Operations": []any{map[string]any{"op": "Replace", "path": "active", "value": false}}})
		equal(t, off.status, 200)
		equal(t, off.obj()["active"], false)
		equal(t, e.call("GET", "/tables", nil, bearer(alan)...).status, 401)
		equal(t, e.call("POST", "/auth/login", map[string]string{"email": "alan@acme.example", "password": "a long enough password"}).status, 401)
		// Admins see who is off.
		for _, u := range e.call("GET", "/users", nil, bearer(admin)...).list() {
			if m := u.(map[string]any); m["email"] == "alan@acme.example" {
				equal(t, m["active"], false)
			}
		}
		// Okta's way back on: a lowercase replace with no path and a value object.
		on := scim(t, e, "PATCH", "/Users/"+id, map[string]any{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
			"Operations": []any{map[string]any{"op": "replace", "value": map[string]any{"active": true}}}})
		equal(t, on.obj()["active"], true)
		signIn(t, e, "alan@acme.example", "a long enough password")
	})

	t.Run("PATCH and PUT change the name, email, role and externalId", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		id := scim(t, e, "POST", "/Users", graceSCIM).obj()["id"].(string)
		r := scim(t, e, "PATCH", "/Users/"+id, map[string]any{"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
			"Operations": []any{
				map[string]any{"op": "Replace", "path": "name.familyName", "value": "Murray Hopper"},
				map[string]any{"op": "Replace", "path": `emails[type eq "work"].value`, "value": "grace.hopper@acme.example"},
				map[string]any{"op": "Add", "path": "roles", "value": []any{map[string]any{"value": "admin", "primary": true}}},
			}})
		equal(t, r.status, 200)
		equal(t, []any{r.obj()["displayName"], r.obj()["userName"]}, []any{"Grace Murray Hopper", "grace.hopper@acme.example"})
		equal(t, r.obj()["roles"], []any{map[string]any{"value": "admin", "primary": true}})

		put := map[string]any{}
		for k, v := range graceSCIM {
			put[k] = v
		}
		put["displayName"] = "Amazing Grace"
		put["externalId"] = "00u-grace-2"
		put["roles"] = []any{map[string]any{"value": "viewer"}}
		r = scim(t, e, "PUT", "/Users/"+id, put)
		equal(t, r.status, 200)
		equal(t, []any{r.obj()["displayName"], r.obj()["userName"], r.obj()["externalId"]}, []any{"Amazing Grace", "grace@acme.example", "00u-grace-2"})
		equal(t, r.obj()["roles"], []any{map[string]any{"value": "viewer", "primary": true}})
	})

	t.Run("refuses what it can't do, in SCIM's error shape", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		wantSCIMError(t, scim(t, e, "GET", "/Users?filter="+url.QueryEscape(`title co "VP"`), nil), "400", "invalidFilter")
		wantSCIMError(t, scim(t, e, "GET", "/Users/usr_nobody", nil), "404", "")
		bad := map[string]any{"userName": "not-an-email", "schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:User"}}
		wantSCIMError(t, scim(t, e, "POST", "/Users", bad), "400", "invalidValue")
		badRole := map[string]any{}
		for k, v := range graceSCIM {
			badRole[k] = v
		}
		badRole["roles"] = []any{map[string]any{"value": "owner"}}
		wantSCIMError(t, scim(t, e, "POST", "/Users", badRole), "400", "invalidValue")
		id := scim(t, e, "POST", "/Users", graceSCIM).obj()["id"].(string)
		wantSCIMError(t, scim(t, e, "PATCH", "/Users/"+id, map[string]any{"Operations": []any{map[string]any{"op": "move", "path": "active", "value": false}}}), "400", "invalidValue")
	})

	t.Run("the first account it makes in an empty Dust is an admin, so nobody is locked out", func(t *testing.T) {
		t.Parallel()
		e := newAppEnv(t, "", map[string]string{"DUST_SCIM_TOKEN": scimToken})
		r := scim(t, e, "POST", "/Users", graceSCIM)
		equal(t, r.obj()["roles"], []any{map[string]any{"value": "admin", "primary": true}})
		equal(t, scim(t, e, "POST", "/Users", map[string]any{"userName": "b@acme.example"}).obj()["roles"], []any{map[string]any{"value": "viewer", "primary": true}})
	})

	t.Run("never turns off or deletes the last admin", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		ada := scim(t, e, "GET", "/Users?filter="+url.QueryEscape(`userName eq "ada@acme.example"`), nil).obj()["Resources"].([]any)[0].(map[string]any)["id"].(string)
		r := scim(t, e, "PATCH", "/Users/"+ada, map[string]any{"Operations": []any{map[string]any{"op": "replace", "path": "active", "value": false}}})
		wantSCIMError(t, r, "400", "mutability")
		equal(t, r.obj()["detail"], "Dust needs at least one admin: make someone else an admin first.")
		wantSCIMError(t, scim(t, e, "DELETE", "/Users/"+ada, nil), "400", "mutability")
	})

	t.Run("an admin it turned off can still be removed or demoted in People", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		ada := signIn(t, e, "ada@acme.example", "correct horse battery")
		boss := map[string]any{"userName": "boss@acme.example", "roles": []any{"admin"}}
		id := scim(t, e, "POST", "/Users", boss).obj()["id"].(string)
		scim(t, e, "PATCH", "/Users/"+id, map[string]any{"Operations": []any{map[string]any{"op": "replace", "path": "active", "value": false}}})
		equal(t, e.call("PATCH", "/users/"+id, map[string]any{"role": "viewer"}, bearer(ada)...).status, 200)
		equal(t, e.call("PATCH", "/users/"+id, map[string]any{"role": "admin"}, bearer(ada)...).status, 200)
		equal(t, e.call("DELETE", "/users/"+id, nil, bearer(ada)...).status, 200)
	})

	t.Run("deletes a person, and pages through everyone in a steady order", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		var ids []string
		for _, n := range []string{"b", "c", "d"} {
			u := map[string]any{"userName": n + "@acme.example", "schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:User"}}
			ids = append(ids, scim(t, e, "POST", "/Users", u).obj()["id"].(string))
		}
		page := scim(t, e, "GET", "/Users?startIndex=2&count=2", nil).obj()
		equal(t, []any{page["totalResults"], page["startIndex"], page["itemsPerPage"]}, []any{4.0, 2.0, 2.0})
		equal(t, page["Resources"].([]any)[0].(map[string]any)["userName"], "b@acme.example")
		del := scim(t, e, "DELETE", "/Users/"+ids[0], nil)
		equal(t, del.status, 204)
		wantSCIMError(t, scim(t, e, "GET", "/Users/"+ids[0], nil), "404", "")
		equal(t, scim(t, e, "GET", "/Users", nil).obj()["totalResults"], 3.0)
	})

	t.Run("describes itself: service provider config, schemas and resource types", func(t *testing.T) {
		t.Parallel()
		e := scimEnv(t)
		cfg := scim(t, e, "GET", "/ServiceProviderConfig", nil).obj()
		equal(t, cfg["patch"], map[string]any{"supported": true})
		equal(t, cfg["bulk"].(map[string]any)["supported"], false)
		equal(t, scim(t, e, "GET", "/Schemas", nil).obj()["totalResults"], 1.0)
		equal(t, scim(t, e, "GET", "/ResourceTypes", nil).obj()["Resources"].([]any)[0].(map[string]any)["endpoint"], "/Users")
	})
}
