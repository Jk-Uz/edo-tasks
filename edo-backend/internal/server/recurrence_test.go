package server_test

// FR-007: six recurrence types, each with its own parameters; the first deadline follows
// from the start date and the rule.

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestRecurrenceParameters(t *testing.T) {
	w := newWorld(t)
	today := time.Now()
	date := func(d time.Time) string { return d.Format("2006-01-02") }
	recurring := func(kv ...any) map[string]any {
		return with(with(w.base(w.karimovID), "dueDate", nil), kv...)
	}
	series := func(body map[string]any) (cardT, []instance) {
		t.Helper()
		c := w.send(body)
		if c.SeriesID == nil {
			t.Fatalf("no series: %+v", c)
		}
		return c, w.instances(*c.SeriesID)
	}

	// Daily: due on the start day, then one day later each time.
	c, in := series(recurring("recurrence", "DAILY"))
	if in[0].Due != day(0) {
		t.Errorf("daily first deadline: %s", in[0].Due)
	}
	w.finish(c.ID, w.karimov, w.karimovID)
	if in = w.instances(*c.SeriesID); len(in) != 2 || in[1].Due != day(1) {
		t.Errorf("daily next: %+v", in)
	}

	// Every N days from a later start: the N-th day counts the start day.
	_, in = series(recurring("recurrence", "EVERY_N_DAYS", "intervalDays", 3, "startDate", day(5)))
	if in[0].Due != day(7) {
		t.Errorf("every 3 days from +5: %s", in[0].Due)
	}

	// Weekly on a chosen weekday: the first such day from the start.
	target := today.AddDate(0, 0, 3)
	wd := int(target.Weekday())
	if wd == 0 {
		wd = 7
	}
	_, in = series(recurring("recurrence", "WEEKLY", "weekday", wd))
	if in[0].Due != date(target) {
		t.Errorf("weekly on %d: %s, want %s", wd, in[0].Due, date(target))
	}
	var sr struct{ Weekday *int }
	w.giver.ok("GET", fmt.Sprintf("/series/%d", *w.send(recurring("recurrence", "WEEKLY", "weekday", wd)).SeriesID), nil, &sr)
	if sr.Weekday == nil || *sr.Weekday != wd {
		t.Errorf("series weekday: %v", sr.Weekday)
	}

	// Monthly on the 31st, starting in a 30-day month: the 30th, then back to the 31st.
	m := time.Date(today.Year(), today.Month()+1, 1, 0, 0, 0, 0, time.Local)
	for time.Date(m.Year(), m.Month()+1, 0, 0, 0, 0, 0, time.Local).Day() != 30 {
		m = m.AddDate(0, 1, 0)
	}
	c, in = series(recurring("recurrence", "MONTHLY", "monthDay", 31, "startDate", date(m)))
	if want := date(m.AddDate(0, 0, 29)); in[0].Due != want {
		t.Fatalf("monthly 31st in a 30-day month: %s, want %s", in[0].Due, want)
	}
	w.finish(c.ID, w.karimov, w.karimovID)
	if want := date(time.Date(m.Year(), m.Month()+1, 31, 0, 0, 0, 0, time.Local)); w.instances(*c.SeriesID)[1].Due != want {
		t.Errorf("monthly next: %s, want %s", w.instances(*c.SeriesID)[1].Due, want)
	}
	// The start date is kept on the series.
	var startDate string
	w.e.pool.QueryRow(context.Background(), `select to_char(start_date, 'YYYY-MM-DD') from task_series where id = $1`, *c.SeriesID).Scan(&startDate)
	if startDate != date(m) {
		t.Errorf("start date: %s", startDate)
	}

	// An explicit first deadline still works, and must fit the rule.
	_, in = series(recurring("recurrence", "WEEKLY", "dueDate", date(target)))
	if in[0].Due != date(target) {
		t.Errorf("weekly from dueDate: %s", in[0].Due)
	}

	g := w.giver
	for name, body := range map[string]map[string]any{
		"start in the past":             recurring("recurrence", "DAILY", "startDate", day(-1)),
		"deadline before the start":     recurring("recurrence", "DAILY", "startDate", day(5), "dueDate", day(2)),
		"weekday out of range":          recurring("recurrence", "WEEKLY", "weekday", 8),
		"weekly without a weekday":      recurring("recurrence", "WEEKLY"),
		"deadline on another weekday":   recurring("recurrence", "WEEKLY", "weekday", wd, "dueDate", day(4)),
		"monthly without a day":         recurring("recurrence", "MONTHLY"),
		"month day 32":                  recurring("recurrence", "MONTHLY", "monthDay", 32),
		"interval with daily":           recurring("recurrence", "DAILY", "intervalDays", 2),
		"weekday with monthly":          recurring("recurrence", "MONTHLY", "monthDay", 5, "weekday", 1),
		"start date on a one-off task":  with(w.base(w.karimovID), "startDate", day(1)),
		"end before the first deadline": recurring("recurrence", "EVERY_N_DAYS", "intervalDays", 5, "endDate", day(2)),
		"unknown type":                  recurring("recurrence", "HOURLY"),
	} {
		g.fails(name, "POST", "/tasks", body, 400, "ERR-VALIDATION")
	}
	g.fails("one-off without a deadline", "POST", "/tasks", with(w.base(w.karimovID), "dueDate", nil), 400, "ERR-VALIDATION")
}
