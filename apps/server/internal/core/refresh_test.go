package core

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

const at = "2026-12-29T10:00:00.000Z"
const hour = int64(60 * 60 * 1000)

func fp(f float64) *float64 { return &f }

func TestRefresh(t *testing.T) {
	t.Run("refresh timing > knows every interval", func(t *testing.T) {
		var ids []string
		for _, r := range RefreshEvery {
			ids = append(ids, r.ID)
		}
		equal(t, ids, []string{"hourly", "daily", "weekly"})
		equal(t, RefreshMs("hourly"), hour)
		equal(t, RefreshMs("daily"), 24*hour)
		equal(t, RefreshMs("weekly"), 7*24*hour)
	})
	t.Run("refresh timing > is due once the interval has passed since the last run", func(t *testing.T) {
		last := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC).UnixMilli()
		equal(t, IsDue(last, "hourly", last+hour-1), false)
		equal(t, IsDue(last, "hourly", last+hour), true)
		equal(t, IsDue(last, "daily", last+2*hour), false)
		equal(t, NextRefreshAt(last, "daily"), last+24*hour)
	})
	t.Run("refresh timing > is never due without a schedule", func(t *testing.T) {
		equal(t, IsDue(0, "", time.Now().UnixMilli()), false)
	})

	old := Cell{Value: sp("VP Sales"), Status: "done", Meta: &CellMeta{Provider: "apollo", UpdatedAt: "2026-12-01T00:00:00.000Z"}}
	t.Run("mergeRefresh > fills an empty cell like a normal run", func(t *testing.T) {
		next := Cell{Value: sp("CTO"), Status: "done", Meta: &CellMeta{Provider: "pdl"}}
		equal(t, MergeRefresh(nil, next, at), next)
		equal(t, MergeRefresh(&Cell{Status: "idle"}, next, at), next)
	})
	t.Run("mergeRefresh > records the previous value and when it changed", func(t *testing.T) {
		out := MergeRefresh(&old, Cell{Value: sp("CRO"), Status: "done", Meta: &CellMeta{Provider: "apollo"}}, at)
		equal(t, out.Str(), "CRO")
		equal(t, *out.Meta, CellMeta{Provider: "apollo", Previous: "VP Sales", ChangedAt: at, CheckedAt: at})
	})
	t.Run("mergeRefresh > keeps the last change when the value is the same", func(t *testing.T) {
		m := *old.Meta
		m.Previous, m.ChangedAt = "Director", "2026-12-20T00:00:00.000Z"
		changed := Cell{Value: old.Value, Status: "done", Meta: &m}
		out := MergeRefresh(&changed, Cell{Value: sp("VP Sales"), Status: "done", Meta: &CellMeta{Provider: "apollo"}}, at)
		equal(t, *out.Meta, CellMeta{Provider: "apollo", Previous: "Director", ChangedAt: "2026-12-20T00:00:00.000Z", CheckedAt: at})
	})
	t.Run("mergeRefresh > never wipes a good value because a refresh failed or found nothing", func(t *testing.T) {
		failed := MergeRefresh(&old, Cell{Status: "error", Meta: &CellMeta{Error: "HTTP 503"}}, at)
		equal(t, failed.Str(), "VP Sales")
		equal(t, failed.Status, "done")
		equal(t, failed.Meta.Provider, "apollo")
		equal(t, failed.Meta.RefreshError, "HTTP 503")
		equal(t, failed.Meta.CheckedAt, at)
		empty := MergeRefresh(&old, Cell{Status: "empty"}, at)
		equal(t, empty.Str(), "VP Sales")
		equal(t, empty.Meta.RefreshError, "no result")
		equal(t, old.Meta.RefreshError, "") // the old cell isn't changed
	})
	t.Run("mergeRefresh > clears an old refresh error once a refresh works again", func(t *testing.T) {
		m := *old.Meta
		m.RefreshError = "HTTP 503"
		stale := Cell{Value: old.Value, Status: "done", Meta: &m}
		out := MergeRefresh(&stale, Cell{Value: sp("VP Sales"), Status: "done", Meta: &CellMeta{Provider: "apollo"}}, at)
		equal(t, out.Meta.RefreshError, "")
	})
	t.Run("mergeRefresh > merges 100k cells in under 150 ms", func(t *testing.T) {
		a, b := sp("VP Sales"), sp("CRO")
		_, d := testutil.Fastest(1, func() int {
			for i := 0; i < 100_000; i++ {
				v := b
				if i%2 == 1 {
					v = a
				}
				MergeRefresh(&old, Cell{Value: v, Status: "done"}, at)
			}
			return 0
		})
		testutil.Within(t, "merge 100k cells", d, 150*time.Millisecond)
	})
	t.Run("a value appearing on a re-run > counts as a change when the row was checked before and had nothing", func(t *testing.T) {
		out := MergeRefresh(&Cell{Status: "empty", Meta: &CellMeta{Provider: "apollo"}}, Cell{Value: sp("2026-10-01"), Status: "done"}, at)
		equal(t, out.Meta.Previous, "")
		equal(t, out.Meta.ChangedAt, at)
	})
	t.Run("a value appearing on a re-run > doesn't count rows that never ran, or were missing inputs", func(t *testing.T) {
		changedAt := func(c Cell) string {
			if c.Meta == nil {
				return ""
			}
			return c.Meta.ChangedAt
		}
		equal(t, changedAt(MergeRefresh(nil, Cell{Value: sp("x"), Status: "done"}, at)), "")
		equal(t, changedAt(MergeRefresh(&Cell{Status: "idle"}, Cell{Value: sp("x"), Status: "done"}, at)), "")
		missing := Cell{Status: "empty", Meta: &CellMeta{Error: "missing input: Domain"}}
		equal(t, changedAt(MergeRefresh(&missing, Cell{Value: sp("x"), Status: "done"}, at)), "")
	})
	t.Run("signalFires > fires on any change, including a value appearing", func(t *testing.T) {
		ch := SignalRule{When: "changed"}
		equal(t, SignalFires(ch, "Acme", "Globex"), true)
		equal(t, SignalFires(ch, "", "2026-10-01"), true)
		equal(t, SignalFires(ch, "Acme", "Acme"), false)
		equal(t, SignalFires(ch, "Acme", "  acme "), false)
	})
	t.Run("signalFires > fires on growth or decline past a percentage", func(t *testing.T) {
		up10 := SignalRule{When: "increased", MinChangePct: fp(10)}
		down20 := SignalRule{When: "decreased", MinChangePct: fp(20)}
		equal(t, SignalFires(up10, "100", "110"), true)
		equal(t, SignalFires(up10, "100", "109"), false)
		equal(t, SignalFires(SignalRule{When: "increased"}, "1,200", "1,201"), true)
		equal(t, SignalFires(SignalRule{When: "increased"}, "100", "90"), false)
		equal(t, SignalFires(down20, "100", "75"), true)
		equal(t, SignalFires(down20, "100", "85"), false)
		_, d := testutil.Fastest(3, func() bool { return SignalFires(up10, "1,200", "1,400") })
		testutil.Within(t, "one check", d, time.Millisecond)
	})
	t.Run("signalFires > never fires on growth when either side isn't a number", func(t *testing.T) {
		equal(t, SignalFires(SignalRule{When: "increased"}, "", "50"), false)
		equal(t, SignalFires(SignalRule{When: "increased"}, "about 50", "60"), false)
		equal(t, SignalFires(SignalRule{When: "decreased"}, "0", "-5"), true)
	})
}
