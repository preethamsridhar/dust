package server

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Table and column names are at most core.MaxNameLen characters: a typed one that's longer is refused
// with a reason, a longer one from an import (a CSV header) is cut short so the import still works.
func TestNameLimit(t *testing.T) {
	e := newAppEnv(t, "", nil)
	long := strings.Repeat("é", core.MaxNameLen+1)
	fits := strings.Repeat("é", core.MaxNameLen)
	start := time.Now()
	refused := func(what string, r response) {
		t.Helper()
		if r.status != 400 || !strings.Contains(r.text, "200 characters") {
			t.Errorf("%s: %d %s", what, r.status, r.text)
		}
	}
	refused("new table", e.call("POST", "/tables", map[string]any{"name": long}))
	ok := e.call("POST", "/tables", map[string]any{"name": fits})
	if ok.status != 201 {
		t.Fatal(ok.status, ok.text)
	}
	id := ok.obj()["id"].(string)
	refused("renamed table", e.call("PATCH", "/tables/"+id, map[string]any{"name": long}))
	refused("new column", e.call("POST", "/tables/"+id+"/columns", map[string]any{"name": long}))
	col := path(e.call("GET", "/tables/"+id, nil).json, "columns", 0, "id").(string)
	refused("renamed column", e.call("PATCH", "/tables/"+id+"/columns/"+col, map[string]any{"name": long}))
	testutil.Within(t, "five name checks", time.Since(start), testutil.ColdCall)

	imp := e.call("POST", "/tables/import?name=Leads", strings.Repeat("h", 300)+",Email\nAda,ada@acme.example\n")
	if imp.status != 201 {
		t.Fatal(imp.status, imp.text)
	}
	name := path(e.call("GET", "/tables/"+imp.obj()["id"].(string), nil).json, "columns", 0, "name").(string)
	if utf8.RuneCountInString(name) != core.MaxNameLen {
		t.Fatalf("imported header kept %d characters", utf8.RuneCountInString(name))
	}
}
