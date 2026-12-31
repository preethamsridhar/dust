package server

// Attio as a CRM: push people with write-back, push again to update them, import and keep in sync.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const attioToken = "attio-test-token"

// fakeAttio keeps people in memory and answers REST v2's attributes, upsert, update and query.
type fakeAttio struct {
	mu     sync.Mutex
	people []map[string]any // {"id": "...", "created_at": "...", "values": {slug: [value objects]}}
	next   int
}

func attioEmail(p map[string]any) string {
	if l, ok := p["values"].(map[string]any)["email_addresses"].([]any); ok && len(l) > 0 {
		return fmt.Sprint(l[0].(map[string]any)["email_address"])
	}
	return ""
}

// attioStore turns written values into stored value objects, adding to lists.
func attioStore(p map[string]any, values map[string]any) {
	stored := p["values"].(map[string]any)
	for k, v := range values {
		switch k {
		case "email_addresses":
			for _, e := range v.([]any) {
				if attioEmail(p) != e {
					stored[k] = append(asList(stored[k]), map[string]any{"email_address": e, "active_until": nil})
				}
			}
		case "name":
			n := v.(map[string]any)
			stored[k] = []any{map[string]any{"first_name": n["first_name"], "last_name": n["last_name"], "full_name": n["full_name"], "active_until": nil}}
		default:
			stored[k] = []any{map[string]any{"value": v, "active_until": nil}}
		}
	}
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func (f *fakeAttio) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+attioToken {
		writeFake(w, 401, map[string]any{"status_code": 401, "type": "auth_error", "code": "invalid_token", "message": "Invalid token"})
		return
	}
	var b map[string]any
	_ = json.NewDecoder(r.Body).Decode(&b)
	values, _ := path(b, "data", "values").(map[string]any)
	p := r.URL.Path
	switch {
	case p == "/v2/objects/people/attributes":
		writeFake(w, 200, map[string]any{"data": []any{
			map[string]any{"api_slug": "name", "title": "Name", "type": "personal-name", "is_writable": true, "is_multiselect": false, "is_archived": false},
			map[string]any{"api_slug": "email_addresses", "title": "Email addresses", "type": "email-address", "is_writable": true, "is_multiselect": true, "is_archived": false},
			map[string]any{"api_slug": "job_title", "title": "Job title", "type": "text", "is_writable": true, "is_multiselect": false, "is_archived": false},
		}})
	case p == "/v2/objects/people/records" && r.Method == "PUT":
		if r.URL.Query().Get("matching_attribute") != "email_addresses" || r.URL.Query().Get("multiselect_values") != "add" {
			writeFake(w, 400, map[string]any{"status_code": 400, "code": "value_not_found", "message": "bad query " + r.URL.RawQuery})
			return
		}
		email := fmt.Sprint(values["email_addresses"].([]any)[0])
		for _, pr := range f.people {
			if attioEmail(pr) == email {
				attioStore(pr, values)
				writeFake(w, 200, map[string]any{"data": map[string]any{"id": map[string]any{"record_id": pr["id"]}, "upsert_result": "updated"}})
				return
			}
		}
		f.next++
		pr := map[string]any{"id": fmt.Sprintf("rec-%d", f.next), "created_at": "2026-12-31T09:00:00.000000000Z", "values": map[string]any{}}
		attioStore(pr, values)
		f.people = append(f.people, pr)
		writeFake(w, 200, map[string]any{"data": map[string]any{"id": map[string]any{"record_id": pr["id"]}, "upsert_result": "created"}})
	case strings.HasPrefix(p, "/v2/objects/people/records/") && r.Method == "PATCH":
		for _, pr := range f.people {
			if pr["id"] == strings.TrimPrefix(p, "/v2/objects/people/records/") {
				attioStore(pr, values)
				writeFake(w, 200, map[string]any{"data": map[string]any{"id": map[string]any{"record_id": pr["id"]}}})
				return
			}
		}
		writeFake(w, 404, map[string]any{"status_code": 404, "code": "not_found", "message": "Record not found."})
	case p == "/v2/objects/people/records/query":
		offset, limit := int(b["offset"].(float64)), int(b["limit"].(float64))
		data := []any{}
		for i := offset; i < len(f.people) && i < offset+limit; i++ {
			pr := f.people[i]
			data = append(data, map[string]any{"id": map[string]any{"record_id": pr["id"]}, "created_at": pr["created_at"], "values": pr["values"]})
		}
		writeFake(w, 200, map[string]any{"data": data})
	default:
		writeFake(w, 404, map[string]any{"status_code": 404, "code": "not_found", "message": "no route"})
	}
}

func TestAttioCRM(t *testing.T) {
	t.Run("without a token it says how to add one", func(t *testing.T) {
		e := newCrmEnv(t, map[string]string{})
		id, col, _ := e.leads(people)
		start := time.Now()
		res := e.push(id, "attio/people", map[string]any{"mapping": map[string]any{col("Email"): "email_addresses"}})
		testutil.Within(t, "refusing a push with no token", time.Since(start), 50*time.Millisecond)
		if res.status != 400 || !strings.Contains(res.text, "Add an Attio access token in Settings first") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("people are created, written back, updated on the next push, and import into a new table", func(t *testing.T) {
		e := newCrmEnv(t, map[string]string{"ATTIO_API_TOKEN": attioToken})
		id, col, _ := e.leads(people)
		body := map[string]any{"mapping": map[string]any{col("Email"): "email_addresses", col("First name"): "first_name", col("Last name"): "last_name", col("Title"): "job_title"}, "writeBack": true}
		start := time.Now()
		first := e.waitForPush(e.push(id, "attio/people", body).obj()["id"].(string))
		testutil.Within(t, "pushing 3 rows to Attio", time.Since(start), testutil.ColdCall)
		expectMatch(t, "first push", first, map[string]any{"status": "done", "created": 2, "updated": 0, "skipped": 1})
		expectMatch(t, "ids", e.columnValues(id, "Attio person ID"), []any{"rec-1", nil, "rec-2"})
		ada := e.at.people[0]["values"].(map[string]any)
		expectMatch(t, "ada", ada, map[string]any{"name": []any{map[string]any{"first_name": "Ada", "last_name": "Lovelace", "full_name": "Ada Lovelace"}}, "job_title": []any{map[string]any{"value": "CTO"}}})

		second := e.waitForPush(e.push(id, "attio/people", body).obj()["id"].(string))
		expectMatch(t, "second push", second, map[string]any{"status": "done", "created": 0, "updated": 2})
		if len(e.at.people) != 2 {
			t.Fatal(len(e.at.people))
		}

		start = time.Now()
		res := e.importCRM("attio/people", map[string]any{})
		testutil.Within(t, "importing 2 Attio people", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "import", res.obj(), map[string]any{"rows": 2, "table": map[string]any{"name": "Attio people"}})
		tid := path(res.json, "table", "id").(string)
		expectMatch(t, "emails", e.columnValues(tid, "Email addresses"), []any{"ada@acme.example", "alan@bletchley.example"})
		expectMatch(t, "ids", e.columnValues(tid, "Attio person ID"), []any{"rec-1", "rec-2"})

		// Kept in sync: a person added in Attio comes into the imported table on the next pull.
		if set := e.call("PUT", "/tables/"+tid+"/crm-sync", map[string]any{"crm": "attio", "object": "people", "every": "daily", "pull": true}); set.status != 200 {
			t.Fatal(set.status, set.text)
		}
		e.at.mu.Lock()
		e.at.people = append(e.at.people, map[string]any{"id": "rec-77", "created_at": time.Now().UTC().Format(time.RFC3339Nano), "values": map[string]any{
			"name":            []any{map[string]any{"first_name": "Katherine", "last_name": "Johnson", "full_name": "Katherine Johnson"}},
			"email_addresses": []any{map[string]any{"email_address": "katherine@umbrella.example", "active_until": nil}}}})
		e.at.mu.Unlock()
		start = time.Now()
		run := e.call("POST", "/tables/"+tid+"/crm-sync/run", nil)
		testutil.Within(t, "a pull of 3 Attio people", time.Since(start), testutil.ColdCall)
		expectMatch(t, "pull", path(run.json, "last"), map[string]any{"status": "done", "added": 1, "updated": 0, "summary": "Pulled 1 new Attio person."})
		expectMatch(t, "emails after pull", e.columnValues(tid, "Email addresses"), []any{"ada@acme.example", "alan@bletchley.example", "katherine@umbrella.example"})
	})
}
