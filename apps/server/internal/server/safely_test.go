package server

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

// Background work runs where nothing recovers a panic: safely logs it instead of crashing the server.
func TestSafely(t *testing.T) {
	done := make(chan bool, 1)
	start := time.Now()
	go func() {
		defer func() { done <- true }()
		safely("a test job", func() { panic("a bug") })
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("safely didn't return")
	}
	testutil.Within(t, "a recovered panic", time.Since(start), 100*time.Millisecond)
	ran := false
	safely("a fine job", func() { ran = true })
	if !ran {
		t.Fatal("the job didn't run")
	}
}
