package timeutil

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	require.NoError(t, err)
	return loc
}

func TestWeekBoundaries(t *testing.T) {
	vienna := mustLoc(t, "Europe/Vienna")
	ny := mustLoc(t, "America/New_York")

	// 2026-12-07 is a Monday
	for offset := range 7 {
		for _, loc := range []*time.Location{time.UTC, vienna, ny} {
			now := time.Date(2026, 12, 7+offset, 13, 37, 0, 0, loc)

			start := StartOfWeek(now)
			end := EndOfWeek(now)

			assert.Equal(t, time.Date(2026, 12, 7, 0, 0, 0, 0, loc), start, "start of week for %s", now)
			assert.Equal(t, time.Date(2026, 12, 14, 0, 0, 0, -1, loc), end, "end of week for %s", now)
			assert.Equal(t, time.Monday, start.Weekday())
			assert.Equal(t, time.Sunday, end.Weekday())
			assert.Equal(t, loc, start.Location())
			assert.Equal(t, loc, end.Location())
		}
	}
}

func TestWeekBoundariesAcrossDST(t *testing.T) {
	vienna := mustLoc(t, "Europe/Vienna")

	// DST starts on Sunday 2026-03-29 in Europe/Vienna
	now := time.Date(2026, 3, 25, 12, 0, 0, 0, vienna)

	assert.Equal(t, time.Date(2026, 3, 23, 0, 0, 0, 0, vienna), StartOfWeek(now))
	assert.Equal(t, time.Date(2026, 3, 30, 0, 0, 0, -1, vienna), EndOfWeek(now))

	// a week across the change only has 167 hours.
	assert.Equal(t, 167*time.Hour, EndOfWeek(now).Add(1).Sub(StartOfWeek(now)))
}

func TestCalendarBoundaries(t *testing.T) {
	// December 2026 starts on a Tuesday and ends on a Thursday.
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	assert.Equal(t, time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), StartOfCalendar(now))
	assert.Equal(t, time.Date(2027, 1, 4, 0, 0, 0, -1, time.UTC), EndOfCalendar(now))
}

func TestAddDaysKeepsWallClock(t *testing.T) {
	vienna := mustLoc(t, "Europe/Vienna")

	before := time.Date(2026, 3, 28, 10, 0, 0, 0, vienna)
	assert.Equal(t, time.Date(2026, 3, 29, 10, 0, 0, 0, vienna), AddDays(before, 1))
	assert.Equal(t, time.Date(2026, 4, 4, 10, 0, 0, 0, vienna), AddWeeks(before, 1))
	assert.Equal(t, time.Date(2026, 3, 21, 10, 0, 0, 0, vienna), AddWeeks(before, -1))
}

func TestAddMonthsClampsDay(t *testing.T) {
	cases := []struct {
		in       time.Time
		months   int
		expected time.Time
	}{
		{time.Date(2026, 1, 31, 8, 0, 0, 0, time.UTC), 1, time.Date(2026, 2, 28, 8, 0, 0, 0, time.UTC)},
		{time.Date(2028, 1, 31, 8, 0, 0, 0, time.UTC), 1, time.Date(2028, 2, 29, 8, 0, 0, 0, time.UTC)},
		{time.Date(2026, 3, 31, 8, 0, 0, 0, time.UTC), -1, time.Date(2026, 2, 28, 8, 0, 0, 0, time.UTC)},
		{time.Date(2026, 10, 31, 8, 0, 0, 0, time.UTC), 2, time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)},
		{time.Date(2026, 12, 15, 8, 0, 0, 0, time.UTC), 1, time.Date(2027, 1, 15, 8, 0, 0, 0, time.UTC)},
		{time.Date(2026, 5, 31, 8, 0, 0, 0, time.UTC), 13, time.Date(2027, 6, 30, 8, 0, 0, 0, time.UTC)},
	}

	for _, c := range cases {
		assert.Equal(t, c.expected, AddMonths(c.in, c.months), "%s + %d months", c.in, c.months)
	}
}

func TestAddYearsClampsLeapDay(t *testing.T) {
	assert.Equal(t,
		time.Date(2029, 2, 28, 0, 0, 0, 0, time.UTC),
		AddYears(time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC), 1),
	)
	assert.Equal(t,
		time.Date(2032, 2, 29, 0, 0, 0, 0, time.UTC),
		AddYears(time.Date(2028, 2, 29, 0, 0, 0, 0, time.UTC), 4),
	)
}

func TestParseStartEnd(t *testing.T) {
	vienna := mustLoc(t, "Europe/Vienna")

	start, err := ParseStartInLocation("2026-02", vienna)
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 2, 1, 0, 0, 0, 0, vienna), start)

	end, err := ParseEndInLocation("2026-02", vienna)
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 3, 1, 0, 0, 0, -1, vienna), end)

	end, err = ParseEndInLocation("2026-02-10", vienna)
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 2, 11, 0, 0, 0, -1, vienna), end)

	_, err = ParseStartInLocation("yesterday", vienna)
	assert.Error(t, err)
}

func TestResolveTime(t *testing.T) {
	now := time.Date(2026, 12, 9, 13, 0, 0, 0, time.UTC)

	res, err := ResolveTime("endOfWeek", now)
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 12, 14, 0, 0, 0, -1, time.UTC), res)

	_, err = ResolveTime("nope", now)
	assert.Error(t, err)
	assert.False(t, IsDateSpecified("nope"))
	assert.True(t, IsDateSpecified("startOfYear"))
}

func TestMonthBoundaries(t *testing.T) {
	for month := time.January; month <= time.December; month++ {
		now := time.Date(2026, month, 10, 12, 0, 0, 0, time.UTC)

		start := StartOfMonth(now)
		end := EndOfMonth(now)

		assert.Equal(t, 1, start.Day())
		assert.Equal(t, month, end.Month(), "end of month must stay in %s", month)
		assert.Equal(t, time.Date(2026, month+1, 1, 0, 0, 0, 0, time.UTC), end.Add(1), "end of %s", month)
	}
}
