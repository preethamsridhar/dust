package core

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RefreshOption is one schedule a column can re-run on.
type RefreshOption struct {
	ID    string
	Label string
	Every time.Duration
}

// RefreshEvery lists the schedules: hourly, daily, weekly.
var RefreshEvery = []RefreshOption{
	{"hourly", "Every hour", time.Hour},
	{"daily", "Every day", 24 * time.Hour},
	{"weekly", "Every week", 7 * 24 * time.Hour},
}

// RefreshMs is a schedule's interval in milliseconds (MaxInt64 when unknown).
func RefreshMs(every string) int64 {
	for _, r := range RefreshEvery {
		if r.ID == every {
			return r.Every.Milliseconds()
		}
	}
	return math.MaxInt64
}

// NextRefreshAt is when a column last run at lastAt (unix ms) is due again.
func NextRefreshAt(lastAt int64, every string) int64 {
	ms := RefreshMs(every)
	if ms == math.MaxInt64 {
		return ms
	}
	return lastAt + ms
}

// IsDue reports whether a column on schedule `every` is due at now (unix ms).
func IsDue(lastAt int64, every string, now int64) bool {
	return every != "" && now >= NextRefreshAt(lastAt, every)
}

// MergeRefresh is the cell to keep after a scheduled re-run. A new value records what it replaced
// and when; a failed or empty re-run keeps the old value, so a flaky provider never erases data.
func MergeRefresh(old *Cell, next Cell, at string) Cell {
	oldValue := old.Str()
	meta := func() CellMeta {
		if next.Meta == nil {
			return CellMeta{}
		}
		return *next.Meta
	}
	if oldValue == "" {
		// Checked before and found nothing, now found something: that's news too.
		checkedBefore := old != nil && old.Status == "empty" && !(old.Meta != nil && strings.HasPrefix(old.Meta.Error, "missing input"))
		if checkedBefore && next.Str() != "" {
			m := meta()
			m.Previous, m.ChangedAt, m.CheckedAt = "", at, at
			next.Meta = &m
		}
		return next
	}
	if next.Str() == "" {
		m := CellMeta{}
		if old.Meta != nil {
			m = *old.Meta
		}
		m.RefreshError = "no result"
		if next.Meta != nil && next.Meta.Error != "" {
			m.RefreshError = next.Meta.Error
		}
		m.CheckedAt = at
		v := oldValue
		return Cell{Value: &v, Status: "done", Meta: &m}
	}
	m := meta()
	if next.Str() == oldValue {
		if old.Meta != nil && old.Meta.Previous != "" {
			m.Previous, m.ChangedAt = old.Meta.Previous, old.Meta.ChangedAt
		}
	} else {
		m.Previous, m.ChangedAt = oldValue, at
	}
	m.CheckedAt = at
	next.Meta = &m
	return next
}

// SignalWhen lists what a signal rule can watch for.
var SignalWhen = []struct{ ID, Label string }{
	{"changed", "the value changes"},
	{"increased", "the number goes up"},
	{"decreased", "the number goes down"},
}

var numberLike = regexp.MustCompile(`^-?\d*\.?\d+$`)

func asNumber(s string) (float64, bool) {
	t := strings.ReplaceAll(strings.TrimSpace(s), ",", "")
	if !numberLike.MatchString(t) {
		return 0, false
	}
	f, err := strconv.ParseFloat(t, 64)
	return f, err == nil
}

// SignalFires reports whether a change from previous to value matches the rule.
func SignalFires(rule SignalRule, previous, value string) bool {
	if rule.When == "changed" {
		return strings.ToLower(strings.TrimSpace(previous)) != strings.ToLower(strings.TrimSpace(value))
	}
	a, okA := asNumber(previous)
	b, okB := asNumber(value)
	if !okA || !okB {
		return false
	}
	diff := a - b
	if rule.When == "increased" {
		diff = b - a
	}
	if diff <= 0 {
		return false
	}
	pct := math.Inf(1)
	if a != 0 {
		pct = diff / math.Abs(a) * 100
	}
	min := 0.0
	if rule.MinChangePct != nil {
		min = *rule.MinChangePct
	}
	return pct >= min
}
