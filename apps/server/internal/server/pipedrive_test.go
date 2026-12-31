package server

// Pipedrive as a CRM: push people with write-back, push again to update them, and import them.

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

const pipedriveToken = "pd-test-token"

// fakePipedrive keeps persons in memory and answers API v2's fields, search, list, create and update.
type fakePipedrive struct {
	mu      sync.Mutex
	persons []map[string]any
	next    int
}

func (f *fakePipedrive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("x-api-token") != pipedriveToken {
		writeFake(w, 401, map[string]any{"success": false, "error": "unauthorized access"})
		return
	}
	p := strings.TrimPrefix(r.URL.Path, "/api/v2")
	switch {
	case p == "/personFields":
		writeFake(w, 200, map[string]any{"success": true, "data": []any{
			map[string]any{"field_code": "name", "field_name": "Name", "field_type": "varchar", "is_custom_field": false},
			map[string]any{"field_code": strings.Repeat("a", 40), "field_name": "Title", "field_type": "varchar", "is_custom_field": true},
		}, "additional_data": map[string]any{"next_cursor": nil}})
	case p == "/persons/search":
		items := []any{}
		for _, pr := range f.persons {
			if email(pr) == r.URL.Query().Get("term") {
				items = append(items, map[string]any{"result_score": 1, "item": map[string]any{"id": pr["id"]}})
			}
		}
		writeFake(w, 200, map[string]any{"success": true, "data": map[string]any{"items": items}})
	case p == "/persons" && r.Method == "GET":
		writeFake(w, 200, map[string]any{"success": true, "data": f.persons, "additional_data": map[string]any{"next_cursor": nil}})
	case p == "/persons" && r.Method == "POST":
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		f.next++
		b["id"] = 500 + f.next
		b["add_time"] = "2026-12-31T09:00:00Z"
		f.persons = append(f.persons, b)
		writeFake(w, 200, map[string]any{"success": true, "data": b})
	case strings.HasPrefix(p, "/persons/") && r.Method == "PATCH":
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		for _, pr := range f.persons {
			if fmt.Sprint(pr["id"]) == strings.TrimPrefix(p, "/persons/") {
				for k, v := range b {
					pr[k] = v
				}
				writeFake(w, 200, map[string]any{"success": true, "data": pr})
				return
			}
		}
		writeFake(w, 404, map[string]any{"success": false, "error": "Person not found"})
	default:
		writeFake(w, 404, map[string]any{"success": false, "error": "no route"})
	}
}

func email(pr map[string]any) string {
	if l, ok := pr["emails"].([]any); ok && len(l) > 0 {
		return fmt.Sprint(l[0].(map[string]any)["value"])
	}
	return ""
}

func TestPipedriveCRM(t *testing.T) {
	t.Run("without a token it says how to add one", func(t *testing.T) {
		e := newCrmEnv(t, map[string]string{})
		id, col, _ := e.leads(people)
		start := time.Now()
		res := e.push(id, "pipedrive/persons", map[string]any{"mapping": map[string]any{col("Email"): "email"}})
		testutil.Within(t, "refusing a push with no token", time.Since(start), 50*time.Millisecond)
		if res.status != 400 || !strings.Contains(res.text, "Add a Pipedrive API token in Settings first") {
			t.Fatal(res.status, res.text)
		}
	})

	t.Run("people are created, written back, updated on the next push, and import into a new table", func(t *testing.T) {
		e := newCrmEnv(t, map[string]string{"PIPEDRIVE_API_TOKEN": pipedriveToken})
		id, col, _ := e.leads(people)
		title := strings.Repeat("a", 40)
		body := map[string]any{"mapping": map[string]any{col("Email"): "email", col("First name"): "first_name", col("Last name"): "last_name", col("Title"): title}, "writeBack": true}
		start := time.Now()
		first := e.waitForPush(e.push(id, "pipedrive/persons", body).obj()["id"].(string))
		testutil.Within(t, "pushing 3 rows to Pipedrive", time.Since(start), testutil.ColdCall)
		expectMatch(t, "first push", first, map[string]any{"status": "done", "created": 2, "updated": 0, "skipped": 1})
		expectMatch(t, "ids", e.columnValues(id, "Pipedrive person ID"), []any{"501", nil, "502"})
		if got := e.pd.persons[0]; got["first_name"] != "Ada" || got["custom_fields"].(map[string]any)[title] != "CTO" || email(got) != "ada@acme.example" {
			t.Fatal(got)
		}

		second := e.waitForPush(e.push(id, "pipedrive/persons", body).obj()["id"].(string))
		expectMatch(t, "second push", second, map[string]any{"status": "done", "created": 0, "updated": 2})
		if len(e.pd.persons) != 2 {
			t.Fatal(len(e.pd.persons))
		}

		start = time.Now()
		res := e.importCRM("pipedrive/persons", map[string]any{})
		testutil.Within(t, "importing 2 Pipedrive people", time.Since(start), testutil.ColdCall)
		if res.status != 201 {
			t.Fatal(res.status, res.text)
		}
		expectMatch(t, "import", res.obj(), map[string]any{"rows": 2, "table": map[string]any{"name": "Pipedrive persons"}})
		tid := path(res.json, "table", "id").(string)
		expectMatch(t, "emails", e.columnValues(tid, "Email"), []any{"ada@acme.example", "alan@bletchley.example"})
		expectMatch(t, "ids", e.columnValues(tid, "Pipedrive person ID"), []any{"501", "502"})

		// Kept in sync: a person added in Pipedrive comes into the imported table on the next pull.
		if set := e.call("PUT", "/tables/"+tid+"/crm-sync", map[string]any{"crm": "pipedrive", "object": "persons", "every": "daily", "pull": true}); set.status != 200 {
			t.Fatal(set.status, set.text)
		}
		e.pd.mu.Lock()
		e.pd.persons = append(e.pd.persons, map[string]any{"id": 777, "name": "Katherine Johnson", "add_time": time.Now().UTC().Format(time.RFC3339),
			"emails": []any{map[string]any{"value": "katherine@umbrella.example", "primary": true}}})
		e.pd.mu.Unlock()
		start = time.Now()
		run := e.call("POST", "/tables/"+tid+"/crm-sync/run", nil)
		testutil.Within(t, "a pull of 3 Pipedrive people", time.Since(start), testutil.ColdCall)
		expectMatch(t, "pull", path(run.json, "last"), map[string]any{"status": "done", "added": 1, "updated": 0, "summary": "Pulled 1 new Pipedrive person."})
		expectMatch(t, "emails after pull", e.columnValues(tid, "Email"), []any{"ada@acme.example", "alan@bletchley.example", "katherine@umbrella.example"})
	})
}
