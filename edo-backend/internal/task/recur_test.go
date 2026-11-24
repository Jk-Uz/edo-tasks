package task

import (
	"testing"
	"time"
)

func d(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestNextDue(t *testing.T) {
	cases := []struct {
		name       string
		prev       string
		recurrence string
		n, day     int
		today      string
		want       string
	}{
		{"daily", "2026-03-10", RecEveryN, 1, 0, "2026-03-10", "2026-03-11"},
		{"every 3 days", "2026-03-10", RecEveryN, 3, 0, "2026-03-10", "2026-03-13"},
		{"every 3 days across a month end", "2026-03-30", RecEveryN, 3, 0, "2026-03-30", "2026-04-02"},
		{"weekly keeps the weekday", "2026-03-13", RecWeekly, 0, 0, "2026-03-13", "2026-03-20"},
		{"monthly on the 15th", "2026-03-15", RecMonthly, 0, 15, "2026-03-15", "2026-04-15"},
		{"monthly across the year end", "2026-12-15", RecMonthly, 0, 15, "2026-12-15", "2027-01-15"},
		// The example from section 8.1: day 31 → 28 February (29 in a leap year), 30 April.
		{"31st: January → February", "2026-01-31", RecMonthly, 0, 31, "2026-01-31", "2026-02-28"},
		{"31st: February → March returns to the 31st", "2026-02-28", RecMonthly, 0, 31, "2026-02-28", "2026-03-31"},
		{"31st: March → April", "2026-03-31", RecMonthly, 0, 31, "2026-03-31", "2026-04-30"},
		{"31st: leap February", "2028-01-31", RecMonthly, 0, 31, "2028-01-31", "2028-02-29"},
		{"30th: January → February", "2026-01-30", RecMonthly, 0, 30, "2026-01-30", "2026-02-28"},
		// Released early: the next deadline is still one period after the previous deadline.
		{"released early", "2026-03-20", RecWeekly, 0, 0, "2026-03-15", "2026-03-27"},
		// Released late: skip the periods that have already passed (BR-051).
		{"released a day late", "2026-03-10", RecEveryN, 3, 0, "2026-03-14", "2026-03-16"},
		{"released weeks late", "2026-03-06", RecWeekly, 0, 0, "2026-03-28", "2026-04-03"},
		{"released months late", "2026-01-31", RecMonthly, 0, 31, "2026-04-10", "2026-04-30"},
		{"next deadline is exactly today", "2026-03-10", RecEveryN, 3, 0, "2026-03-13", "2026-03-13"},
	}
	for _, c := range cases {
		got := NextDue(d(c.prev), c.recurrence, c.n, c.day, d(c.today)).Format("2006-01-02")
		if got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}
