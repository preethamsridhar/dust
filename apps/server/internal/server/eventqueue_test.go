package server

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// A browser that stops reading (a laptop asleep, its connection still open) used to let events pile
// up without limit. Past maxPendingEvents the queue holds one reload instead: the page re-reads the
// table when it wakes.
func TestEventQueue(t *testing.T) {
	var q eventQueue
	q.add(Event{Type: "cell"})
	q.add(Event{Type: "cell"})
	if got := q.take(); len(got) != 2 {
		t.Fatal(got)
	}
	start := time.Now()
	for range 3 * maxPendingEvents {
		q.add(Event{Type: "cell"})
	}
	testutil.Within(t, "queueing 3x the limit", time.Since(start), 50*time.Millisecond)
	if n := len(q.events); n > maxPendingEvents {
		t.Fatalf("%d events held", n)
	}
	got := q.take()
	if len(got) != 1 || got[0].Type != "reload" {
		t.Fatalf("%d events, first %v", len(got), got[0])
	}
	// After that it queues normally again.
	q.add(Event{Type: "cell"})
	if got := q.take(); len(got) != 1 || got[0].Type != "cell" {
		t.Fatal(got)
	}
}
