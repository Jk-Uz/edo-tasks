package server_test

import (
	"context"
	"fmt"
	"testing"
)

// A person with all four roles (giver, executor, head, administrator) sees every task and
// may take every action on it, an executor's too, on that executor's behalf; the history
// still names them as the one who acted.
func TestFullAccess(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	// Giver and head over Deputy A's block only: with all four roles the scopes do not narrow.
	_, super := w.person("super", w.depA,
		map[string]any{"role": "GIVER", "scopeUnitId": w.depA}, map[string]any{"role": "HEAD", "scopeUnitId": w.depA},
		map[string]any{"role": "EXECUTOR"}, map[string]any{"role": "ADMIN"})
	// Three of the four roles are not enough.
	_, three := w.person("three", w.depA,
		map[string]any{"role": "GIVER"}, map[string]any{"role": "HEAD", "scopeUnitId": w.depA}, map[string]any{"role": "EXECUTOR"})

	// 1-tur in Deputy B's block: main Saidov, co-executor Qodirov.
	c := w.send(with(w.base(), "distribution", "MAIN_WITH_CO", "executors", []any{
		map[string]any{"employeeId": w.saidovID, "role": "MAIN"}, map[string]any{"employeeId": w.qodirovID, "role": "CO"}}))
	p := fmt.Sprintf("/tasks/%d", c.ID)

	card := open(super, c.ID)
	saidovEx, _ := card.ex(t, w.saidovID)
	qodirovEx, _ := card.ex(t, w.qodirovID)
	if !rowCan(card, w.saidovID, "submitResult") || !rowCan(card, w.saidovID, "addEntry") ||
		!rowCan(card, w.qodirovID, "addEntry") || rowCan(card, w.qodirovID, "submitResult") || !card.can("release") {
		t.Fatalf("full access card: %+v", card)
	}
	if n := listTotal(super, ""); n != 1 {
		t.Errorf("full access sees %d tasks, want 1 (outside its scope)", n)
	}
	if open(three, c.ID).ID != c.ID || rowCan(open(three, c.ID), w.saidovID, "submitResult") {
		t.Error("three roles are offered an executor's action")
	}
	three.fails("three roles send a result for Saidov", "POST", p+"/result",
		map[string]any{"text": "x", "executorId": saidovEx, "confirmClose": true}, 403, "AUTH-FORBIDDEN")
	w.qodirov.fails("a co-executor sends a result for the main one", "POST", p+"/result",
		map[string]any{"text": "x", "executorId": saidovEx, "confirmClose": true}, 403, "AUTH-FORBIDDEN")

	// A note for the co-executor, and the co-executor's own comment taken back.
	super.ok("POST", p+"/entries", map[string]any{"text": "Qodirov uchun izoh", "executorId": qodirovEx}, nil)
	w.qodirov.ok("POST", p+"/entries", map[string]any{"text": "O'zim yozdim"}, nil)
	var list []entryT
	super.ok("GET", p+"/entries", nil, &list)
	var own int64
	for _, e := range list {
		if e.Text == "Qodirov uchun izoh" && (e.Kind != "CO_COMMENT" || e.Author.Name != "Super") {
			t.Errorf("note for Qodirov: %+v", e)
		}
		if e.Text == "O'zim yozdim" {
			own = e.ID
		}
	}
	super.ok("DELETE", fmt.Sprintf("%s/entries/%d", p, own), nil, nil)
	three.fails("three roles take back someone's comment", "DELETE", fmt.Sprintf("%s/entries/%d", p, own), nil, 404, "ERR-NOT-FOUND")

	// The main executor's result, sent for him.
	super.ok("POST", p+"/result", map[string]any{"text": "Bajarildi", "executorId": saidovEx, "confirmClose": true}, nil)
	if _, st := open(w.saidov, c.ID).ex(t, w.saidovID); st != "RESULT_SUBMITTED" {
		t.Fatalf("Saidov's status after the result sent for him: %s", st)
	}
	var who string
	w.e.pool.QueryRow(ctx, `select payload ->> 'executor' from notification where task_id = $1 and type = 'NTF-03'`, c.ID).Scan(&who)
	if who != "Saidov" {
		t.Errorf("the giver is told the result is from %q, want Saidov", who)
	}
	var lines []struct {
		Action   string
		Actor    *string
		Executor *string
	}
	super.ok("GET", p+"/history", nil, &lines)
	found := false
	for _, l := range lines {
		found = found || (l.Action == "RESULT_SUBMITTED" && l.Actor != nil && *l.Actor == "Super" && l.Executor != nil && *l.Executor == "Saidov")
	}
	if !found {
		t.Errorf("history does not name Super as the one who sent Saidov's result: %+v", lines)
	}

	// And the giver's actions.
	super.ok("POST", p+"/release", map[string]any{"text": "Yopildi"}, nil)
	if open(super, c.ID).Status != "DONE" {
		t.Error("full access could not take the task off control")
	}
}
