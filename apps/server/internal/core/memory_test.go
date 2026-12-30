package core

import (
	"strings"
	"testing"
	"time"
)

func TestMemoryPrompt(t *testing.T) {
	start := time.Now()
	got := MemoryPrompt("Latest news about Acme", "Raised a Series A in March.", "2026-11-02T09:15:00.000Z")
	if took := time.Since(start); took > time.Millisecond {
		t.Fatalf("building a memory prompt took %v", took)
	}
	for _, want := range []string{"Latest news about Acme\n\n", "What you found when you last researched this (2026-11-02):\nRaised a Series A in March.", "answer with exactly: NO CHANGE", "starting with what changed"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q lacks %q", got, want)
		}
	}
	// A long answer is cut, so the prompt stays small however much was found.
	long := MemoryPrompt("p", strings.Repeat("x", 10000), "")
	if len(long) > 5000 || !strings.Contains(long, "(earlier)") || !strings.Contains(long, "…") {
		t.Fatal(len(long), long[:200])
	}
}

func TestIsNoChange(t *testing.T) {
	for _, s := range []string{"NO CHANGE", "no change.", "  NO CHANGE\n", "No change"} {
		if !IsNoChange(s) {
			t.Fatal(s)
		}
	}
	for _, s := range []string{"", "No change in funding: still Series A", "CHANGE", "Nothing new"} {
		if IsNoChange(s) {
			t.Fatal(s)
		}
	}
}
