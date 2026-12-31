package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// TaskSchedule is when a scheduled agent task runs: every hour (at a minute past), day, weekday
// (Monday to Friday) or week (on a day, 0 Sunday to 6 Saturday), at a time of day in the server's
// time zone.
type TaskSchedule struct {
	Every string `json:"every"`
	At    string `json:"at"`
	Day   int    `json:"day,omitempty"`
}

var taskTime = regexp.MustCompile(`^([01]?\d|2[0-3]):([0-5]\d)$`)

// ParseTaskSchedule reads a schedule, or says what is wrong with it.
func ParseTaskSchedule(raw []byte) (TaskSchedule, error) {
	var s TaskSchedule
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, errors.New("schedule must be {every, at, day?}")
	}
	switch s.Every {
	case "hour", "day", "weekday", "week":
	default:
		return s, errors.New("every is hour, day, weekday or week")
	}
	m := taskTime.FindStringSubmatch(s.At)
	if m == nil {
		return s, errors.New("at is a time like 09:00")
	}
	s.At = fmt.Sprintf("%02s:%s", m[1], m[2])
	if s.Day < 0 || s.Day > 6 {
		return s, errors.New("day is 0 (Sunday) to 6 (Saturday)")
	}
	if s.Every != "week" {
		s.Day = 0
	}
	return s, nil
}

func (s TaskSchedule) clock() (int, int) {
	var h, m int
	_, _ = fmt.Sscanf(s.At, "%d:%d", &h, &m)
	return h, m
}

// Next is the first run strictly after from, in from's time zone.
func (s TaskSchedule) Next(from time.Time) time.Time {
	h, m := s.clock()
	if s.Every == "hour" {
		t := time.Date(from.Year(), from.Month(), from.Day(), from.Hour(), m, 0, 0, from.Location())
		if !t.After(from) {
			t = t.Add(time.Hour)
		}
		return t
	}
	t := time.Date(from.Year(), from.Month(), from.Day(), h, m, 0, 0, from.Location())
	for i := 0; i < 8; i++ {
		if t.After(from) {
			wd := t.Weekday()
			if s.Every == "day" || s.Every == "weekday" && wd != time.Saturday && wd != time.Sunday || s.Every == "week" && int(wd) == s.Day {
				return t
			}
		}
		t = time.Date(t.Year(), t.Month(), t.Day()+1, h, m, 0, 0, from.Location())
	}
	return t
}

// Describe is the schedule in words: "Every weekday at 09:00".
func (s TaskSchedule) Describe() string {
	switch s.Every {
	case "hour":
		return "Every hour at :" + s.At[len(s.At)-2:]
	case "week":
		return "Every " + time.Weekday(s.Day).String() + " at " + s.At
	}
	return "Every " + s.Every + " at " + s.At
}
