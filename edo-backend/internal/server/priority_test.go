package server_test

import (
	"fmt"
	"testing"
)

// Priority (muhimlik) is an optional field of a task: HIGH, MEDIUM or LOW.
func TestTaskPriority(t *testing.T) {
	w := newWorld(t)
	g := w.giver

	type prioT struct {
		ID       int64
		Priority *string
		SeriesID *int64
	}
	send := func(kv ...any) prioT {
		t.Helper()
		var c prioT
		g.ok("POST", "/tasks", with(w.base(w.karimovID), kv...), &c)
		return c
	}
	none := send()
	if none.Priority != nil {
		t.Errorf("no priority sent: %v", *none.Priority)
	}
	blank := send("priority", "")
	high := send("priority", "high") // case does not matter
	low := send("priority", "LOW")
	if blank.Priority != nil || high.Priority == nil || *high.Priority != "HIGH" || low.Priority == nil || *low.Priority != "LOW" {
		t.Fatalf("priorities: blank %v, high %v, low %v", blank.Priority, high.Priority, low.Priority)
	}
	g.fails("unknown priority", "POST", "/tasks", with(w.base(w.karimovID), "priority", "URGENT"), 400, "ERR-VALIDATION")

	// The card and the list carry it.
	var card prioT
	g.ok("GET", fmt.Sprintf("/tasks/%d", high.ID), nil, &card)
	if card.Priority == nil || *card.Priority != "HIGH" {
		t.Errorf("card: %v", card.Priority)
	}
	var list []prioT
	g.ok("GET", "/tasks?priority=HIGH&size=50", nil, &list)
	if len(list) != 1 || list[0].ID != high.ID || *list[0].Priority != "HIGH" {
		t.Errorf("filter HIGH: %+v", list)
	}
	if n := listTotal(g, "priority=none"); n != 2 {
		t.Errorf("filter NONE: %d, want 2", n)
	}
	if n := listTotal(g, "priority=medium"); n != 0 {
		t.Errorf("filter MEDIUM: %d", n)
	}
	g.fails("bad filter", "GET", "/tasks?priority=x", nil, 400, "ERR-VALIDATION")

	// A recurring task keeps its priority on every instance.
	rec := send("recurrence", "EVERY_N_DAYS", "intervalDays", 3, "priority", "MEDIUM")
	w.finish(rec.ID, w.karimov, w.karimovID)
	in := w.instances(*rec.SeriesID)
	if len(in) != 2 {
		t.Fatalf("instances: %+v", in)
	}
	g.ok("GET", fmt.Sprintf("/tasks/%d", in[1].ID), nil, &card)
	if card.Priority == nil || *card.Priority != "MEDIUM" {
		t.Errorf("next instance: %v", card.Priority)
	}
}
