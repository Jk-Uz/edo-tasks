package server_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// A sent task can be edited (PATCH /tasks/{id}): everything but its document type, number
// and recurrence. Executors who stay keep their row and progress.
func TestTaskUpdate(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	g, k := w.giver, w.karimov
	var c flowCard
	g.ok("POST", "/tasks", w.base(w.karimovID, w.saidovID), &c)
	id := c.ID
	p := fmt.Sprintf("/tasks/%d", id)
	k.ok("POST", p+"/result", map[string]any{"text": "Hisobot tayyor"}, nil)

	// Fixed fields: the same value is fine, another one is refused.
	g.fails("other document type", "PATCH", p, map[string]any{"docTypeId": w.doc + 1000}, 400, "ERR-VALIDATION")
	g.fails("other number", "PATCH", p, map[string]any{"number": "X-1"}, 400, "ERR-VALIDATION")
	g.fails("other recurrence", "PATCH", p, map[string]any{"recurrence": "DAILY"}, 400, "ERR-VALIDATION")
	before := historyOf(g, id)
	g.ok("PATCH", p, map[string]any{"docTypeId": w.doc, "number": c.Number, "recurrence": "ONCE"}, nil)
	if got := historyOf(g, id); got != before {
		t.Fatalf("an edit that changes nothing wrote history: %s", got)
	}

	// Who may edit, and bad input.
	k.fails("executor edits", "PATCH", p, map[string]any{"text": "x"}, 403, "AUTH-FORBIDDEN")
	g.fails("executors without distribution", "PATCH", p, map[string]any{"executors": []any{}}, 400, "ERR-VALIDATION")
	g.fails("1-tur without co-executor", "PATCH", p, map[string]any{"distribution": "MAIN_WITH_CO",
		"executors": []any{map[string]any{"employeeId": w.karimovID, "role": "MAIN"}}}, 400, "MSG-02")
	g.fails("bad priority", "PATCH", p, map[string]any{"priority": "URGENT"}, 400, "ERR-VALIDATION")
	g.fails("empty text and no files", "PATCH", p, map[string]any{"text": "  "}, 400, "MSG-04")

	// Fields, the deadline (a past one too) and the priority.
	var card struct {
		Text         string
		BasisDocNo   *string
		BasisDocDate *string
		Priority     *string
		DueDate      *string
		Status       string
		Number       string
	}
	g.ok("PATCH", p, map[string]any{"text": "Yangi matn", "basisDocNo": "090-RT", "basisDocDate": day(-30),
		"priority": "high", "dueDate": day(-2)}, &card)
	if card.Text != "Yangi matn" || card.BasisDocNo == nil || *card.BasisDocNo != "090-RT" ||
		card.BasisDocDate == nil || *card.BasisDocDate != day(-30) || card.Priority == nil || *card.Priority != "HIGH" ||
		*card.DueDate != day(-2) || card.Status != "OVERDUE" || card.Number != c.Number {
		t.Fatalf("after the edit: %+v", card)
	}
	// Clearing: "" and null.
	g.ok("PATCH", p, map[string]any{"basisDocNo": "", "basisDocDate": nil, "priority": ""}, &card)
	if card.BasisDocNo != nil || card.BasisDocDate != nil || card.Priority != nil {
		t.Fatalf("after clearing: %+v", card)
	}

	// Executors: Karimov becomes the main executor and keeps his result; Saidov leaves;
	// Qodirov joins as a co-executor.
	g.ok("PATCH", p, map[string]any{"distribution": "MAIN_WITH_CO", "executors": []any{
		map[string]any{"employeeId": w.karimovID, "role": "MAIN"},
		map[string]any{"employeeId": w.qodirovID, "role": "CO"}}}, &c)
	if _, st := c.ex(t, w.karimovID); st != "RESULT_SUBMITTED" {
		t.Fatalf("Karimov as main: %s", st)
	}
	if _, st := c.ex(t, w.qodirovID); st != "" {
		t.Fatalf("Qodirov as co-executor has a status: %s", st)
	}
	for _, x := range c.Executors {
		if x.EmployeeID == w.saidovID && !x.Removed {
			t.Fatalf("Saidov is still on the task: %+v", c.Executors)
		}
	}
	// Back to equal executors: Qodirov starts work, Karimov keeps his result.
	g.ok("PATCH", p, map[string]any{"distribution": "EQUAL", "executors": []any{
		map[string]any{"employeeId": w.karimovID, "role": "EQUAL"},
		map[string]any{"employeeId": w.qodirovID, "role": "EQUAL"}}}, &c)
	if _, st := c.ex(t, w.karimovID); st != "RESULT_SUBMITTED" {
		t.Fatalf("Karimov as equal: %s", st)
	}
	if _, st := c.ex(t, w.qodirovID); st != "IN_PROGRESS" {
		t.Fatalf("Qodirov as equal: %s", st)
	}

	// History and notifications.
	h := historyOf(g, id)
	if n := strings.Count(h, "TASK_EDITED"); n != 4 {
		t.Fatalf("history: %s", h)
	}
	var edited, removed, added int
	if err := w.e.pool.QueryRow(ctx, `
		select count(*) filter (where type = 'NTF-18'),
		       count(*) filter (where type = 'NTF-12' and recipient_id = $2 and payload ? 'removed'),
		       count(*) filter (where type = 'NTF-12' and recipient_id = $3)
		  from notification where task_id = $1`, id, w.saidovID, w.qodirovID).Scan(&edited, &removed, &added); err != nil {
		t.Fatal(err)
	}
	if edited == 0 || removed != 1 || added != 1 {
		t.Fatalf("notifications: edited %d, removed %d, added %d", edited, removed, added)
	}

	// A completed task is not edited.
	kx, _ := c.ex(t, w.karimovID)
	g.ok("POST", fmt.Sprintf("%s/executors/%d/release", p, kx), nil, nil)
	w.qodirov.ok("POST", p+"/result", map[string]any{"text": "Tayyor"}, nil)
	g.ok("GET", p, nil, &c)
	qx, _ := c.ex(t, w.qodirovID)
	g.ok("POST", fmt.Sprintf("%s/executors/%d/release", p, qx), nil, &c)
	if c.Status != "DONE" {
		t.Fatalf("not completed: %+v", c)
	}
	g.fails("edit a completed task", "PATCH", p, map[string]any{"text": "Kech"}, 409, "ERR-CONFLICT")
}

// Editing the basis files: the list sent is the task's new list.
func TestTaskUpdateFiles(t *testing.T) {
	w := newWorld(t)
	g := w.giver
	c := w.send(w.base(w.karimovID))
	p := fmt.Sprintf("/tasks/%d", c.ID)
	a := mustUpload(g, "farmoyish.pdf", "order")
	b := mustUpload(g, "ilova.pdf", "annex")
	var card struct {
		Text  string
		Files []fileT
	}
	g.ok("PATCH", p, map[string]any{"fileIds": []int64{a, b}}, &card)
	if len(card.Files) != 2 {
		t.Fatalf("two files: %+v", card.Files)
	}
	// Only a file now, no text: still allowed while a file is attached (BR-005).
	g.ok("PATCH", p, map[string]any{"text": "", "fileIds": []int64{b}}, &card)
	if card.Text != "" || len(card.Files) != 1 || card.Files[0].ID != b {
		t.Fatalf("one file left: %+v", card)
	}
	g.fails("no text and no file", "PATCH", p, map[string]any{"fileIds": []int64{}}, 400, "MSG-04")
	// A file someone else uploaded cannot be attached.
	other := mustUpload(w.karimov, "begona.pdf", "x")
	g.fails("someone else's file", "PATCH", p, map[string]any{"fileIds": []int64{b, other}}, 400, "ERR-VALIDATION")
	// An image in the text must be one of the task's files.
	g.fails("image not attached", "PATCH", p, map[string]any{"text": fmt.Sprintf("Rasm [[img:%d]]", a)}, 400, "ERR-VALIDATION")
}
