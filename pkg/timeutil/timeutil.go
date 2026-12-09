package timeutil

import (
	"fmt"
	"time"
)

var TimeFuncs = map[string]func(time.Time) time.Time{
	"startOfHour":     StartOfHour,
	"endOfHour":       EndOfHour,
	"startOfDay":      StartOfDay,
	"endOfDay":        EndOfDay,
	"startOfWeek":     StartOfWeek,
	"endOfWeek":       EndOfWeek,
	"startOfMonth":    StartOfMonth,
	"endOfMonth":      EndOfMonth,
	"startOfCalendar": StartOfCalendar,
	"endOfCalendar":   EndOfCalendar,
	"startOfYear":     StartOfYear,
	"endOfYear":       EndOfYear,
}

var startTime = map[string]func(time.Time) time.Time{
	time.RFC3339:  func(t time.Time) time.Time { return t },
	time.DateTime: func(t time.Time) time.Time { return t },
	"2006-01-02":  StartOfDay,
	"2006-01":     StartOfMonth,
	"2006":        StartOfYear,
}

var endTime = map[string]func(time.Time) time.Time{
	time.RFC3339:  func(t time.Time) time.Time { return t },
	time.DateTime: func(t time.Time) time.Time { return t },
	"2006-01-02":  EndOfDay,
	"2006-01":     EndOfMonth,
	"2006":        EndOfYear,
}

func parse(loc *time.Location, s string, m map[string]func(time.Time) time.Time) (time.Time, error) {
	for key, val := range m {
		t, err := time.ParseInLocation(key, s, loc)
		if err == nil {
			return val(t), nil
		}
	}

	return time.Time{}, fmt.Errorf("unsupported format")
}

func ParseStartInLocation(s string, loc *time.Location) (time.Time, error) {
	return parse(loc, s, startTime)
}

func ParseEndInLocation(s string, loc *time.Location) (time.Time, error) {
	return parse(loc, s, endTime)
}

func ParseStart(s string) (time.Time, error) {
	return ParseStartInLocation(s, time.Local)
}

func ParseEnd(s string) (time.Time, error) {
	return ParseEndInLocation(s, time.Local)
}

func ResolveTime(what string, t time.Time) (time.Time, error) {
	fn, ok := TimeFuncs[what]
	if !ok {
		return time.Time{}, fmt.Errorf("invalid date specifier %q", what)
	}

	return fn(t), nil
}

func IsDateSpecified(what string) bool {
	_, ok := TimeFuncs[what]

	return ok
}

func StartOfHour(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), now.Hour(), 0, 0, 0, now.Location())
}

func EndOfHour(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), now.Hour()+1, 0, 0, -1, now.Location())
}

func StartOfDay(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
}

func EndOfDay(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, -1, now.Location())
}

// StartOfWeek returns the start of the ISO week (Monday 00:00) that contains
// now, in the location of now.
func StartOfWeek(now time.Time) time.Time {
	// days since monday: Mon=0 ... Sun=6
	offset := (int(now.Weekday()) + 6) % 7

	year, month, day := now.Date()

	return time.Date(year, month, day-offset, 0, 0, 0, 0, now.Location())
}

// EndOfWeek returns the end of the ISO week (the last nanosecond of Sunday)
// that contains now, in the location of now.
func EndOfWeek(now time.Time) time.Time {
	// days until sunday: Mon=6 ... Sun=0
	offset := (7 - int(now.Weekday())) % 7

	year, month, day := now.Date()

	return time.Date(year, month, day+offset+1, 0, 0, 0, -1, now.Location())
}

func StartOfMonth(now time.Time) time.Time {
	year, month, _ := now.Date()

	return time.Date(year, month, 1, 0, 0, 0, 0, now.Location())
}

func EndOfMonth(now time.Time) time.Time {
	year, month, _ := now.Date()

	return time.Date(year, month+1, 1, 0, 0, 0, -1, now.Location())
}

func StartOfCalendar(now time.Time) time.Time {
	return StartOfWeek(StartOfMonth(now))
}

func EndOfCalendar(now time.Time) time.Time {
	return EndOfWeek(EndOfMonth(now))
}

func IsSameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()

	return ay == by && am == bm && ad == bd
}

func StartOfYear(now time.Time) time.Time {
	return time.Date(now.Year(), time.January, 1, 0, 0, 0, 0, now.Location())
}

func EndOfYear(now time.Time) time.Time {
	return time.Date(now.Year()+1, time.January, 1, 0, 0, 0, -1, now.Location())
}

// AddDays adds the given number of calendar days to t keeping the wall clock
// time (so a day across a DST change is not exactly 24 hours).
func AddDays(t time.Time, days int) time.Time {
	return t.AddDate(0, 0, days)
}

// AddWeeks adds the given number of calendar weeks to t keeping the wall
// clock time.
func AddWeeks(t time.Time, weeks int) time.Time {
	return t.AddDate(0, 0, 7*weeks)
}

// AddMonths adds the given number of months to t. If the day of t does not
// exist in the target month it is clamped to the last day of that month,
// i.e. January 31st plus one month is February 28th (or 29th).
func AddMonths(t time.Time, months int) time.Time {
	year, month, day := t.Date()

	return clampedDate(year, month+time.Month(months), day, t)
}

// AddYears adds the given number of years to t. February 29th is clamped to
// February 28th in non-leap years.
func AddYears(t time.Time, years int) time.Time {
	year, month, day := t.Date()

	return clampedDate(year+years, month, day, t)
}

func clampedDate(year int, month time.Month, day int, t time.Time) time.Time {
	// normalize year and month first
	first := time.Date(year, month, 1, 0, 0, 0, 0, t.Location())

	// day 0 of the next month is the last day of this month
	lastDay := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day()
	if day > lastDay {
		day = lastDay
	}

	return time.Date(first.Year(), first.Month(), day, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}
