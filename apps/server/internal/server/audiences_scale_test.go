package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// A large source: the first fill is a bulk write, and a refresh where nothing changed only reads.
func TestAudienceScale(t *testing.T) {
	s := memStore(t)
	bus := NewEventBus()
	runner := NewRunner(RunnerOptions{Store: s, Settings: NewSettings(s, map[string]string{}), Bus: bus})
	ops := &Ops{Store: s, Bus: bus, Runner: runner}
	const n = 20000
	data := make([][]string, n)
	for i := range data {
		life := "lead"
		if i%2 == 1 {
			life = "customer"
		}
		data[i] = []string{fmt.Sprintf("p%05d@acme.example", i), fmt.Sprintf("Person %d", i), life}
	}
	src, err := ops.TableFromRows("Contacts", []string{"Email", "Name", "Lifecycle"}, data)
	if err != nil {
		t.Fatal(err)
	}
	aud := &Audiences{Ops: ops}
	start := time.Now()
	_, au, err := aud.Create("Everyone", Audience{Key: "Email", Sources: []AudienceSource{{TableID: src.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	testutil.Within(t, "first fill of a 20,000-row audience", time.Since(start), 5*time.Second)
	if au.Rows != n {
		t.Fatal(au.Rows)
	}
	tables, _ := s.ListTables()
	var audID string
	for _, tb := range tables {
		if tb.Name == "Everyone" {
			audID = tb.ID
		}
	}
	start = time.Now()
	again, err := aud.Refresh(audID)
	if err != nil {
		t.Fatal(err)
	}
	testutil.Within(t, "refreshing a 20,000-row audience with nothing changed", time.Since(start), time.Second)
	if again.Added+again.Updated+again.Removed != 0 {
		t.Fatal(again)
	}
}
