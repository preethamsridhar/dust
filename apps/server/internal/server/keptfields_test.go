package server

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/core"
	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestKeptFields(t *testing.T) {
	f := map[string]string{"first_name": "Jordan", "company_name": "Acme"}
	start := time.Now()
	hashed := keptFields(core.ColumnConfig{Type: "enrich", Recipe: "hashed_email", Output: "email"}, f)
	champ := keptFields(core.ColumnConfig{Type: "enrich", Recipe: "person_profile", Output: "company_name"}, f)
	other := keptFields(core.ColumnConfig{Type: "enrich", Recipe: "work_email", Output: "email"}, f)
	testutil.Within(t, "picking kept fields", time.Since(start), time.Millisecond)
	// A hash says nothing by itself: who it is comes with the cell, whatever the column shows.
	if hashed["first_name"] != "Jordan" || champ["company_name"] != "Acme" || other != nil {
		t.Fatal(hashed, champ, other)
	}
}
