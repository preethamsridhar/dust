package server

// The audit log: who changed, ran or exported what, for admins. Every successful change through
// the API is recorded with the route's plain-English name, plus sign-ins, wrong passwords, single
// sign-on and SCIM. Reading isn't recorded, apart from exports. Cell values, prompts and keys are
// never written to it: only who, what, which table or person, and when.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/store"
)

// auditNames names each recorded route. A changing route missing here is recorded by its pattern.
var auditNames = map[string]string{
	"POST /tables":                                                "Created a table",
	"GET /backup":                                                 "Downloaded a backup",
	"PATCH /tables/{id}":                                          "Renamed or changed a table",
	"DELETE /tables/{id}":                                         "Deleted a table",
	"GET /tables/{id}/export.csv":                                 "Exported a table as CSV",
	"POST /tables/import":                                         "Imported a CSV",
	"POST /tables/import/sheets":                                  "Imported from Google Sheets",
	"POST /tables/import/postgres":                                "Imported from Postgres",
	"POST /tables/import/bigquery":                                "Imported from BigQuery",
	"POST /tables/import/snowflake":                               "Imported from Snowflake",
	"POST /tables/import/databricks":                              "Imported from Databricks",
	"POST /tables/find":                                           "Found people or companies",
	"POST /crm/{crm}/{object}/import":                             "Imported from a CRM",
	"POST /audiences":                                             "Created an audience",
	"PUT /tables/{id}/audience":                                   "Changed an audience",
	"DELETE /tables/{id}/audience":                                "Removed an audience",
	"POST /tables/{id}/audience/refresh":                          "Refreshed an audience",
	"POST /tables/{id}/columns":                                   "Added a column",
	"PATCH /tables/{id}/columns/{colId}":                          "Changed a column",
	"DELETE /tables/{id}/columns/{colId}":                         "Deleted a column",
	"POST /tables/{id}/columns/{colId}/run":                       "Ran a column",
	"POST /tables/{id}/columns/{colId}/stop":                      "Stopped a column",
	"POST /tables/{id}/columns/{colId}/refresh":                   "Refreshed a column",
	"POST /tables/{id}/columns/{colId}/save":                      "Saved a column for reuse",
	"POST /tables/{id}/columns/{colId}/prompts/{version}/restore": "Restored a prompt version",
	"POST /tables/{id}/run-all":                                   "Ran every column",
	"POST /tables/{id}/rows":                                      "Added rows",
	"PATCH /tables/{id}/rows/{rowId}":                             "Edited a cell",
	"DELETE /tables/{id}/rows":                                    "Deleted rows",
	"POST /tables/{id}/duplicates/merge":                          "Merged duplicates",
	"POST /tables/{id}/views":                                     "Saved a view",
	"PATCH /tables/{id}/views/{viewId}":                           "Changed a view",
	"DELETE /tables/{id}/views/{viewId}":                          "Deleted a view",
	"POST /tables/{id}/send":                                      "Sent rows to a campaign tool",
	"POST /tables/{id}/crm/{crm}/{object}/push":                   "Pushed rows to a CRM",
	"POST /tables/{id}/automations":                               "Made an automation",
	"PATCH /tables/{id}/automations/{aid}":                        "Changed an automation",
	"DELETE /tables/{id}/automations/{aid}":                       "Deleted an automation",
	"PUT /tables/{id}/crm-sync":                                   "Set up a CRM sync",
	"DELETE /tables/{id}/crm-sync":                                "Turned off a CRM sync",
	"POST /tables/{id}/crm-sync/run":                              "Ran a CRM sync",
	"POST /tables/{id}/sheets/export":                             "Exported to Google Sheets",
	"POST /tables/{id}/export/postgres":                           "Exported to Postgres",
	"POST /tables/{id}/export/bigquery":                           "Exported to BigQuery",
	"POST /tables/{id}/export/snowflake":                          "Exported to Snowflake",
	"POST /tables/{id}/export/databricks":                         "Exported to Databricks",
	"PUT /tables/{id}/refresh":                                    "Changed a refresh schedule",
	"POST /tables/{id}/refresh/run":                               "Refreshed a table",
	"POST /tables/{id}/hook":                                      "Turned on a webhook",
	"PATCH /tables/{id}/hook":                                     "Changed a webhook",
	"DELETE /tables/{id}/hook":                                    "Turned off a webhook",
	"POST /tables/{id}/hook/rotate":                               "Rotated a webhook secret",
	"POST /tables/{id}/proposals":                                 "Proposed a change",
	"POST /tables/{id}/saved-columns/{savedId}":                   "Added a saved column",
	"DELETE /saved-columns/{id}":                                  "Deleted a saved column",
	"POST /agent":                                                 "Asked Dust",
	"PUT /settings":                                               "Changed settings",
	"PUT /tables/{id}/access":                                     "Changed who can see a table",
	"POST /oauth/outreach/start":                                  "Connected a campaign tool",
	"DELETE /oauth/outreach":                                      "Disconnected a campaign tool",
	"POST /users":                                                 "Added a person",
	"PATCH /users/{id}":                                           "Changed a person",
	"DELETE /users/{id}":                                          "Removed a person",
	"POST /auth/logout":                                           "Signed out",
	"POST /auth/password":                                         "Changed their password",
}

// auditSkipped are changing routes that change nothing kept, so recording them is noise.
var auditSkipped = map[string]bool{
	"POST /tables/{id}/http-preview":    true,
	"POST /tables/{id}/formula/suggest": true,
	"POST /tables/{id}/duplicates":      true,
}

// actorOf names who a request is from, for the log.
func actorOf(p *principal) string {
	switch {
	case p == nil:
		return "someone"
	case p.User != nil:
		return p.User.Email
	case p.Via != "":
		return p.Via
	}
	return "someone"
}

// audit records an entry; a failure to record never fails what was done. Each part is cut to 200
// characters, since a wrong-password entry names whatever email was typed.
func (a *app) audit(actor, action, target string) {
	_ = a.Store.AddAudit(store.AuditEntry{At: a.now().UnixMilli(), Actor: clip(actor, 200), Action: clip(action, 200), Target: clip(target, 200)})
}

// statusWriter remembers the status a handler answered with.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer.
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush keeps streaming responses (server-sent events) working through the wrapper.
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// audited records a route's successful calls in the audit log. Reads go straight through.
func (a *app) audited(pattern string, next http.HandlerFunc) http.HandlerFunc {
	name, named := auditNames[pattern]
	if (strings.HasPrefix(pattern, "GET ") && !named) || auditSkipped[pattern] {
		return next
	}
	if !named {
		name = pattern
	}
	return func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w}
		next(sw, r)
		if sw.status != 0 && sw.status < 400 {
			target := r.PathValue("id")
			a.audit(actorOf(principalOf(r)), name, target)
		}
	}
}

func (a *app) auditRoutes(api func(string, Handler)) {
	api("GET /audit", func(w http.ResponseWriter, r *http.Request) error {
		before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 500 {
			limit = 100
		}
		entries, err := a.Store.Audit(before, limit)
		if err != nil {
			return err
		}
		out := make([]map[string]any, len(entries))
		for i, e := range entries {
			out[i] = map[string]any{"id": e.ID, "at": time.UnixMilli(e.At).UTC().Format(time.RFC3339), "actor": e.Actor, "action": e.Action}
			if e.Target != "" {
				out[i]["target"] = e.Target
			}
		}
		var next any
		if len(entries) == limit {
			next = entries[len(entries)-1].ID
		}
		return WriteJSON(w, 200, map[string]any{"entries": out, "next": next})
	})
}
