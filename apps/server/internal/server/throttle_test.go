package server

import (
	"fmt"
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Wrong passwords for emails never tried again (made up, one each) used to stay in memory forever.
func TestThrottleForgets(t *testing.T) {
	var th throttle
	now := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	start := time.Now()
	for i := range 20000 {
		th.fail(fmt.Sprintf("nobody%d@example.com", i), now)
	}
	later := now.Add(lockout + time.Minute)
	th.fail("ada@acme.example", later)
	testutil.Within(t, "20,001 wrong passwords recorded", time.Since(start), 500*time.Millisecond)
	if n := len(th.fails); n > maxThrottled {
		t.Fatalf("%d emails still remembered", n)
	}
	if len(th.recent("ada@acme.example", later)) != 1 {
		t.Fatal("the latest failure was dropped")
	}
}
