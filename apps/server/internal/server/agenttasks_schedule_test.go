package server

import (
	"testing"
	"time"

	"github.com/preethamsridhar/dust/apps/server/internal/testutil"
)

func TestTaskScheduleNext(t *testing.T) {
	loc := time.FixedZone("Test", 2*3600)
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	// 2026-12-31 is a Thursday.
	for _, c := range []struct {
		sched TaskSchedule
		from  string
		want  string
	}{
		{TaskSchedule{Every: "hour", At: "00:15"}, "2026-12-31 10:14", "2026-12-31 10:15"},
		{TaskSchedule{Every: "hour", At: "00:15"}, "2026-12-31 10:15", "2026-12-31 11:15"}, // never the same minute twice
		{TaskSchedule{Every: "day", At: "09:00"}, "2026-12-31 08:00", "2026-12-31 09:00"},
		{TaskSchedule{Every: "day", At: "09:00"}, "2026-12-31 09:30", "2027-01-01 09:00"},
		{TaskSchedule{Every: "weekday", At: "09:00"}, "2027-01-01 10:00", "2027-01-04 09:00"}, // Friday after nine -> Monday
		{TaskSchedule{Every: "weekday", At: "09:00"}, "2027-01-02 07:00", "2027-01-04 09:00"}, // Saturday -> Monday
		{TaskSchedule{Every: "week", At: "08:30", Day: 1}, "2026-12-31 12:00", "2027-01-04 08:30"},
		{TaskSchedule{Every: "week", At: "08:30", Day: 4}, "2026-12-31 08:00", "2026-12-31 08:30"},
	} {
		start := time.Now()
		got := c.sched.Next(at(c.from))
		testutil.Within(t, "next run", time.Since(start), time.Millisecond)
		if !got.Equal(at(c.want)) {
			t.Errorf("%+v from %s: got %s, want %s", c.sched, c.from, got.In(loc).Format("2006-01-02 15:04 Mon"), c.want)
		}
	}
}

func TestTaskScheduleParse(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want string
	}{
		{`{"every":"daily","at":"09:00"}`, "every is hour, day, weekday or week"},
		{`{"every":"day","at":"9am"}`, "at is a time like 09:00"},
		{`{"every":"day","at":"24:00"}`, "at is a time like 09:00"},
		{`{"every":"week","at":"09:00","day":7}`, "day is 0 (Sunday) to 6 (Saturday)"},
	} {
		if _, err := ParseTaskSchedule([]byte(c.raw)); err == nil || err.Error() != c.want {
			t.Errorf("%s: %v", c.raw, err)
		}
	}
	s, err := ParseTaskSchedule([]byte(`{"every":"weekday","at":"7:05"}`))
	if err != nil || s.At != "07:05" {
		t.Fatal(s, err)
	}
	if s.Describe() != "Every weekday at 07:05" || (TaskSchedule{Every: "week", At: "08:30", Day: 1}).Describe() != "Every Monday at 08:30" ||
		(TaskSchedule{Every: "hour", At: "00:15"}).Describe() != "Every hour at :15" {
		t.Fatal(s.Describe())
	}
}
