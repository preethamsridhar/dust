package server

// SCIM 2.0 provisioning (RFC 7643, RFC 7644), Users only: an identity provider such as Okta or
// Microsoft Entra ID creates, updates, turns off and deletes Dust accounts by itself. It lives at
// /scim/v2 once DUST_SCIM_TOKEN is set, which the provider sends as a bearer token.
//
// A SCIM user's userName is their email in Dust. People it creates have no password: they sign in
// through single sign-on. active=false turns an account off (signed out, can't sign in) until
// active=true. The role comes from the SCIM roles attribute (admin, editor or viewer), else
// DUST_SCIM_DEFAULT_ROLE (viewer unless set). Dust never lets SCIM turn off or remove the last admin.
//
// It accepts both providers' PATCH shapes: Entra's capitalised ops with a path ("Replace" on
// "active", emails[type eq "work"].value) and Okta's lowercase replace with a value object.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

const (
	scimUserSchema = "urn:ietf:params:scim:schemas:core:2.0:User"
	scimListSchema = "urn:ietf:params:scim:api:messages:2.0:ListResponse"
	scimErrSchema  = "urn:ietf:params:scim:api:messages:2.0:Error"
	scimMaxPage    = 200
)

type scimError struct {
	status   int
	scimType string
	detail   string
}

func (e *scimError) Error() string { return e.detail }

func scimBad(scimType, detail string) *scimError { return &scimError{400, scimType, detail} }

func writeSCIM(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeSCIMError(w http.ResponseWriter, e *scimError) {
	body := map[string]any{"schemas": []string{scimErrSchema}, "status": strconv.Itoa(e.status), "detail": e.detail}
	if e.scimType != "" {
		body["scimType"] = e.scimType
	}
	writeSCIM(w, e.status, body)
}

// scimUser is a User as a provider sends it.
type scimUser struct {
	UserName    string `json:"userName"`
	ExternalID  string `json:"externalId"`
	DisplayName string `json:"displayName"`
	Name        struct {
		Formatted  string `json:"formatted"`
		GivenName  string `json:"givenName"`
		FamilyName string `json:"familyName"`
	} `json:"name"`
	Emails []struct {
		Value   string `json:"value"`
		Type    string `json:"type"`
		Primary any    `json:"primary"`
	} `json:"emails"`
	Active any               `json:"active"`
	Roles  []json.RawMessage `json:"roles"`
}

// scimBool reads a SCIM boolean, which some providers send as "True" or "False".
func scimBool(v any) (bool, bool) {
	switch x := v.(type) {
	case bool:
		return x, true
	case string:
		if b, err := strconv.ParseBool(strings.ToLower(x)); err == nil {
			return b, true
		}
	}
	return false, false
}

func isEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s
}

// email is the account's email: userName when it is one, else the primary or work email.
func (u scimUser) email() string {
	if e := strings.ToLower(strings.TrimSpace(u.UserName)); isEmail(e) {
		return e
	}
	best := ""
	for _, e := range u.Emails {
		v := strings.ToLower(strings.TrimSpace(e.Value))
		if p, _ := scimBool(e.Primary); p || (best == "" && (e.Type == "work" || e.Type == "")) {
			best = v
		}
	}
	if isEmail(best) {
		return best
	}
	return ""
}

func (u scimUser) displayName() string {
	if n := strings.TrimSpace(u.DisplayName); n != "" {
		return n
	}
	if n := strings.TrimSpace(u.Name.Formatted); n != "" {
		return n
	}
	return strings.TrimSpace(u.Name.GivenName + " " + u.Name.FamilyName)
}

// roleOf reads the role from SCIM roles: the primary one, else the first. "" when none is given.
func roleOf(raw []json.RawMessage) (string, *scimError) {
	var chosen string
	for i, r := range raw {
		var s string
		var o struct {
			Value   string `json:"value"`
			Primary any    `json:"primary"`
		}
		if json.Unmarshal(r, &s) == nil {
			o.Value = s
		} else if json.Unmarshal(r, &o) != nil {
			return "", scimBad("invalidValue", "A role is admin, editor or viewer.")
		}
		if p, _ := scimBool(o.Primary); p || i == 0 {
			chosen = strings.ToLower(strings.TrimSpace(o.Value))
		}
	}
	if chosen != "" && !roles[chosen] {
		return "", scimBad("invalidValue", "A role is admin, editor or viewer.")
	}
	return chosen, nil
}

func (a *app) scimDefaultRole() string {
	if r := strings.TrimSpace(a.Settings.env["DUST_SCIM_DEFAULT_ROLE"]); roles[r] {
		return r
	}
	return "viewer"
}

func scimResource(u store.User, sc store.SCIM) map[string]any {
	given, family, _ := strings.Cut(u.Name, " ")
	r := map[string]any{
		"schemas":     []string{scimUserSchema},
		"id":          u.ID,
		"userName":    u.Email,
		"displayName": u.Name,
		"name":        map[string]any{"formatted": u.Name, "givenName": given, "familyName": family},
		"emails":      []any{map[string]any{"value": u.Email, "type": "work", "primary": true}},
		"active":      sc.Active,
		"roles":       []any{map[string]any{"value": u.Role, "primary": true}},
		"meta":        map[string]any{"resourceType": "User", "created": u.CreatedAt, "location": "/scim/v2/Users/" + u.ID},
	}
	if sc.ExternalID != "" {
		r["externalId"] = sc.ExternalID
	}
	return r
}

var scimFilter = regexp.MustCompile(`(?i)^\s*(userName|externalId|emails(?:\[type eq "work"\])?(?:\.value)?)\s+eq\s+"((?:[^"\\]|\\.)*)"\s*$`)

// lastAdmin is the refusal when a change would leave no active admin.
func (a *app) lastAdmin(before store.User, beforeActive bool, role string, active bool) *scimError {
	if before.Role == "admin" && beforeActive && (role != "admin" || !active) && a.Store.CountAdmins() <= 1 {
		return scimBad("mutability", errLastAdmin.Message)
	}
	return nil
}

// account is a Dust user as SCIM changes it.
type account struct {
	user   store.User
	scim   store.SCIM
	before store.User
	was    bool // active before
}

func (a *app) loadAccount(id string) (*account, *scimError) {
	u, err := a.Store.GetUser(id)
	if err != nil {
		return nil, &scimError{500, "", err.Error()}
	}
	if u == nil {
		return nil, &scimError{404, "", "User " + id + " not found."}
	}
	sc, err := a.Store.UserSCIM(id)
	if err != nil {
		return nil, &scimError{500, "", err.Error()}
	}
	return &account{user: *u, scim: sc, before: *u, was: sc.Active}, nil
}

// save checks and stores an account's changes.
func (a *app) saveAccount(acc *account) *scimError {
	if !isEmail(acc.user.Email) {
		return scimBad("invalidValue", "userName must be an email address.")
	}
	if acc.user.Email != acc.before.Email {
		if other, _ := a.Store.FindUserByEmail(acc.user.Email); other != nil && other.ID != acc.user.ID {
			return &scimError{409, "uniqueness", acc.user.Email + " already has an account."}
		}
	}
	if e := a.lastAdmin(acc.before, acc.was, acc.user.Role, acc.scim.Active); e != nil {
		return e
	}
	if strings.TrimSpace(acc.user.Name) == "" {
		acc.user.Name, _, _ = strings.Cut(acc.user.Email, "@")
	}
	if err := a.Store.UpdateUser(acc.user); err != nil {
		return &scimError{500, "", err.Error()}
	}
	if err := a.Store.SetUserSCIM(acc.user.ID, acc.scim); err != nil {
		return &scimError{500, "", err.Error()}
	}
	return nil
}

// applyUser sets everything a full User carries (POST and PUT).
func (a *app) applyUser(acc *account, in scimUser) *scimError {
	acc.user.Email = in.email()
	if acc.user.Email == "" {
		return scimBad("invalidValue", "userName must be an email address.")
	}
	acc.user.Name = in.displayName()
	role, e := roleOf(in.Roles)
	if e != nil {
		return e
	}
	if role != "" {
		acc.user.Role = role
	}
	acc.scim.ExternalID = in.ExternalID
	acc.scim.Active = true
	if in.Active != nil {
		b, ok := scimBool(in.Active)
		if !ok {
			return scimBad("invalidValue", "active must be true or false.")
		}
		acc.scim.Active = b
	}
	return nil
}

var workEmailPath = regexp.MustCompile(`(?i)^emails(\[.*\])?(\.value)?$`)
var rolesPath = regexp.MustCompile(`(?i)^roles(\[.*\])?(\.value)?$`)

// applyPatch applies one PATCH operation's path and value.
func applyPatch(acc *account, op, path string, value json.RawMessage) *scimError {
	str := func() (string, *scimError) {
		var s string
		if err := json.Unmarshal(value, &s); err != nil {
			// Some providers wrap a single value in a list.
			var l []struct {
				Value string `json:"value"`
			}
			if json.Unmarshal(value, &l) != nil || len(l) == 0 {
				return "", scimBad("invalidValue", path+" must be text.")
			}
			s = l[0].Value
		}
		return strings.TrimSpace(s), nil
	}
	given, family, _ := strings.Cut(acc.user.Name, " ")
	lower := strings.ToLower(path)
	if op == "remove" {
		if lower == "externalid" {
			acc.scim.ExternalID = ""
		}
		return nil // nothing else Dust keeps can be removed
	}
	switch {
	case lower == "active":
		var v any
		_ = json.Unmarshal(value, &v)
		b, ok := scimBool(v)
		if !ok {
			return scimBad("invalidValue", "active must be true or false.")
		}
		acc.scim.Active = b
	case lower == "username":
		s, e := str()
		if e != nil {
			return e
		}
		acc.user.Email = strings.ToLower(s)
	case lower == "displayname", lower == "name.formatted":
		s, e := str()
		if e != nil {
			return e
		}
		acc.user.Name = s
	case lower == "name.givenname":
		s, e := str()
		if e != nil {
			return e
		}
		acc.user.Name = strings.TrimSpace(s + " " + family)
	case lower == "name.familyname":
		s, e := str()
		if e != nil {
			return e
		}
		acc.user.Name = strings.TrimSpace(given + " " + s)
	case lower == "externalid":
		s, e := str()
		if e != nil {
			return e
		}
		acc.scim.ExternalID = s
	case workEmailPath.MatchString(path):
		s, e := str()
		if e != nil {
			return e
		}
		acc.user.Email = strings.ToLower(s)
	case rolesPath.MatchString(path):
		var list []json.RawMessage
		if json.Unmarshal(value, &list) != nil {
			list = []json.RawMessage{value}
		}
		role, e := roleOf(list)
		if e != nil {
			return e
		}
		if role != "" {
			acc.user.Role = role
		}
	case lower == "":
		// Okta's shape: no path, and an object of attributes to set.
		var obj map[string]json.RawMessage
		if json.Unmarshal(value, &obj) != nil {
			return scimBad("invalidValue", "A PATCH without a path needs an object value.")
		}
		for k, v := range obj {
			if k == "name" {
				var n map[string]json.RawMessage
				_ = json.Unmarshal(v, &n)
				for nk, nv := range n {
					if e := applyPatch(acc, op, "name."+nk, nv); e != nil {
						return e
					}
				}
				continue
			}
			if strings.EqualFold(k, "schemas") || strings.EqualFold(k, "password") {
				continue
			}
			if e := applyPatch(acc, op, k, v); e != nil {
				return e
			}
		}
	}
	// Anything else (a title, phone numbers, ...) isn't kept by Dust and is accepted as is.
	return nil
}

func readSCIM(r *http.Request, v any) *scimError {
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(v); err != nil {
		return scimBad("invalidSyntax", "The body isn't valid JSON.")
	}
	return nil
}

func (a *app) scimRoutes(mux *http.ServeMux) {
	handle := func(pattern string, h func(w http.ResponseWriter, r *http.Request) *scimError) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(method+" /scim/v2"+path, func(w http.ResponseWriter, r *http.Request) {
			token := a.Settings.env["DUST_SCIM_TOKEN"]
			if token == "" {
				_ = WriteJSON(w, 404, map[string]string{"error": "not found"})
				return
			}
			if !SafeEqual(r.Header.Get("Authorization"), "Bearer "+token) {
				writeSCIMError(w, &scimError{401, "", "A valid SCIM bearer token is required."})
				return
			}
			if e := h(w, r); e != nil {
				writeSCIMError(w, e)
			}
		})
	}

	handle("GET /Users", func(w http.ResponseWriter, r *http.Request) *scimError {
		users, err := a.Store.ListUsers()
		if err != nil {
			return &scimError{500, "", err.Error()}
		}
		if f := strings.TrimSpace(r.URL.Query().Get("filter")); f != "" {
			m := scimFilter.FindStringSubmatch(f)
			if m == nil {
				return scimBad("invalidFilter", `Dust filters users by userName, externalId or emails with eq, like userName eq "ada@acme.example".`)
			}
			attr, want := strings.ToLower(m[1]), strings.ReplaceAll(m[2], `\"`, `"`)
			var kept []store.User
			for _, u := range users {
				match := false
				if attr == "externalid" {
					sc, _ := a.Store.UserSCIM(u.ID)
					match = sc.ExternalID != "" && sc.ExternalID == want
				} else {
					match = strings.EqualFold(u.Email, strings.TrimSpace(want))
				}
				if match {
					kept = append(kept, u)
				}
			}
			users = kept
		}
		total := len(users)
		start, _ := strconv.Atoi(r.URL.Query().Get("startIndex"))
		if start < 1 {
			start = 1
		}
		count := scimMaxPage
		if c := r.URL.Query().Get("count"); c != "" {
			if n, err := strconv.Atoi(c); err == nil {
				count = min(max(n, 0), scimMaxPage)
			}
		}
		page := []any{}
		for i := start - 1; i < total && len(page) < count; i++ {
			sc, _ := a.Store.UserSCIM(users[i].ID)
			page = append(page, scimResource(users[i], sc))
		}
		writeSCIM(w, 200, map[string]any{"schemas": []string{scimListSchema}, "totalResults": total, "startIndex": start, "itemsPerPage": len(page), "Resources": page})
		return nil
	})

	handle("POST /Users", func(w http.ResponseWriter, r *http.Request) *scimError {
		var in scimUser
		if e := readSCIM(r, &in); e != nil {
			return e
		}
		acc := &account{user: store.User{Role: a.scimDefaultRole()}, was: true}
		if e := a.applyUser(acc, in); e != nil {
			return e
		}
		if existing, _ := a.Store.FindUserByEmail(acc.user.Email); existing != nil {
			return &scimError{409, "uniqueness", acc.user.Email + " already has an account."}
		}
		if a.Store.CountUsers() == 0 {
			// Like the first account made in People: an empty Dust's first account is its admin.
			acc.user.Role = "admin"
		}
		name := acc.user.Name
		if name == "" {
			name, _, _ = strings.Cut(acc.user.Email, "@")
		}
		// No password: people provisioned by SCIM sign in through single sign-on.
		u, err := a.Store.CreateUser(acc.user.Email, name, acc.user.Role, "sso-only")
		if errors.Is(err, store.ErrEmailTaken) {
			return &scimError{409, "uniqueness", acc.user.Email + " already has an account."}
		}
		if err != nil {
			return &scimError{500, "", err.Error()}
		}
		if err := a.Store.SetUserSCIM(u.ID, acc.scim); err != nil {
			return &scimError{500, "", err.Error()}
		}
		a.audit("SCIM", "Added "+u.Email, u.ID)
		w.Header().Set("Location", "/scim/v2/Users/"+u.ID)
		writeSCIM(w, 201, scimResource(u, acc.scim))
		return nil
	})

	handle("GET /Users/{id}", func(w http.ResponseWriter, r *http.Request) *scimError {
		acc, e := a.loadAccount(r.PathValue("id"))
		if e != nil {
			return e
		}
		writeSCIM(w, 200, scimResource(acc.user, acc.scim))
		return nil
	})

	handle("PUT /Users/{id}", func(w http.ResponseWriter, r *http.Request) *scimError {
		acc, e := a.loadAccount(r.PathValue("id"))
		if e != nil {
			return e
		}
		var in scimUser
		if e := readSCIM(r, &in); e != nil {
			return e
		}
		if e := a.applyUser(acc, in); e != nil {
			return e
		}
		if e := a.saveAccount(acc); e != nil {
			return e
		}
		a.auditSCIMChange(acc)
		writeSCIM(w, 200, scimResource(acc.user, acc.scim))
		return nil
	})

	handle("PATCH /Users/{id}", func(w http.ResponseWriter, r *http.Request) *scimError {
		acc, e := a.loadAccount(r.PathValue("id"))
		if e != nil {
			return e
		}
		var body struct {
			Operations []struct {
				Op    string          `json:"op"`
				Path  string          `json:"path"`
				Value json.RawMessage `json:"value"`
			} `json:"Operations"`
		}
		if e := readSCIM(r, &body); e != nil {
			return e
		}
		for _, op := range body.Operations {
			name := strings.ToLower(op.Op)
			if name != "add" && name != "replace" && name != "remove" {
				return scimBad("invalidValue", fmt.Sprintf("%q isn't a PATCH operation: use add, replace or remove.", op.Op))
			}
			if e := applyPatch(acc, name, strings.TrimSpace(op.Path), op.Value); e != nil {
				return e
			}
		}
		if e := a.saveAccount(acc); e != nil {
			return e
		}
		a.auditSCIMChange(acc)
		writeSCIM(w, 200, scimResource(acc.user, acc.scim))
		return nil
	})

	handle("DELETE /Users/{id}", func(w http.ResponseWriter, r *http.Request) *scimError {
		acc, e := a.loadAccount(r.PathValue("id"))
		if e != nil {
			return e
		}
		if e := a.lastAdmin(acc.user, acc.was, "", false); e != nil {
			return e
		}
		if err := a.Store.DeleteUser(acc.user.ID); err != nil {
			return &scimError{500, "", err.Error()}
		}
		a.audit("SCIM", "Removed "+acc.user.Email, acc.user.ID)
		writeSCIM(w, 204, nil)
		return nil
	})

	handle("GET /ServiceProviderConfig", func(w http.ResponseWriter, r *http.Request) *scimError {
		writeSCIM(w, 200, map[string]any{
			"schemas":          []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
			"documentationUri": "https://github.com/preethamsridhar/dust#team-accounts-viewers-editors-and-admins",
			"patch":            map[string]any{"supported": true},
			"bulk":             map[string]any{"supported": false, "maxOperations": 0, "maxPayloadSize": 0},
			"filter":           map[string]any{"supported": true, "maxResults": scimMaxPage},
			"changePassword":   map[string]any{"supported": false},
			"sort":             map[string]any{"supported": false},
			"etag":             map[string]any{"supported": false},
			"authenticationSchemes": []any{map[string]any{"type": "oauthbearertoken", "name": "Bearer token",
				"description": "The DUST_SCIM_TOKEN set on the server.", "primary": true}},
		})
		return nil
	})

	handle("GET /Schemas", func(w http.ResponseWriter, r *http.Request) *scimError {
		attr := func(name, typ string, required bool, uniqueness string) map[string]any {
			return map[string]any{"name": name, "type": typ, "multiValued": false, "required": required, "caseExact": false,
				"mutability": "readWrite", "returned": "default", "uniqueness": uniqueness}
		}
		user := map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"}, "id": scimUserSchema, "name": "User",
			"description": "A Dust account", "attributes": []any{attr("userName", "string", true, "server"), attr("displayName", "string", false, "none"),
				attr("externalId", "string", false, "none"), attr("active", "boolean", false, "none")}}
		writeSCIM(w, 200, map[string]any{"schemas": []string{scimListSchema}, "totalResults": 1, "startIndex": 1, "itemsPerPage": 1, "Resources": []any{user}})
		return nil
	})

	handle("GET /ResourceTypes", func(w http.ResponseWriter, r *http.Request) *scimError {
		rt := map[string]any{"schemas": []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"}, "id": "User", "name": "User",
			"endpoint": "/Users", "schema": scimUserSchema}
		writeSCIM(w, 200, map[string]any{"schemas": []string{scimListSchema}, "totalResults": 1, "startIndex": 1, "itemsPerPage": 1, "Resources": []any{rt}})
		return nil
	})
}

// auditSCIMChange records a PUT or PATCH, naming a turn off or on.
func (a *app) auditSCIMChange(acc *account) {
	action := "Changed "
	switch {
	case acc.was && !acc.scim.Active:
		action = "Turned off "
	case !acc.was && acc.scim.Active:
		action = "Turned back on "
	}
	a.audit("SCIM", action+acc.user.Email, acc.user.ID)
}
