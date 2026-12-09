package server_test

// The life of a task after it is sent: results, review, release, return, replacement,
// deadline change, reopening — and what each person may read along the way.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

type flowCard struct {
	ID            int64
	Number        string
	Status        string
	CompletedLate bool
	NeedsReassign bool
	ClosedByMain  bool
	DueDate       *string
	Actions       []string
	Executors     []struct {
		ID            int64
		EmployeeID    int64
		Role          string
		Status        *string
		Removed       bool
		StopRequested bool
		Actions       []string
	}
	My *struct {
		ExecutorID int64
		Role       string
		Status     *string
	}
}

// ex returns the active executor row of an employee on the card.
func (c flowCard) ex(t *testing.T, employeeID int64) (id int64, status string) {
	t.Helper()
	for _, x := range c.Executors {
		if x.EmployeeID == employeeID && !x.Removed {
			if x.Status != nil {
				status = *x.Status
			}
			return x.ID, status
		}
	}
	t.Fatalf("employee %d is not an active executor: %+v", employeeID, c.Executors)
	return
}

// rowCan says whether the card offers an action on one executor's row.
func rowCan(c flowCard, employeeID int64, action string) bool {
	for _, x := range c.Executors {
		if x.EmployeeID == employeeID && !x.Removed {
			for _, a := range x.Actions {
				if a == action {
					return true
				}
			}
		}
	}
	return false
}

func (c flowCard) can(action string) bool {
	return strings.Contains(","+strings.Join(c.Actions, ",")+",", ","+action+",")
}

func open(a api, taskID int64) flowCard {
	a.t.Helper()
	var c flowCard
	a.ok("GET", fmt.Sprintf("/tasks/%d", taskID), nil, &c)
	return c
}

type entryT struct {
	ID        int64
	Kind      string
	Text      string
	Withdrawn bool
	Author    struct{ Name string }
}

// reads returns what a person can read on the task as "KIND:text" strings.
func reads(a api, taskID int64) []string {
	a.t.Helper()
	var list []entryT
	a.ok("GET", fmt.Sprintf("/tasks/%d/entries", taskID), nil, &list)
	out := []string{}
	for _, e := range list {
		s := e.Kind + ":" + e.Text
		if e.Withdrawn {
			s += "(withdrawn)"
		}
		out = append(out, s)
	}
	return out
}

func same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Errorf("%s:\n got  %v\n want %v", what, got, want)
	}
}

// ntf returns the types of a person's notifications for a task, oldest first.
func ntf(w *world, employeeID, taskID int64) string {
	rows, _ := w.e.pool.Query(context.Background(),
		`select type from notification where recipient_id = $1 and task_id = $2 order by id`, employeeID, taskID)
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return strings.Join(out, ",")
}

func historyOf(a api, taskID int64) string {
	a.t.Helper()
	var lines []struct{ Action string }
	a.ok("GET", fmt.Sprintf("/tasks/%d/history", taskID), nil, &lines)
	out := []string{}
	for _, l := range lines {
		out = append(out, l.Action)
	}
	return strings.Join(out, ",")
}

// 2-tur, following the status examples of section 5.2 of the requirements.
func TestEqualExecutorsFlow(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	g, k, s := w.giver, w.karimov, w.saidov
	id := w.send(w.base(w.karimovID, w.saidovID)).ID
	p := fmt.Sprintf("/tasks/%d", id)
	c := open(g, id)
	kx, _ := c.ex(t, w.karimovID)
	sx, _ := c.ex(t, w.saidovID)
	exPath := func(x int64, action string) string { return fmt.Sprintf("%s/executors/%d/%s", p, x, action) }

	if !open(k, id).can("submitResult") || open(k, id).can("changeDueDate") || !c.can("changeDueDate") || c.can("reopen") {
		t.Fatalf("buttons at the start: executor %v, giver %v", open(k, id).Actions, c.Actions)
	}

	// Result: text is required; it can be sent once.
	k.fails("empty result", "POST", p+"/result", map[string]any{"text": "  "}, 400, "MSG-07")
	k.ok("POST", p+"/result", map[string]any{"text": "Hisobot tayyor"}, &c)
	if _, st := c.ex(t, w.karimovID); st != "RESULT_SUBMITTED" || c.can("submitResult") {
		t.Fatalf("after result: %+v", c)
	}
	k.fails("result twice", "POST", p+"/result", map[string]any{"text": "yana"}, 409, "ERR-CONFLICT")
	if got := ntf(w, w.giverID, id); got != "NTF-03" {
		t.Fatalf("giver's notifications: %s", got)
	}

	// Only a task giver reviews; an executor cannot release himself, a head cannot either (BR-022).
	k.fails("executor releases himself", "POST", exPath(kx, "release"), nil, 403, "AUTH-FORBIDDEN")
	w.rais.fails("head releases", "POST", exPath(kx, "release"), nil, 403, "AUTH-FORBIDDEN")
	w.headB.fails("head of another vertical returns", "POST", exPath(sx, "return"), map[string]any{"comment": "x"}, 403, "AUTH-FORBIDDEN")
	w.admin.fails("administrator releases", "POST", exPath(kx, "release"), nil, 403, "MSG-12")
	w.qodirov.fails("outsider sends a result", "POST", p+"/result", map[string]any{"text": "x"}, 403, "MSG-12")

	// Only someone whose result is in can be released or returned (BR-030).
	g.fails("release without a result", "POST", exPath(sx, "release"), nil, 409, "ERR-CONFLICT")
	g.fails("return without a result", "POST", exPath(sx, "return"), map[string]any{"comment": "x"}, 409, "ERR-CONFLICT")
	g.fails("executor of another task", "POST", fmt.Sprintf("%s/executors/%d/release", p, 999999), nil, 404, "ERR-NOT-FOUND")

	// Return needs a comment (MSG-10); the executor is told and submits again (example 5).
	g.fails("return without a comment", "POST", exPath(kx, "return"), map[string]any{"comment": " "}, 400, "MSG-10")
	g.ok("POST", exPath(kx, "return"), map[string]any{"comment": "Jadval yetishmaydi"}, &c)
	if _, st := c.ex(t, w.karimovID); st != "RETURNED" || c.Status != "IN_PROGRESS" {
		t.Fatalf("after return: %+v", c)
	}
	same(t, "Karimov reads", reads(k, id), "RESULT:Hisobot tayyor", "RETURN:Jadval yetishmaydi")
	same(t, "Saidov reads nothing of Karimov's work (BR-055)", reads(s, id))
	k.ok("POST", p+"/result", map[string]any{"text": "Jadval qo'shildi"}, nil)
	k.ok("POST", p+"/entries", map[string]any{"text": "Qo'shimcha izoh"}, nil) // may add until released (BR-020)

	// 2-tur: no release for the task as a whole; each executor is released on their own row.
	if c := open(g, id); c.can("release") || !rowCan(c, w.karimovID, "release") {
		t.Fatalf("2-tur release buttons: task %v", c.Actions)
	}
	g.fails("release a 2-tur task as a whole", "POST", p+"/release", nil, 409, "ERR-CONFLICT")

	// Example 3: one released, one has not answered, deadline passed → overdue.
	g.ok("POST", exPath(kx, "release"), nil, &c)
	if c.Status != "IN_PROGRESS" {
		t.Fatalf("one of two released: %s", c.Status)
	}
	k.fails("note after release", "POST", p+"/entries", map[string]any{"text": "x"}, 409, "ERR-CONFLICT")
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() - 2 where id = $1`, id)
	if c = open(g, id); c.Status != "OVERDUE" {
		t.Fatalf("deadline passed with one executor open: %s", c.Status)
	}

	// Example 4: a late result is accepted (BR-021); released after the deadline → done, late.
	s.ok("POST", p+"/result", map[string]any{"text": "Kechikib bajarildi"}, nil)
	g.ok("POST", exPath(sx, "release"), nil, &c)
	if c.Status != "DONE" || !c.CompletedLate || !c.can("reopen") || c.can("changeDueDate") || c.can("addExecutor") {
		t.Fatalf("all released after the deadline: %+v", c)
	}
	if got := ntf(w, w.giverID, id); got != "NTF-03,NTF-03,NTF-03,NTF-06" {
		t.Fatalf("giver's notifications: %s", got)
	}
	if got := ntf(w, w.karimovID, id); got != "NTF-01,NTF-04,NTF-05" {
		t.Fatalf("Karimov's notifications: %s", got)
	}
	var frozen int
	w.e.pool.QueryRow(ctx, `select count(*) from task_executor where task_id = $1 and unit_id_at_close is not null`, id).Scan(&frozen)
	if frozen != 2 {
		t.Fatalf("units remembered at completion: %d of 2 (BR-064)", frozen)
	}
	g.fails("change the deadline of a completed task", "PATCH", p+"/due-date", map[string]any{"dueDate": day(5), "reason": "x"}, 409, "ERR-CONFLICT")
	g.fails("replace on a completed task", "POST", exPath(kx, "replace"), map[string]any{"employeeId": w.qodirovID, "reason": "x"}, 409, "ERR-CONFLICT")

	// Reopen (BR-035): needs a reason; released executors are back at "result sent".
	g.fails("reopen without a reason", "POST", p+"/reopen", nil, 400, "MSG-10")
	k.fails("executor reopens", "POST", p+"/reopen", map[string]any{"reason": "x"}, 403, "AUTH-FORBIDDEN")
	g.ok("POST", p+"/reopen", map[string]any{"reason": "Natija to'liq emas"}, &c)
	_, kst := c.ex(t, w.karimovID)
	if c.Status != "OVERDUE" || c.CompletedLate || kst != "RESULT_SUBMITTED" {
		t.Fatalf("after reopening: %+v", c)
	}
	g.fails("reopen an open task", "POST", p+"/reopen", map[string]any{"reason": "x"}, 409, "ERR-CONFLICT")

	// Example 6: a new deadline brings an overdue task back to "in progress" (BR-036).
	// A deadline already past is accepted: the task stays overdue.
	g.ok("PATCH", p+"/due-date", map[string]any{"dueDate": day(-1), "reason": "Qog'ozdagi muddat"}, &c)
	if c.Status != "OVERDUE" || *c.DueDate != day(-1) {
		t.Fatalf("after a past deadline: %+v", c)
	}
	g.fails("new deadline without a reason", "PATCH", p+"/due-date", map[string]any{"dueDate": day(7)}, 400, "MSG-10")
	k.fails("executor moves the deadline", "PATCH", p+"/due-date", map[string]any{"dueDate": day(7), "reason": "x"}, 403, "AUTH-FORBIDDEN")
	g.ok("PATCH", p+"/due-date", map[string]any{"dueDate": day(7), "reason": "Rais ko'rsatmasi"}, &c)
	if c.Status != "IN_PROGRESS" || *c.DueDate != day(7) {
		t.Fatalf("after the new deadline: %+v", c)
	}
	// Released again, this time on time.
	g.ok("POST", exPath(kx, "release"), nil, nil)
	g.ok("POST", exPath(sx, "release"), nil, &c)
	if c.Status != "DONE" || c.CompletedLate {
		t.Fatalf("completed on time after reopening: %+v", c)
	}

	want := "SENT,RESULT_SUBMITTED,RETURNED,RESULT_SUBMITTED,ENTRY_ADDED,RELEASED,RESULT_SUBMITTED,RELEASED,COMPLETED," +
		"REOPENED,DUE_DATE_CHANGED,DUE_DATE_CHANGED,RELEASED,RELEASED,COMPLETED"
	if got := historyOf(g, id); got != want {
		t.Fatalf("history:\n got  %s\n want %s", got, want)
	}
	// History cannot be rewritten even by the database owner.
	if _, err := w.e.pool.Exec(ctx, `delete from task_history where task_id = $1`, id); err == nil {
		t.Fatal("task history was deleted")
	}
}

// 1-tur: the main executor answers for the task; co-executors only help (BR-024–028).
func TestMainAndCoExecutorsFlow(t *testing.T) {
	w := newWorld(t)
	g, k, s := w.giver, w.karimov, w.saidov
	id := w.send(with(w.base(), "distribution", "MAIN_WITH_CO", "executors", []any{
		map[string]any{"employeeId": w.karimovID, "role": "MAIN"}, map[string]any{"employeeId": w.saidovID, "role": "CO"}})).ID
	p := fmt.Sprintf("/tasks/%d", id)
	kx, _ := open(g, id).ex(t, w.karimovID)
	sx, sst := open(g, id).ex(t, w.saidovID)
	if sst != "" {
		t.Fatalf("a co-executor has a status: %q", sst)
	}

	// A co-executor comments but never sends a result, and is never released.
	if c := open(s, id); c.can("submitResult") || !c.can("addEntry") {
		t.Fatalf("co-executor's buttons: %v", c.Actions)
	}
	s.fails("co-executor sends a result", "POST", p+"/result", map[string]any{"text": "x", "confirmClose": true}, 403, "AUTH-FORBIDDEN")
	g.fails("release a co-executor", "POST", fmt.Sprintf("%s/executors/%d/release", p, sx), nil, 409, "ERR-CONFLICT")
	s.ok("POST", p+"/entries", map[string]any{"text": "Ma'lumot ilova qilindi"}, nil)
	s.ok("POST", p+"/entries", map[string]any{"text": "Xato yozuv"}, nil)
	k.ok("POST", p+"/entries", map[string]any{"text": "Ishlayapman"}, nil)

	// The main executor reads the co-executor's comments; the co-executor reads only his own.
	same(t, "main executor reads", reads(k, id), "CO_COMMENT:Ma'lumot ilova qilindi", "CO_COMMENT:Xato yozuv", "ADDITION:Ishlayapman")
	same(t, "co-executor reads", reads(s, id), "CO_COMMENT:Ma'lumot ilova qilindi", "CO_COMMENT:Xato yozuv")

	// The co-executor takes one comment back: it stays, marked; its text is for him and the giver only (BR-027).
	var list []entryT
	s.ok("GET", p+"/entries", nil, &list)
	wrong := list[1].ID
	k.fails("someone else withdraws it", "DELETE", fmt.Sprintf("%s/entries/%d", p, wrong), nil, 404, "ERR-NOT-FOUND")
	s.ok("DELETE", fmt.Sprintf("%s/entries/%d", p, wrong), nil, nil)
	s.fails("withdraw twice", "DELETE", fmt.Sprintf("%s/entries/%d", p, wrong), nil, 404, "ERR-NOT-FOUND")
	same(t, "co-executor after withdrawing", reads(s, id), "CO_COMMENT:Ma'lumot ilova qilindi", "CO_COMMENT:Xato yozuv(withdrawn)")
	same(t, "main executor after the withdrawal", reads(k, id), "CO_COMMENT:Ma'lumot ilova qilindi", "CO_COMMENT:(withdrawn)", "ADDITION:Ishlayapman")
	same(t, "giver after the withdrawal", reads(g, id), "CO_COMMENT:Ma'lumot ilova qilindi", "CO_COMMENT:Xato yozuv(withdrawn)", "ADDITION:Ishlayapman")

	// Closing asks for confirmation first (MSG-09, BR-026).
	k.fails("close without confirming", "POST", p+"/result", map[string]any{"text": "Bajarildi"}, 409, "MSG-09")
	if c := open(g, id); c.ClosedByMain {
		t.Fatal("the unconfirmed request closed the task")
	}
	var c flowCard
	k.ok("POST", p+"/result", map[string]any{"text": "Bajarildi", "confirmClose": true}, &c)
	if !c.ClosedByMain || c.Status != "IN_PROGRESS" { // example 2: waits for the giver
		t.Fatalf("after closing: %+v", c)
	}
	// Closed: co-executor entries are read-only (BR-025).
	if open(s, id).can("addEntry") {
		t.Fatal("co-executor still offered to comment")
	}
	s.fails("co-executor comments after closing", "POST", p+"/entries", map[string]any{"text": "x"}, 409, "ERR-CONFLICT")
	s.fails("co-executor withdraws after closing", "DELETE", fmt.Sprintf("%s/entries/%d", p, list[0].ID), nil, 409, "ERR-CONFLICT")
	g.fails("add a co-executor after closing", "POST", p+"/executors", map[string]any{"employeeId": w.qodirovID, "reason": "x"}, 409, "ERR-CONFLICT")
	same(t, "co-executor still does not read the main result", reads(s, id), "CO_COMMENT:Ma'lumot ilova qilindi", "CO_COMMENT:Xato yozuv(withdrawn)")

	// Returned: the task is open for co-executors again.
	g.ok("POST", fmt.Sprintf("%s/executors/%d/return", p, kx), map[string]any{"comment": "To'ldiring"}, &c)
	if c.ClosedByMain {
		t.Fatal("return did not reopen the task for co-executors")
	}
	s.ok("POST", p+"/entries", map[string]any{"text": "Yana ma'lumot"}, nil)

	// The task is taken off control as a whole (one action on the card, none on the main
	// executor's row) → done; the co-executor is told, and still has no status.
	g.fails("release before the result", "POST", p+"/release", nil, 409, "ERR-CONFLICT")
	k.ok("POST", p+"/result", map[string]any{"text": "To'ldirildi", "confirmClose": true}, nil)
	if c := open(g, id); !c.can("release") || rowCan(c, w.karimovID, "release") || !rowCan(c, w.karimovID, "return") {
		t.Fatalf("1-tur release buttons: task %v", c.Actions)
	}
	k.fails("main executor releases the task", "POST", p+"/release", nil, 403, "AUTH-FORBIDDEN")
	g.ok("POST", p+"/release", nil, &c)
	if _, st := c.ex(t, w.saidovID); c.Status != "DONE" || st != "" {
		t.Fatalf("after releasing the main executor: %+v", c)
	}
	if got := ntf(w, w.saidovID, id); got != "NTF-01,NTF-06" {
		t.Fatalf("co-executor's notifications: %s", got)
	}
	s.fails("comment on a completed task", "POST", p+"/entries", map[string]any{"text": "x"}, 409, "ERR-CONFLICT")
	if open(g, id).can("changeNumber") {
		t.Fatal("a completed task offers renumbering")
	}
	g.fails("renumber a completed task", "PATCH", p+"/number", map[string]any{"number": "RT-DONE-1", "reason": "x"}, 409, "ERR-CONFLICT")
}

func TestReplaceAddAndRenumber(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	g, k := w.giver, w.karimov
	id := w.send(with(w.base(), "distribution", "MAIN_WITH_CO", "executors", []any{
		map[string]any{"employeeId": w.karimovID, "role": "MAIN"}, map[string]any{"employeeId": w.saidovID, "role": "CO"}})).ID
	p := fmt.Sprintf("/tasks/%d", id)
	kx, _ := open(g, id).ex(t, w.karimovID)
	replace := fmt.Sprintf("%s/executors/%d/replace", p, kx)

	k.ok("POST", p+"/entries", map[string]any{"text": "Boshlab qo'ydim"}, nil)

	g.fails("replace without a reason", "POST", replace, map[string]any{"employeeId": w.qodirovID}, 400, "MSG-10")
	g.fails("replace with someone already on the task", "POST", replace, map[string]any{"employeeId": w.saidovID, "reason": "x"}, 400, "ERR-VALIDATION")
	g.fails("replace with an unknown employee", "POST", replace, map[string]any{"employeeId": 999999, "reason": "x"}, 400, "MSG-06")
	k.fails("executor reassigns the task himself", "POST", replace, map[string]any{"employeeId": w.qodirovID, "reason": "x"}, 403, "AUTH-FORBIDDEN") // BR-038

	// The main executor is replaced: the new person takes the same role (BR-037).
	var c flowCard
	g.ok("POST", replace, map[string]any{"employeeId": w.qodirovID, "reason": "Ta'tilga chiqdi"}, &c)
	qx, qst := c.ex(t, w.qodirovID)
	var mains, removed int
	for _, x := range c.Executors {
		if x.Role == "MAIN" && !x.Removed {
			mains++
		}
		if x.Removed {
			removed++
		}
	}
	if qst != "IN_PROGRESS" || mains != 1 || removed != 1 {
		t.Fatalf("after replacing the main executor: %+v", c.Executors)
	}
	if ntf(w, w.karimovID, id) != "NTF-01,NTF-12" || ntf(w, w.qodirovID, id) != "NTF-12" {
		t.Fatalf("notifications: old %s, new %s", ntf(w, w.karimovID, id), ntf(w, w.qodirovID, id))
	}
	// The former executor still finds the task (his work is history) but can do nothing on it.
	if kc := open(k, id); kc.My != nil || len(kc.Actions) != 0 {
		t.Fatalf("former executor's card: my=%v actions=%v", kc.My, kc.Actions)
	}
	k.fails("former executor sends a result", "POST", p+"/result", map[string]any{"text": "x", "confirmClose": true}, 403, "AUTH-FORBIDDEN")
	same(t, "what the former executor wrote stays", reads(g, id), "ADDITION:Boshlab qo'ydim")
	g.fails("replace the same row again", "POST", replace, map[string]any{"employeeId": w.karimovID, "reason": "x"}, 404, "ERR-NOT-FOUND")

	// Adding: a co-executor in 1-tur, an equal executor in 2-tur; the type never changes.
	g.fails("add without a reason", "POST", p+"/executors", map[string]any{"employeeId": w.karimovID}, 400, "MSG-10")
	g.ok("POST", p+"/executors", map[string]any{"employeeId": w.karimovID, "reason": "Qaytdi"}, &c)
	if _, st := c.ex(t, w.karimovID); st != "" { // back, now as a co-executor without a status
		t.Fatalf("added to 1-tur with status %q", st)
	}
	two := w.send(w.base(w.saidovID)).ID
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors", two), map[string]any{"employeeId": w.karimovID, "reason": "Yordam"}, &c)
	if _, st := c.ex(t, w.karimovID); st != "IN_PROGRESS" || c.Executors[1].Role != "EQUAL" {
		t.Fatalf("added to 2-tur: %+v", c.Executors)
	}
	w.admin.ok("PUT", "/settings/task.max_executors", map[string]any{"value": 2}, nil)
	g.fails("add beyond the limit", "POST", fmt.Sprintf("/tasks/%d/executors", two), map[string]any{"employeeId": w.qodirovID, "reason": "x"}, 400, "ERR-VALIDATION")

	// The main executor leaves the organisation: the task is flagged and the giver is told (BR-065).
	w.admin.ok("POST", fmt.Sprintf("/employees/%d/dismiss", w.qodirovID), nil, nil)
	if c = open(g, id); !c.NeedsReassign || ntf(w, w.giverID, id) != "NTF-13" {
		t.Fatalf("after the main executor left: flag=%v, giver notified: %s", c.NeedsReassign, ntf(w, w.giverID, id))
	}
	var list []struct{ Number string }
	g.ok("GET", "/tasks?needsReassign=true", nil, &list)
	if len(list) != 1 || list[0].Number != c.Number {
		t.Fatalf("tasks needing reassignment: %+v", list)
	}
	// Replaced by an active person: the flag clears.
	_, newMain := w.person("yangi", w.deptA, map[string]any{"role": "EXECUTOR"})
	var newID int64
	w.e.pool.QueryRow(ctx, `select id from employee where login = 'yangi'`).Scan(&newID)
	g.ok("POST", fmt.Sprintf("%s/executors/%d/replace", p, qx), map[string]any{"employeeId": newID, "reason": "Ishdan ketdi"}, &c)
	if c.NeedsReassign {
		t.Fatal("flag not cleared after reassignment")
	}
	newMain.ok("POST", p+"/result", map[string]any{"text": "Bajarildi", "confirmClose": true}, nil)

	// Number: unique, reason required, old value kept in the history (BR-007).
	other := w.send(w.base(w.saidovID))
	g.fails("renumber to a used number", "PATCH", p+"/number", map[string]any{"number": other.Number, "reason": "x"}, 400, "MSG-05")
	g.fails("renumber without a reason", "PATCH", p+"/number", map[string]any{"number": "RT-A-1"}, 400, "MSG-10")
	old := c.Number
	g.ok("PATCH", p+"/number", map[string]any{"number": "RT-A-1", "reason": "Xato raqam"}, &c)
	var oldV, newV, why string
	w.e.pool.QueryRow(ctx, `select old_value #>> '{}', new_value #>> '{}', comment from task_history where task_id = $1 and action = 'NUMBER_CHANGED'`, id).Scan(&oldV, &newV, &why)
	if c.Number != "RT-A-1" || oldV != old || newV != "RT-A-1" || why != "Xato raqam" {
		t.Fatalf("renumbering: card %s, history %s → %s (%s)", c.Number, oldV, newV, why)
	}
}

// A head with a scope reads the results of executors in that scope only (BR-057).
func TestHeadsReadResultsWithinTheirScope(t *testing.T) {
	w := newWorld(t)
	id := w.send(w.base(w.karimovID, w.saidovID)).ID // Karimov: vertical A, Saidov: vertical B
	p := fmt.Sprintf("/tasks/%d", id)
	w.karimov.ok("POST", p+"/result", map[string]any{"text": "A natijasi"}, nil)
	w.saidov.ok("POST", p+"/result", map[string]any{"text": "B natijasi"}, nil)
	sx, _ := open(w.giver, id).ex(t, w.saidovID)
	w.giver.ok("POST", fmt.Sprintf("%s/executors/%d/return", p, sx), map[string]any{"comment": "B ga izoh"}, nil)

	same(t, "task giver", reads(w.giver, id), "RESULT:A natijasi", "RESULT:B natijasi", "RETURN:B ga izoh")
	same(t, "Rais", reads(w.rais, id), "RESULT:A natijasi", "RESULT:B natijasi", "RETURN:B ga izoh")
	same(t, "head of vertical A", reads(w.headA, id), "RESULT:A natijasi")
	same(t, "head of vertical B", reads(w.headB, id), "RESULT:B natijasi", "RETURN:B ga izoh")
	same(t, "Karimov", reads(w.karimov, id), "RESULT:A natijasi")
	same(t, "Saidov", reads(w.saidov, id), "RESULT:B natijasi", "RETURN:B ga izoh")
	w.qodirov.fails("someone outside the task", "GET", p+"/entries", nil, 403, "MSG-12")
}

func TestNotificationsAPI(t *testing.T) {
	w := newWorld(t)
	k := w.karimov
	c1 := w.send(w.base(w.karimovID))
	w.send(w.base(w.karimovID, w.saidovID))

	type nt struct {
		ID     int64
		Type   string
		Text   string
		TaskID *int64
		Read   bool
	}
	var list []nt
	_, env := call(t, k.c, "GET", k.base+"/notifications/", "ru", nil)
	json.Unmarshal(env.Data, &list)
	if len(list) != 2 || list[1].Type != "NTF-01" || list[1].Read || *list[1].TaskID != c1.ID ||
		list[1].Text != "Вам направлено новое поручение: RT-1" {
		t.Fatalf("notifications: %+v", list)
	}
	var count struct{ Count int64 }
	k.ok("GET", "/notifications/unread-count", nil, &count)
	if count.Count != 2 {
		t.Fatalf("unread: %d", count.Count)
	}

	// One's own notifications only.
	w.saidov.fails("read someone else's notification", "POST", fmt.Sprintf("/notifications/%d/read", list[1].ID), nil, 404, "ERR-NOT-FOUND")
	k.ok("POST", fmt.Sprintf("/notifications/%d/read", list[1].ID), nil, nil)
	k.ok("GET", "/notifications/?unread=true", nil, &list)
	if len(list) != 1 {
		t.Fatalf("unread after reading one: %+v", list)
	}
	var marked struct{ Marked int64 }
	k.ok("POST", "/notifications/read-all", nil, &marked)
	k.ok("GET", "/notifications/unread-count", nil, &count)
	if marked.Marked != 1 || count.Count != 0 {
		t.Fatalf("read-all: marked %d, unread %d", marked.Marked, count.Count)
	}
	var sCount struct{ Count int64 }
	w.saidov.ok("GET", "/notifications/unread-count", nil, &sCount)
	if sCount.Count != 1 {
		t.Fatalf("Saidov's unread changed by Karimov's read-all: %d", sCount.Count)
	}
	// A deadline change is announced with both dates.
	w.giver.ok("PATCH", fmt.Sprintf("/tasks/%d/due-date", c1.ID), map[string]any{"dueDate": day(20), "reason": "Uzaytirildi"}, nil)
	k.ok("GET", "/notifications/?unread=true", nil, &list)
	if len(list) != 1 || list[0].Text != fmt.Sprintf("RT-1 topshirig'i muddati o'zgartirildi: %s → %s", day(10), day(20)) {
		t.Fatalf("deadline notification: %+v", list)
	}
	api{t: t, c: client(t), base: k.base}.fails("anonymous", "GET", "/notifications/", nil, 401, "AUTH-NO-SESSION")
}
