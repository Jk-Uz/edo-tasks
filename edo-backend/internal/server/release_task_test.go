package server_test

import (
	"fmt"
	"strings"
	"testing"

	"edo-backend/internal/crypt"
)

// The giver takes a task off control as a whole ("nazoratdan olish") at any time, with a
// note and files: every executor is released, the task is done, and a recurring task
// closes only the current instance.
func TestGiverTakesTaskOffControl(t *testing.T) {
	w := newWorld(t)
	g, k, s := w.giver, w.karimov, w.saidov

	// 2-tur, nobody has sent a result yet; one executor is working, one was returned.
	c := w.send(w.base(w.karimovID, w.saidovID))
	p := fmt.Sprintf("/tasks/%d", c.ID)
	s.ok("POST", p+"/result", map[string]any{"text": "Tayyor"}, nil)
	sx, _ := open(g, c.ID).ex(t, w.saidovID)
	g.ok("POST", fmt.Sprintf("%s/executors/%d/return", p, sx), map[string]any{"comment": "To'ldiring"}, nil)
	if !open(g, c.ID).can("release") {
		t.Fatalf("the giver is not offered release: %v", open(g, c.ID).Actions)
	}
	if open(k, c.ID).can("release") {
		t.Fatal("an executor is offered release")
	}
	k.fails("executor takes the task off control", "POST", p+"/release", nil, 403, "AUTH-FORBIDDEN")
	other := mustUpload(k, "begona.pdf", "x")
	g.fails("someone else's file", "POST", p+"/release", map[string]any{"fileIds": []int64{other}}, 400, "ERR-VALIDATION")

	file := mustUpload(g, "xulosa.pdf", "conclusion")
	var done flowCard
	g.ok("POST", p+"/release", map[string]any{"text": "Masala hal qilindi", "fileIds": []int64{file}}, &done)
	_, ks := done.ex(t, w.karimovID)
	_, ss := done.ex(t, w.saidovID)
	if done.Status != "DONE" || ks != "RELEASED" || ss != "RELEASED" || done.can("release") || !done.can("reopen") {
		t.Fatalf("after release: %+v", done)
	}
	g.fails("release a completed task", "POST", p+"/release", nil, 409, "ERR-CONFLICT")

	// Both executors read the note with its file and are told, with the note.
	for _, a := range []api{k, s} {
		var list []struct {
			Kind  string
			Text  string
			Files []fileT
		}
		a.ok("GET", p+"/entries", nil, &list)
		found := false
		for _, e := range list {
			found = found || (e.Kind == "RELEASE" && e.Text == "Masala hal qilindi" && len(e.Files) == 1 && e.Files[0].ID == file)
		}
		if !found {
			t.Errorf("the release note is not readable: %+v", list)
		}
	}
	if got := ntf(w, w.karimovID, c.ID); got != "NTF-01,NTF-05" {
		t.Errorf("Karimov's notifications: %s", got)
	}
	var sealed, comment string
	w.e.pool.QueryRow(t.Context(), `select payload ->> 'comment' from notification where recipient_id = $1 and task_id = $2 and type = 'NTF-05'`,
		w.saidovID, c.ID).Scan(&sealed)
	if w.e.vault.OpenJSON(crypt.NotificationValue, sealed, &comment) != nil || !crypt.IsSealed(sealed) {
		t.Errorf("NTF-05 comment is not sealed: %q", sealed)
	}
	if comment != "Masala hal qilindi" {
		t.Errorf("NTF-05 comment: %q", comment)
	}
	if h := historyOf(g, c.ID); !strings.HasSuffix(h, "ENTRY_ADDED,RELEASED,RELEASED,COMPLETED") {
		t.Errorf("history: %s", h)
	}

	// Without a note: no entry is written.
	c2 := w.send(w.base(w.karimovID))
	g.ok("POST", fmt.Sprintf("/tasks/%d/release", c2.ID), nil, &done)
	if done.Status != "DONE" || len(reads(g, c2.ID)) != 0 {
		t.Fatalf("release without a note: %s %v", done.Status, reads(g, c2.ID))
	}

	// 1-tur before the main executor's result.
	c3 := w.send(with(w.base(), "distribution", "MAIN_WITH_CO", "executors", []any{
		map[string]any{"employeeId": w.karimovID, "role": "MAIN"},
		map[string]any{"employeeId": w.saidovID, "role": "CO"}}))
	g.ok("POST", fmt.Sprintf("/tasks/%d/release", c3.ID), map[string]any{"text": "Kerak emas"}, &done)
	if done.Status != "DONE" {
		t.Fatalf("1-tur release: %s", done.Status)
	}
	if got := ntf(w, w.saidovID, c3.ID); got != "NTF-01,NTF-06" {
		t.Errorf("co-executor's notifications: %s", got)
	}

	// Recurring: only this instance is closed; the next one starts.
	r := w.send(with(w.base(w.karimovID), "recurrence", "WEEKLY"))
	g.ok("POST", fmt.Sprintf("/tasks/%d/release", r.ID), map[string]any{"text": "Bu hafta shart emas"}, &done)
	list := w.instances(*r.SeriesID)
	if len(list) != 2 || !list[0].Done || list[1].Done || list[1].Seq != 2 {
		t.Fatalf("series after releasing the first instance: %+v", list)
	}
}
