package server_test

// FR-004: finding executors by name, phone, PINFL and bo'lim or block, and taking a whole
// unit (BR-013).

import (
	"fmt"
	"net/url"
	"sort"
	"strings"
	"testing"
)

func TestExecutorPicker(t *testing.T) {
	w := newWorld(t)
	find := func(q string) string {
		t.Helper()
		var list []struct{ FullName string }
		w.giver.ok("GET", "/employees?status=ACTIVE&size=50&q="+url.QueryEscape(q), nil, &list)
		var out []string
		for _, e := range list {
			out = append(out, e.FullName)
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	for q, want := range map[string]string{
		"karimov":         "Karimov",
		"Kadastr":         "Qodirov", // the former agency, now a bo'lim
		"kad":             "Qodirov",
		"A1":              "Karimov", // bo'lim name
		"o'rinbosari A1":  "Karimov", // block and bo'lim: every word must match
		"karimov kadastr": "",        // Karimov is not in the agency
		"Boshqarma":       "Saidov",  // "Boshqarma B" (Saidov works there directly)
		"o'rinbosari kad": "Qodirov",
		"100%":            "", // a literal, not a pattern
	} {
		if got := find(q); got != want {
			t.Errorf("search %q: %s, want %s", q, got, want)
		}
	}

	var one []struct{ FullName, UnitName, BlockName string }
	w.giver.ok("GET", "/employees?q=qodirov", nil, &one)
	if len(one) != 1 || one[0].UnitName != "Kadastr agentligi" || one[0].BlockName != "Rais o'rinbosari B" {
		t.Errorf("bo'lim and block of the person: %+v", one)
	}

	// A whole unit: everyone active in it and below it.
	unit := func(id int64, recursive bool) string {
		t.Helper()
		var list []struct{ FullName string }
		w.giver.ok("GET", fmt.Sprintf("/org-units/%d/employees?recursive=%v", id, recursive), nil, &list)
		var out []string
		for _, e := range list {
			out = append(out, e.FullName)
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	if got := unit(w.depA, true); got != "Heada,Karimov" {
		t.Errorf("vertical A with everyone below: %s", got)
	}
	if got := unit(w.depA, false); got != "Heada" {
		t.Errorf("vertical A itself: %s", got)
	}
	w.admin.ok("POST", fmt.Sprintf("/employees/%d/dismiss", w.karimovID), nil, nil)
	if got := unit(w.depA, true); got != "Heada" {
		t.Errorf("after Karimov left: %s", got)
	}
	w.karimov.fails("an executor cannot browse the structure", "GET", fmt.Sprintf("/org-units/%d/employees", w.depA), nil, 401, "AUTH-NO-SESSION")

	// Case does not matter in any alphabet, whatever the database's locale.
	addPerson(t, w.admin, "Ўролов Қобил", "EXECUTOR", w.deptA)
	if got := find("ўролов"); got != "Ўролов Қобил" {
		t.Errorf("Cyrillic search: %q", got)
	}
	sent := w.send(with(w.base(w.saidovID), "text", "Қўмита ҲИСОБОТИ тайёрлансин"))
	if got := visibleTo(w.giver, "&q="+url.QueryEscape("ҳисоботи")); len(got) != 1 || got[0] != sent.Number {
		t.Errorf("Cyrillic task search: %v", got)
	}

	// A nazoratchi (or anyone without the executor role) is never an executor (spec §8),
	// neither on a new task nor added to one later.
	w.giver.fails("nazoratchi as executor", "POST", "/tasks", w.base(w.saidovID, w.giverID), 400, "ERR-VALIDATION")
	w.giver.fails("nazoratchi added later", "POST", fmt.Sprintf("/tasks/%d/executors", sent.ID),
		map[string]any{"employeeId": w.giverID, "reason": "kerak"}, 400, "ERR-VALIDATION")

	var form struct{ MaxExecutors int }
	w.giver.ok("GET", "/task-form", nil, &form)
	if form.MaxExecutors != 50 {
		t.Errorf("maxExecutors: %d", form.MaxExecutors)
	}
}
