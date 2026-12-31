package cli

import (
	"reflect"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestListFlag(t *testing.T) {
	start := time.Now()
	var commas, semis listFlag
	_ = commas.Set("software, fintech")
	_ = commas.Set("CRO")
	// With a semicolon, only semicolons split: Prospeo's place names have commas in them.
	_ = semis.Set("Texas, United States; Austin, Texas, United States;")
	testutil.Within(t, "splitting flags", time.Since(start), time.Millisecond)
	if want := (listFlag{"software", "fintech", "CRO"}); !reflect.DeepEqual(commas, want) {
		t.Fatalf("got %q, want %q", commas, want)
	}
	if want := (listFlag{"Texas, United States", "Austin, Texas, United States"}); !reflect.DeepEqual(semis, want) {
		t.Fatalf("got %q, want %q", semis, want)
	}
}
