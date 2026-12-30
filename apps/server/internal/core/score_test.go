package core

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestFormatPoints(t *testing.T) {
	for in, want := range map[float64]string{30: "30", -15.5: "-15.5", 0.125: "0.13", -0.004: "0", -1e-17: "0", 0.1 + 0.2 - 0.3: "0"} {
		if got := FormatPoints(in); got != want {
			t.Errorf("FormatPoints(%v) = %q, want %q", in, got, want)
		}
	}
	_, took := testutil.Fastest(3, func() int {
		n := 0
		for i := range 100_000 {
			n += len(FormatPoints(float64(i) / 7))
		}
		return n
	})
	testutil.Within(t, "100,000 scores formatted", took, 100*time.Millisecond)
}
