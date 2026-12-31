package server

// Per-table sharing: a table can be kept to some people. Everyone else (bar admins) can't list,
// open, change, look up into or build an audience from it: to them it doesn't exist (404). The
// people it's shared with get viewer or editor on it, never more than their role in the Dust. Its
// owner (whoever kept it) and admins decide who sees it. Ask Dust works across every table, so it's
// off for someone any table is kept from.

import (
	"net/http"
	"sort"
	"strings"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

var levelRank = map[string]int{"viewer": 1, "editor": 2, "admin": 3}

var (
	errTableViewer = &HTTPError{403, "You can view this table but not change it: ask its owner or an admin."}
	errNotOwner    = &HTTPError{403, "Only this table's owner or an admin can change who sees it."}
	errAskDustOff  = &HTTPError{403, "Ask Dust works across every table, so it's off for you while some tables are kept from you: ask an admin."}
)

// tableLevel is what p may do with a table: admin, editor, viewer, or "" when it's kept from them.
func (a *app) tableLevel(p *principal, tableID string) string {
	if p == nil {
		return ""
	}
	if p.User == nil || p.Role == "admin" {
		return p.Role
	}
	share, err := a.Store.TableShare(tableID)
	if err != nil {
		return ""
	}
	if share == nil || share.Owner == p.User.ID {
		return p.Role
	}
	level, ok := share.People[p.User.ID]
	if !ok {
		return ""
	}
	if levelRank[level] < levelRank[p.Role] {
		return level
	}
	return p.Role
}

// hiddenTables is the ids of the tables kept from p (none for admins and the server token).
func (a *app) hiddenTables(p *principal) (map[string]bool, error) {
	if p == nil || p.User == nil || p.Role == "admin" {
		return nil, nil
	}
	return a.Store.HiddenTables(p.User.ID)
}

func (a *app) canSee(r *http.Request, tableID string) bool {
	return a.tableLevel(principalOf(r), tableID) != ""
}

// tableGate guards every /tables/{id} route by the caller's level on that table.
func (a *app) tableGate(pattern string, next http.HandlerFunc) http.HandlerFunc {
	_, path, _ := strings.Cut(pattern, " ")
	if !strings.HasPrefix(path, "/tables/{id}") {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		switch a.tableLevel(principalOf(r), r.PathValue("id")) {
		case "":
			_ = WriteJSON(w, 404, map[string]string{"error": "table not found"})
			return
		case "viewer":
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				_ = WriteJSON(w, errTableViewer.Status, map[string]string{"error": errTableViewer.Message})
				return
			}
		}
		next(w, r)
	}
}

type sharePerson struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
	Level string `json:"level,omitempty"`
}

func (a *app) person(id, level string) *sharePerson {
	u, err := a.Store.GetUser(id)
	if err != nil || u == nil {
		return nil
	}
	return &sharePerson{u.ID, u.Email, u.Name, level}
}

// canShare says whether p may change who sees a table: an admin, the owner of a kept table, or
// anyone who can edit an open one (keeping it makes them its owner).
func (a *app) canShare(p *principal, tableID string, share *store.Share) bool {
	if p.Role == "admin" {
		return true
	}
	if p.User == nil || p.Role == "viewer" {
		return false
	}
	if share == nil {
		return a.tableLevel(p, tableID) == "editor"
	}
	return share.Owner == p.User.ID
}

func (a *app) accessView(p *principal, tableID string) (map[string]any, error) {
	share, err := a.Store.TableShare(tableID)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"restricted": share != nil, "owner": nil, "people": []sharePerson{}, "canChange": a.canShare(p, tableID, share)}
	if out["canChange"] == true {
		users, err := a.Store.ListUsers()
		if err != nil {
			return nil, err
		}
		everyone := make([]sharePerson, len(users))
		for i, u := range users {
			everyone[i] = sharePerson{ID: u.ID, Email: u.Email, Name: u.Name}
		}
		out["everyone"] = everyone
	}
	if share != nil {
		if o := a.person(share.Owner, ""); o != nil {
			out["owner"] = o
		}
		people := []sharePerson{}
		for id, level := range share.People {
			if x := a.person(id, level); x != nil {
				people = append(people, *x)
			}
		}
		sort.Slice(people, func(i, j int) bool { return people[i].Email < people[j].Email })
		out["people"] = people
	}
	return out, nil
}

func (a *app) sharingRoutes(api func(string, Handler)) {
	api("GET /tables/{id}/access", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		v, err := a.accessView(principalOf(r), t.ID)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, v)
	})

	api("PUT /tables/{id}/access", func(w http.ResponseWriter, r *http.Request) error {
		t, err := a.table(r.PathValue("id"))
		if err != nil {
			return err
		}
		p := principalOf(r)
		share, err := a.Store.TableShare(t.ID)
		if err != nil {
			return err
		}
		if !a.canShare(p, t.ID, share) {
			return errNotOwner
		}
		var body struct {
			Restricted bool `json:"restricted"`
			People     []struct {
				ID    string `json:"id"`
				Level string `json:"level"`
			} `json:"people"`
		}
		if err := readBody(r, &body); err != nil {
			return err
		}
		var next *store.Share
		if body.Restricted {
			next = &store.Share{People: map[string]string{}}
			switch {
			case share != nil:
				next.Owner = share.Owner
			case p.User != nil:
				next.Owner = p.User.ID
			}
			for _, x := range body.People {
				if x.Level != "viewer" && x.Level != "editor" {
					return &HTTPError{400, "Share a table as viewer or editor."}
				}
				if u, err := a.Store.GetUser(x.ID); err != nil || u == nil {
					return &HTTPError{400, "Pick people who have an account in this Dust."}
				}
				if x.ID != next.Owner {
					next.People[x.ID] = x.Level
				}
			}
		}
		if err := a.Store.SetTableShare(t.ID, next); err != nil {
			return err
		}
		v, err := a.accessView(p, t.ID)
		if err != nil {
			return err
		}
		return WriteJSON(w, 200, v)
	})
}

// errPickLookup is the same answer a lookup into a table that doesn't exist gets.
var errPickLookup = &HTTPError{400, "pick a table to look up in"}

// looksUpHidden says whether a column config is a lookup into a table kept from the caller.
func (a *app) looksUpHidden(r *http.Request, raw any) bool {
	cfg, _ := raw.(map[string]any)
	if typ, _ := cfg["type"].(string); typ != "lookup" {
		return false
	}
	table, _ := cfg["table"].(string)
	return table != "" && !a.canSee(r, table)
}

// sourcesHidden says whether an audience reads a table kept from the caller.
func (a *app) sourcesHidden(r *http.Request, sources []AudienceSource) bool {
	for _, s := range sources {
		if s.TableID != "" && !a.canSee(r, s.TableID) {
			return true
		}
	}
	return false
}
