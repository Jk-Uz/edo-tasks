package server_test

// FR-033: the administrator chooses who gets late reminders.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

func TestLateRecipients(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	jobs := w.e.jobs

	// Overdue: one task in vertical A (Karimov), one in B (Saidov).
	lateA := w.send(w.base(w.karimovID)).ID
	lateB := w.send(w.base(w.saidovID)).ID
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() - 2 where id in ($1, $2)`, lateA, lateB)
	reset := func() {
		w.e.pool.Exec(ctx, `delete from notification`)
		w.e.pool.Exec(ctx, `delete from reminder_log`)
	}
	run := func() {
		t.Helper()
		if _, err := jobs.Reminders(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := jobs.GiverDigest(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// who: recipient → "type:count" (count only for digests), sorted.
	who := func() string {
		rows, _ := w.e.pool.Query(ctx, `select e.full_name, n.type, n.payload from notification n join employee e on e.id = n.recipient_id order by 1, 2`)
		var out []string
		for rows.Next() {
			var name, typ string
			var payload []byte
			rows.Scan(&name, &typ, &payload)
			if typ == "NTF-11-DIGEST" {
				var p struct{ Count int }
				json.Unmarshal(payload, &p)
				typ = fmt.Sprintf("digest:%d", p.Count)
			}
			out = append(out, name+" "+typ)
		}
		sort.Strings(out)
		return strings.Join(out, ", ")
	}

	// Default, as BR-042: each executor daily, the giver a digest.
	reset()
	run()
	if got := who(); got != "Giver digest:2, Karimov NTF-11, Saidov NTF-11" {
		t.Errorf("default: %s", got)
	}

	set := func(v ...string) {
		w.admin.ok("PUT", "/settings/reminder.late_recipients", map[string]any{"value": v}, nil)
	}
	// Heads too: each deputy hears about his vertical only; the head of Rahbariyat (no
	// executors there) about nothing.
	set("EXECUTORS", "GIVER", "HEADS")
	reset()
	run()
	if got := who(); got != "Giver digest:2, Heada digest:1, Headb digest:1, Karimov NTF-11, Saidov NTF-11" {
		t.Errorf("with heads: %s", got)
	}

	// Only the giver: executors are no longer chased once late, the digest stays.
	set("GIVER")
	reset()
	run()
	if got := who(); got != "Giver digest:2" {
		t.Errorf("giver only: %s", got)
	}
	// Reminders before the deadline cannot be switched off (BR-044).
	soon := w.send(w.base(w.karimovID)).ID
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() + 1 where id = $1`, soon)
	reset()
	run()
	if got := ntf(w, w.karimovID, soon); got != "NTF-09" {
		t.Errorf("1 day before, executors off for late reminders: %q", got)
	}

	// Someone who is both giver and head gets one digest counting each task once.
	grant(t, w.e, w.giverID, map[string]any{"role": "GIVER"}, map[string]any{"role": "HEAD", "scopeUnitId": w.depA})
	set("GIVER", "HEADS")
	reset()
	run()
	if got := who(); !strings.Contains(got, "Giver digest:2") || strings.Count(got, "Giver") != 1 {
		t.Errorf("giver who is also a head: %s", got)
	}

	for _, bad := range []any{[]string{}, []string{"EVERYONE"}, []string{"GIVER", "GIVER"}, "GIVER"} {
		w.admin.fails(fmt.Sprintf("recipients %v", bad), "PUT", "/settings/reminder.late_recipients", map[string]any{"value": bad}, 400, "SET-RECIPIENTS")
	}
	var all map[string]json.RawMessage
	w.admin.ok("GET", "/settings/", nil, &all)
	if string(all["reminder.late_recipients"]) != `["GIVER","HEADS"]` && string(all["reminder.late_recipients"]) != `["GIVER", "HEADS"]` {
		t.Errorf("stored: %s", all["reminder.late_recipients"])
	}
	// The change is audited (FR-033).
	var n int
	w.e.pool.QueryRow(ctx, `select count(*) from audit_log where object_type = 'system_setting' and object_id = 'reminder.late_recipients'`).Scan(&n)
	if n == 0 {
		t.Error("the setting change is not in the audit log")
	}
}
