package server_test

// FR-013: the giver makes a co-executor the main executor of a 1-tur task.

import (
	"fmt"
	"strings"
	"testing"
)

func roles(c flowCard) map[int64]string {
	out := map[int64]string{}
	for _, x := range c.Executors {
		if !x.Removed {
			out[x.EmployeeID] = x.Role
		}
	}
	return out
}

func TestMakeMain(t *testing.T) {
	w := newWorld(t)
	main := func(id int64) map[string]any { return map[string]any{"employeeId": id, "role": "MAIN"} }
	co := func(id int64) map[string]any { return map[string]any{"employeeId": id, "role": "CO"} }
	sent := w.send(with(w.base(), "distribution", "MAIN_WITH_CO", "executors", []any{main(w.karimovID), co(w.saidovID)}))
	p := fmt.Sprintf("/tasks/%d", sent.ID)

	// Saidov writes a note as co-executor; Karimov sends the result, closing co-executor notes.
	w.saidov.ok("POST", p+"/entries", map[string]any{"text": "Hamijrochi izohi"}, nil)
	w.karimov.ok("POST", p+"/result", map[string]any{"text": "Asosiy natija", "confirmClose": true}, nil)

	c := open(w.giver, sent.ID)
	saidovRow, _ := c.ex(t, w.saidovID)
	karimovRow, _ := c.ex(t, w.karimovID)
	var can bool
	for _, x := range c.Executors {
		if x.ID == saidovRow {
			for _, a := range x.Actions {
				can = can || a == "makeMain"
			}
		}
	}
	if !can {
		t.Fatalf("makeMain not offered for the co-executor: %+v", c.Executors)
	}
	w.giver.fails("main executor is not a co-executor", "POST", fmt.Sprintf("%s/executors/%d/make-main", p, karimovRow), map[string]any{"reason": "x"}, 409, "ERR-CONFLICT")
	w.giver.fails("no reason", "POST", fmt.Sprintf("%s/executors/%d/make-main", p, saidovRow), map[string]any{}, 400, "MSG-10")
	w.karimov.fails("an executor cannot", "POST", fmt.Sprintf("%s/executors/%d/make-main", p, saidovRow), map[string]any{"reason": "x"}, 403, "AUTH-FORBIDDEN")

	// Swap: Saidov leads now, Karimov stays as a co-executor; both keep their entries.
	w.giver.ok("POST", fmt.Sprintf("%s/executors/%d/make-main", p, saidovRow), map[string]any{"reason": "Rahbar topshirig'i"}, nil)
	c = open(w.giver, sent.ID)
	if r := roles(c); r[w.saidovID] != "MAIN" || r[w.karimovID] != "CO" || len(r) != 2 {
		t.Fatalf("roles after the swap: %v", r)
	}
	if _, st := c.ex(t, w.saidovID); st != "IN_PROGRESS" || c.ClosedByMain {
		t.Errorf("new main executor: %s, closedByMain %v", st, c.ClosedByMain)
	}
	if h := historyOf(w.giver, sent.ID); !strings.Contains(h, "MAIN_CHANGED") {
		t.Errorf("history: %s", h)
	}
	if got := reads(w.saidov, sent.ID); len(got) == 0 {
		t.Error("the new main executor lost their notes")
	}
	if ntf(w, w.saidovID, sent.ID) == "" || ntf(w, w.karimovID, sent.ID) == "" {
		t.Error("both should be notified")
	}

	// The main executor leaves: making the co-executor main takes them off the task (MSG-13).
	var left idOnly
	w.admin.ok("POST", fmt.Sprintf("/employees/%d/dismiss", w.saidovID), nil, &left)
	c = open(w.giver, sent.ID)
	if !c.NeedsReassign {
		t.Fatal("the task should need reassignment")
	}
	karimovRow, _ = c.ex(t, w.karimovID)
	w.giver.ok("POST", fmt.Sprintf("%s/executors/%d/make-main", p, karimovRow), map[string]any{"reason": "Ishdan ketdi"}, nil)
	c = open(w.giver, sent.ID)
	if r := roles(c); r[w.karimovID] != "MAIN" || len(r) != 1 || c.NeedsReassign {
		t.Fatalf("after the main executor left: %v, needsReassign %v", r, c.NeedsReassign)
	}

	// 2-tur has no main executor.
	eq := w.send(w.base(w.karimovID, w.qodirovID))
	ce := open(w.giver, eq.ID)
	q, _ := ce.ex(t, w.qodirovID)
	w.giver.fails("2-tur", "POST", fmt.Sprintf("/tasks/%d/executors/%d/make-main", eq.ID, q), map[string]any{"reason": "x"}, 400, "ERR-VALIDATION")
}
