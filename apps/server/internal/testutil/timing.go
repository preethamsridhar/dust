// Package testutil holds helpers shared by the Go tests.
package testutil

import (
	"testing"
	"time"
)

// Fastest runs fn once to warm up, then `runs` more times, and returns the last value and the
// fastest time. Use it for pure work, so a busy CI machine doesn't fail a latency budget.
func Fastest[T any](runs int, fn func() T) (T, time.Duration) {
	v := fn()
	best := time.Duration(1<<63 - 1)
	for i := 0; i < runs; i++ {
		start := time.Now()
		v = fn()
		if d := time.Since(start); d < best {
			best = d
		}
	}
	return v, best
}

// Within fails the test when d is over the budget.
func Within(t testing.TB, what string, d, budget time.Duration) {
	t.Helper()
	if d > budget*raceSlowdown {
		t.Fatalf("%s took %v, budget %v", what, d, budget)
	}
}

// ColdCall is the budget for one call the test can only make once (see core/test/timing.ts).
const ColdCall = 250 * time.Millisecond
