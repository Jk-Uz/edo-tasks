package server_test

// Recurring tasks, scheduled reminders and Telegram delivery.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// finish plays one instance through: the executor sends a result, the giver releases.
func (w *world) finish(taskID int64, executor api, employeeID int64) flowCard {
	w.t.Helper()
	p := fmt.Sprintf("/tasks/%d", taskID)
	executor.ok("POST", p+"/result", map[string]any{"text": "Bajarildi", "confirmClose": true}, nil)
	x, _ := open(w.giver, taskID).ex(w.t, employeeID)
	var c flowCard
	w.giver.ok("POST", fmt.Sprintf("%s/executors/%d/release", p, x), nil, &c)
	return c
}

type instance struct {
	ID      int64
	Number  string
	Due     string
	Seq     int
	Done    bool
	Flagged bool
}

// instances lists a series' tasks in order.
func (w *world) instances(seriesID int64) []instance {
	w.t.Helper()
	rows, err := w.e.pool.Query(context.Background(),
		`select id, number, to_char(due_date, 'YYYY-MM-DD'), series_seq, completed_at is not null, needs_reassign
		   from task where series_id = $1 order by series_seq`, seriesID)
	if err != nil {
		w.t.Fatal(err)
	}
	var out []instance
	for rows.Next() {
		var i instance
		rows.Scan(&i.ID, &i.Number, &i.Due, &i.Seq, &i.Done, &i.Flagged)
		out = append(out, i)
	}
	return out
}

func seriesStatus(w *world, id int64) string {
	var s struct{ Status string }
	w.giver.ok("GET", fmt.Sprintf("/series/%d", id), nil, &s)
	return s.Status
}

func TestRecurringSeries(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	g, k := w.giver, w.karimov

	first := w.send(with(w.base(w.karimovID), "recurrence", "WEEKLY"))
	sid := *first.SeriesID

	// Releasing an instance creates the next one, a week after the previous deadline (BR-046, BR-051).
	w.finish(first.ID, k, w.karimovID)
	in := w.instances(sid)
	if len(in) != 2 || !in[0].Done || in[1].Done || in[1].Seq != 2 || in[1].Due != day(17) || in[1].Number == in[0].Number {
		t.Fatalf("after the first release: %+v", in)
	}
	next := open(k, in[1].ID)
	if _, st := next.ex(t, w.karimovID); st != "IN_PROGRESS" || next.Status != "IN_PROGRESS" {
		t.Fatalf("next instance: %+v", next)
	}
	if ntf(w, w.karimovID, in[1].ID) != "NTF-02" || ntf(w, w.giverID, in[1].ID) != "NTF-02" {
		t.Fatalf("NTF-02: executor %q, giver %q", ntf(w, w.karimovID, in[1].ID), ntf(w, w.giverID, in[1].ID))
	}
	// The new instance starts its own history, by the system.
	var hist []struct {
		Action string
		Actor  *string
	}
	g.ok("GET", fmt.Sprintf("/tasks/%d/history", in[1].ID), nil, &hist)
	if len(hist) != 1 || hist[0].Action != "SENT" || hist[0].Actor != nil {
		t.Fatalf("history of the next instance: %+v", hist)
	}

	// Reopening and completing an old instance again does not create a second successor.
	g.ok("POST", fmt.Sprintf("/tasks/%d/reopen", first.ID), map[string]any{"reason": "Tekshirish"}, nil)
	x, _ := open(g, first.ID).ex(t, w.karimovID)
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/release", first.ID, x), nil, nil)
	if got := w.instances(sid); len(got) != 2 {
		t.Fatalf("instances after reopening an old one: %+v", got)
	}

	// A replacement on one instance is for that instance; the next goes to the series' people (BR-054)...
	x, _ = open(g, in[1].ID).ex(t, w.karimovID)
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/replace", in[1].ID, x), map[string]any{"employeeId": w.saidovID, "reason": "Ta'til"}, nil)
	w.finish(in[1].ID, w.saidov, w.saidovID)
	in = w.instances(sid)
	third := open(g, in[2].ID)
	if _, st := third.ex(t, w.karimovID); len(in) != 3 || st != "IN_PROGRESS" || len(third.Executors) != 1 {
		t.Fatalf("third instance after a one-off replacement: %+v", third.Executors)
	}
	// ...unless the giver says the change is for the series too.
	x, _ = third.ex(t, w.karimovID)
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/replace", in[2].ID, x),
		map[string]any{"employeeId": w.saidovID, "reason": "Doimiy", "updateSeries": true}, nil)

	// Released weeks late: the next deadline skips the weeks already gone, keeping the weekday (BR-051).
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() - 20 where id = $1`, in[2].ID)
	w.finish(in[2].ID, w.saidov, w.saidovID)
	in = w.instances(sid)
	if len(in) != 4 || in[3].Due != day(1) { // -20, -13, -6, +1
		t.Fatalf("after a late release: %+v", in[3])
	}
	if c := open(g, in[3].ID); c.Executors[0].EmployeeID != w.saidovID {
		t.Fatalf("series executor not updated: %+v", c.Executors)
	}

	// --- "Take off control for good" (BR-052, BR-053) ---
	cur := in[3].ID
	p := fmt.Sprintf("/tasks/%d", cur)
	w.saidov.fails("stop request without the confirmation", "POST", p+"/result", map[string]any{"text": "Endi kerak emas", "stopSeries": true}, 409, "MSG-19")
	w.saidov.ok("POST", p+"/result", map[string]any{"text": "Endi kerak emas", "stopSeries": true, "confirmStop": true}, nil)
	c := open(g, cur)
	sx, _ := c.ex(t, w.saidovID)
	if !c.Executors[0].StopRequested || strings.Join(c.Executors[0].Actions, ",") != "seriesDecision,return,replace" {
		t.Fatalf("card with a stop request: %+v", c.Executors[0])
	}
	if !strings.Contains(ntf(w, w.giverID, cur), "NTF-15") {
		t.Fatalf("giver not asked for consent: %s", ntf(w, w.giverID, cur))
	}
	decide := fmt.Sprintf("%s/executors/%d/series-decision", p, sx)
	g.fails("release before deciding", "POST", fmt.Sprintf("%s/executors/%d/release", p, sx), nil, 409, "ERR-CONFLICT")
	g.fails("reject without a reason", "POST", decide, map[string]any{"approve": false}, 400, "MSG-20")
	w.saidov.fails("executor decides himself", "POST", decide, map[string]any{"approve": true}, 403, "AUTH-FORBIDDEN")

	// Rejected: the series goes on; the result is then released as usual and the next instance appears.
	g.ok("POST", decide, map[string]any{"approve": false, "comment": "Hali kerak"}, &c)
	if c.Executors[0].StopRequested || strings.Join(c.Executors[0].Actions, ",") != "release,return,replace" || seriesStatus(w, sid) != "ACTIVE" {
		t.Fatalf("after rejecting: %+v, series %s", c.Executors[0], seriesStatus(w, sid))
	}
	g.fails("decide twice", "POST", decide, map[string]any{"approve": true}, 409, "ERR-CONFLICT")
	g.ok("POST", fmt.Sprintf("%s/executors/%d/release", p, sx), nil, nil)
	in = w.instances(sid)
	if len(in) != 5 {
		t.Fatalf("series stopped although the request was rejected: %+v", in)
	}

	// Approved: the executor is released, the series ends, no further instance.
	cur = in[4].ID
	p = fmt.Sprintf("/tasks/%d", cur)
	w.saidov.ok("POST", p+"/result", map[string]any{"text": "Yakunlandi", "stopSeries": true, "confirmStop": true}, nil)
	sx, _ = open(g, cur).ex(t, w.saidovID)
	g.ok("POST", fmt.Sprintf("%s/executors/%d/series-decision", p, sx), map[string]any{"approve": true}, &c)
	if c.Status != "DONE" || seriesStatus(w, sid) != "STOPPED" || len(w.instances(sid)) != 5 {
		t.Fatalf("after approving: task %s, series %s, %d instances", c.Status, seriesStatus(w, sid), len(w.instances(sid)))
	}
	if !strings.HasSuffix(ntf(w, w.saidovID, cur), "NTF-16,NTF-05") {
		t.Fatalf("executor's notifications: %s", ntf(w, w.saidovID, cur))
	}
	if got := historyOf(g, cur); got != "SENT,RESULT_SUBMITTED,SERIES_STOPPED,RELEASED,COMPLETED" {
		t.Fatalf("history: %s", got)
	}

	// The flag means nothing on a one-off task.
	once := w.send(w.base(w.karimovID))
	k.fails("stop request on a one-off task", "POST", fmt.Sprintf("/tasks/%d/result", once.ID), map[string]any{"text": "x", "stopSeries": true}, 400, "ERR-VALIDATION")
}

func TestSeriesEndAndGiverStop(t *testing.T) {
	w := newWorld(t)
	g, k := w.giver, w.karimov

	// An end date: instances are created while the next deadline is not after it.
	a := w.send(with(w.base(w.karimovID), "recurrence", "EVERY_N_DAYS", "intervalDays", 3, "endDate", day(14))) // due +10
	w.finish(a.ID, k, w.karimovID)
	in := w.instances(*a.SeriesID)
	if len(in) != 2 || in[1].Due != day(13) {
		t.Fatalf("second instance: %+v", in)
	}
	w.finish(in[1].ID, k, w.karimovID) // next would be +16, after the end date
	if got := w.instances(*a.SeriesID); len(got) != 2 || seriesStatus(w, *a.SeriesID) != "STOPPED" {
		t.Fatalf("after the end date: %d instances, series %s", len(got), seriesStatus(w, *a.SeriesID))
	}

	// The giver stops a series directly: the current instance stays, nothing follows.
	b := w.send(with(w.base(w.karimovID), "recurrence", "MONTHLY", "dueDate", day(10)))
	stop := fmt.Sprintf("/series/%d/stop", *b.SeriesID)
	g.fails("stop without a reason", "POST", stop, map[string]any{}, 400, "MSG-10")
	k.fails("executor stops a series", "POST", stop, map[string]any{"reason": "x"}, 403, "AUTH-FORBIDDEN")
	g.ok("POST", stop, map[string]any{"reason": "Loyiha yopildi"}, nil)
	g.fails("stop twice", "POST", stop, map[string]any{"reason": "x"}, 409, "ERR-CONFLICT")
	g.fails("unknown series", "POST", "/series/999999/stop", map[string]any{"reason": "x"}, 404, "ERR-NOT-FOUND")
	if c := w.finish(b.ID, k, w.karimovID); c.Status != "DONE" || len(w.instances(*b.SeriesID)) != 1 {
		t.Fatalf("stopped series produced another instance")
	}
	if got := historyOf(g, b.ID); !strings.Contains(got, "SERIES_STOPPED") {
		t.Fatalf("stop not in the history: %s", got)
	}

	var list []struct {
		ID        int64
		Status    string
		Instances int
		Executors string
	}
	g.ok("GET", "/series?status=STOPPED", nil, &list)
	if len(list) != 2 || list[0].ID != *b.SeriesID || list[0].Executors != "Karimov" || list[1].Instances != 2 {
		t.Fatalf("series list: %+v", list)
	}
	g.ok("GET", "/series?status=ACTIVE", nil, &list)
	if len(list) != 0 {
		t.Fatalf("active series: %+v", list)
	}

	// Someone in the series has left: the next instance is still created, flagged for the giver.
	c := w.send(with(w.base(w.karimovID, w.qodirovID), "recurrence", "WEEKLY"))
	p := fmt.Sprintf("/tasks/%d", c.ID)
	k.ok("POST", p+"/result", map[string]any{"text": "x"}, nil)
	w.qodirov.ok("POST", p+"/result", map[string]any{"text": "x"}, nil)
	w.admin.ok("POST", fmt.Sprintf("/employees/%d/dismiss", w.qodirovID), nil, nil)
	card := open(g, c.ID)
	for _, x := range card.Executors {
		g.ok("POST", fmt.Sprintf("%s/executors/%d/release", p, x.ID), nil, nil)
	}
	in = w.instances(*c.SeriesID)
	if len(in) != 2 || !in[1].Flagged {
		t.Fatalf("next instance with a departed executor: %+v", in)
	}
}

func TestReminderJobs(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	g := w.giver
	jobs := w.e.jobs

	// Karimov still owes a result on every task; Saidov has sent his.
	mk := func(offset int) int64 {
		id := w.send(w.base(w.karimovID, w.saidovID)).ID
		w.saidov.ok("POST", fmt.Sprintf("/tasks/%d/result", id), map[string]any{"text": "Tayyor"}, nil)
		w.e.pool.Exec(ctx, `update task set due_date = edo_today() + $2::int where id = $1`, id, offset)
		return id
	}
	in3, in1, today, late := mk(3), mk(1), mk(0), mk(-1)
	far := mk(7)
	w.e.pool.Exec(ctx, `delete from notification`) // start counting from here

	count := func(n int64, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Midnight job: one task is overdue. The history gets its line; both unreleased
	// executors and the giver are told — once (BR-041).
	if n := count(jobs.Overdue(ctx)); n != 1 {
		t.Fatalf("overdue tasks marked: %d", n)
	}
	if n := count(jobs.Overdue(ctx)); n != 0 {
		t.Fatalf("overdue marked again: %d", n)
	}
	if ntf(w, w.karimovID, late) != "NTF-10" || ntf(w, w.saidovID, late) != "NTF-10" || ntf(w, w.giverID, late) != "NTF-10" {
		t.Fatalf("NTF-10: %q %q %q", ntf(w, w.karimovID, late), ntf(w, w.saidovID, late), ntf(w, w.giverID, late))
	}
	if got := historyOf(g, late); !strings.HasSuffix(got, ",OVERDUE") {
		t.Fatalf("history of the overdue task: %s", got)
	}

	// Morning job: each reminder goes to Karimov only — Saidov's result is in (BR-039).
	if n := count(jobs.Reminders(ctx)); n != 4 {
		t.Fatalf("reminders sent: %d, want 4", n)
	}
	for task, want := range map[int64]string{in3: "NTF-08", in1: "NTF-09", today: "NTF-17", late: "NTF-10,NTF-11", far: ""} {
		if got := ntf(w, w.karimovID, task); got != want {
			t.Errorf("Karimov, task %d: %q, want %q", task, got, want)
		}
	}
	if got := ntf(w, w.saidovID, in3) + ntf(w, w.saidovID, in1) + ntf(w, w.saidovID, today); got != "" {
		t.Errorf("Saidov was reminded although his result is in: %s", got)
	}
	// Running again the same day sends nothing: a restart cannot duplicate reminders.
	if n := count(jobs.Reminders(ctx)); n != 0 {
		t.Fatalf("reminders repeated: %d", n)
	}

	// A moved deadline gets its own reminders (BR-036).
	g.ok("PATCH", fmt.Sprintf("/tasks/%d/due-date", far), map[string]any{"dueDate": day(1), "reason": "Tezlashtirildi"}, nil)
	if n := count(jobs.Reminders(ctx)); n != 1 || !strings.HasSuffix(ntf(w, w.karimovID, far), "NTF-09") {
		t.Fatalf("after moving a deadline to tomorrow: %d sent, Karimov has %s", n, ntf(w, w.karimovID, far))
	}
	// Returned work is owed again: that executor is reminded too.
	sx, _ := open(g, today).ex(t, w.saidovID)
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/return", today, sx), map[string]any{"comment": "To'ldiring"}, nil)
	if n := count(jobs.Reminders(ctx)); n != 1 || !strings.HasSuffix(ntf(w, w.saidovID, today), "NTF-17") {
		t.Fatalf("after a return: %d sent, Saidov has %s", n, ntf(w, w.saidovID, today))
	}

	// The late reminder follows the configured interval: every 2 days → not on day 1 or 3, yes on 2 and 4.
	w.admin.ok("PUT", "/settings/reminder.late_interval_days", map[string]any{"value": 2}, nil)
	for daysLate, want := range map[int]int64{3: 0, 4: 1} {
		w.e.pool.Exec(ctx, `delete from reminder_log`)
		w.e.pool.Exec(ctx, `update task set due_date = edo_today() - $2::int where id = $1`, late, daysLate)
		w.e.pool.Exec(ctx, `update task set due_date = edo_today() + 30 where id <> $1`, late)
		if n := count(jobs.Reminders(ctx)); n != want {
			t.Errorf("%d days late with an interval of 2: %d reminders, want %d", daysLate, n, want)
		}
	}

	// The giver's daily summary: one notice a day with the number of overdue tasks (BR-042).
	if n := count(jobs.GiverDigest(ctx)); n != 1 {
		t.Fatalf("digests: %d", n)
	}
	if n := count(jobs.GiverDigest(ctx)); n != 0 {
		t.Fatalf("digest repeated the same day: %d", n)
	}
	var list []struct{ Type, Text string }
	_, env := call(t, g.c, "GET", g.base+"/notifications/?size=1", "ru", nil)
	json.Unmarshal(env.Data, &list)
	if len(list) != 1 || list[0].Type != "NTF-11-DIGEST" || list[0].Text != "Просроченных поручений: 1" {
		t.Fatalf("digest: %+v", list)
	}
	// A completed task is left alone by every job.
	kx, _ := open(g, late).ex(t, w.karimovID)
	w.karimov.ok("POST", fmt.Sprintf("/tasks/%d/result", late), map[string]any{"text": "x"}, nil)
	sx, _ = open(g, late).ex(t, w.saidovID)
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/release", late, kx), nil, nil)
	g.ok("POST", fmt.Sprintf("/tasks/%d/executors/%d/release", late, sx), nil, nil)
	w.e.pool.Exec(ctx, `delete from reminder_log`)
	if n := count(jobs.Reminders(ctx)); n != 0 {
		t.Fatalf("reminders for a completed task: %d", n)
	}
}

// ---------- fake Telegram Bot API ----------

type fakeTelegram struct {
	srv     *httptest.Server
	mu      sync.Mutex
	token   string
	updates []map[string]any
	nextID  int64
	sent    []string // "chat: text"
	failing int      // answer the next N sendMessage calls with this status
	status  int
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	f := &fakeTelegram{token: "123456789:" + strings.Repeat("A", 35), nextID: 100}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		prefix := "/bot" + f.token + "/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			w.WriteHeader(401)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": 401, "description": "Unauthorized"})
			return
		}
		body, _ := io.ReadAll(r.Body)
		var in map[string]any
		json.Unmarshal(body, &in)
		switch strings.TrimPrefix(r.URL.Path, prefix) {
		case "getMe":
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"username": "edo_test_bot"}})
		case "getUpdates":
			out := f.updates
			f.updates = nil
			if len(out) == 0 {
				f.mu.Unlock()
				time.Sleep(15 * time.Millisecond) // do not spin while idle
				f.mu.Lock()
				out = []map[string]any{}
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": out})
		case "sendMessage":
			if f.failing > 0 {
				f.failing--
				w.WriteHeader(f.status)
				json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": f.status, "description": "simulated"})
				return
			}
			f.sent = append(f.sent, fmt.Sprintf("%v: %v", in["chat_id"], in["text"]))
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{}})
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// say queues a message from a chat to the bot.
func (f *fakeTelegram) say(chat int64, chatType, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	f.updates = append(f.updates, map[string]any{"update_id": f.nextID,
		"message": map[string]any{"text": text, "chat": map[string]any{"id": chat, "type": chatType}}})
}

// take returns and clears what the bot has sent.
func (f *fakeTelegram) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.sent
	f.sent = nil
	return out
}

func TestTelegram(t *testing.T) {
	bot := newFakeTelegram(t)
	e := setup(t, withSSO, func(e *env) { e.telegramAPI = bot.srv.URL })
	// The same world as elsewhere, on this installation.
	w := &world{t: t, e: e, admin: asAdmin(t, e)}
	w.structure = buildStructure(t, w.admin)
	mk := func(path string, body map[string]any) int64 {
		var out idOnly
		w.admin.ok("POST", path, body, &out)
		return out.ID
	}
	w.doc = mk("/references/doc-types/", map[string]any{"code": "RT", "name": name("Rais topshirig'i")})
	w.typ = mk("/references/task-types/", map[string]any{"code": "IT", "name": name("IT")})
	w.form = mk("/references/task-forms/", map[string]any{"code": "AX", "name": name("Axborot")})
	w.giverID, w.giver = w.person("giver", w.structure.rais, map[string]any{"role": "GIVER"})
	w.karimovID, w.karimov = w.person("karimov", w.sectionA1, map[string]any{"role": "EXECUTOR"})
	w.saidovID, w.saidov = w.person("saidov", w.deptB, map[string]any{"role": "EXECUTOR"})
	ctx := context.Background()
	k, a := w.karimov, w.admin

	// Until the administrator sets it up, Telegram is simply not offered.
	var st struct{ Available, Linked bool }
	k.ok("GET", "/me/telegram/", nil, &st)
	if st.Available || st.Linked {
		t.Fatalf("status before setup: %+v", st)
	}
	k.fails("link before setup", "POST", "/me/telegram/link", nil, 409, "ERR-CONFLICT")

	// The token is a secret: stored encrypted, never shown, never in the audit log.
	a.fails("something that is not a token", "PUT", "/settings/telegram.bot_token", map[string]any{"value": "hello"}, 400, "SET-TOKEN")
	a.ok("PUT", "/settings/telegram.bot_token", map[string]any{"value": bot.token}, nil)
	a.ok("PUT", "/settings/telegram.enabled", map[string]any{"value": true}, nil)
	var all map[string]json.RawMessage
	a.ok("GET", "/settings/", nil, &all)
	var stored, audited string
	e.pool.QueryRow(ctx, `select value #>> '{}' from system_setting where key = 'telegram.bot_token'`).Scan(&stored)
	e.pool.QueryRow(ctx, `select string_agg(details::text, ' ') from audit_log`).Scan(&audited)
	if string(all["telegram.bot_token"]) != `"********"` || !strings.HasPrefix(stored, "enc:v1:") || strings.Contains(audited, bot.token) {
		t.Fatalf("token handling: shown %s, stored %.12s…, in audit: %v", all["telegram.bot_token"], stored, strings.Contains(audited, bot.token))
	}
	// Saving the settings form with the mask keeps the token.
	a.ok("PUT", "/settings/telegram.bot_token", map[string]any{"value": "********"}, nil)

	// Linking: a one-time link opens the bot; pressing Start ties the chat to the person.
	var link struct{ URL string }
	k.ok("POST", "/me/telegram/link", nil, &link)
	code, ok := strings.CutPrefix(link.URL, "https://t.me/edo_test_bot?start=")
	if !ok || len(code) < 20 {
		t.Fatalf("link: %s", link.URL)
	}
	poll := func() { // let the bot read what is queued
		c, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		e.tg.Poll(c)
	}
	const chat = 555
	bot.say(-1001, "group", "/start "+code) // a group must not be linkable
	bot.say(777, "private", "/start wrong-code")
	bot.say(chat, "private", "/start "+code)
	bot.say(888, "private", "/start "+code) // the code works once
	bot.say(chat, "private", "salom")
	poll()
	same(t, "bot replies", bot.take(),
		"777: Havola yaroqsiz yoki muddati o'tgan. Tizimdagi profilingizdan yangi havola oling.",
		"555: Telegram ulandi. Endi bildirishnomalar shu yerga ham keladi. O'chirish uchun /stop yuboring.",
		"888: Havola yaroqsiz yoki muddati o'tgan. Tizimdagi profilingizdan yangi havola oling.",
		"555: Bu bot topshiriqlar bo'yicha bildirishnoma yuboradi. Ulash uchun tizimdagi profilingizdan havola oling; o'chirish uchun /stop.")
	k.ok("GET", "/me/telegram/", nil, &st)
	if !st.Available || !st.Linked {
		t.Fatalf("status after linking: %+v", st)
	}

	// A notification reaches the linked chat — by default with number and link only, no task text.
	c := w.send(with(w.base(w.karimovID, w.saidovID), "text", "Maxfiy mazmun"))
	deliver := func() {
		t.Helper()
		if err := e.tg.Deliver(ctx); err != nil {
			t.Fatal(err)
		}
	}
	deliver()
	same(t, "delivered (minimal)", bot.take(),
		fmt.Sprintf("555: Sizga yangi topshiriq yuborildi: %s\n%s/tasks/%d", c.Number, e.url, c.ID))
	deliver()
	if got := bot.take(); len(got) != 0 {
		t.Fatalf("delivered twice: %v", got)
	}
	// Saidov has no chat linked: nothing of his went anywhere.

	// The task text never goes to Telegram, whatever the detail level (data-encryption.md, D36).
	a.ok("PUT", "/settings/telegram.detail_level", map[string]any{"value": "FULL"}, nil)
	c2 := w.send(with(w.base(w.karimovID), "text", "Ochiq mazmun"))
	deliver()
	same(t, "delivered (full)", bot.take(),
		fmt.Sprintf("555: Sizga yangi topshiriq yuborildi: %s\n%s/tasks/%d", c2.Number, e.url, c2.ID))

	// Telegram is down: the message waits and is retried, not lost.
	bot.failing, bot.status = 1, 500
	w.send(w.base(w.karimovID))
	deliver()
	var status string
	var attempts int
	var waits bool
	e.pool.QueryRow(ctx, `select status, attempts, next_try_at > now() from notification_delivery order by id desc limit 1`).Scan(&status, &attempts, &waits)
	if len(bot.take()) != 0 || status != "PENDING" || attempts != 1 || !waits {
		t.Fatalf("after a failed attempt: %s, %d attempt(s), waits=%v", status, attempts, waits)
	}
	deliver() // not due yet
	if got := bot.take(); len(got) != 0 {
		t.Fatalf("retried before the back-off passed: %v", got)
	}
	e.pool.Exec(ctx, `update notification_delivery set next_try_at = now() where status = 'PENDING'`)
	deliver()
	e.pool.QueryRow(ctx, `select status, attempts from notification_delivery order by id desc limit 1`).Scan(&status, &attempts)
	if len(bot.take()) != 1 || status != "SENT" || attempts != 2 {
		t.Fatalf("after the retry: %s, %d attempt(s)", status, attempts)
	}

	// The person blocked the bot: stop writing to that chat.
	bot.failing, bot.status = 1, 403
	w.send(w.base(w.karimovID))
	deliver()
	k.ok("GET", "/me/telegram/", nil, &st)
	e.pool.QueryRow(ctx, `select status from notification_delivery order by id desc limit 1`).Scan(&status)
	if st.Linked || status != "FAILED" {
		t.Fatalf("after the bot was blocked: linked=%v, delivery %s", st.Linked, status)
	}
	w.send(w.base(w.karimovID))
	deliver()
	if got := bot.take(); len(got) != 0 {
		t.Fatalf("still sending to a blocked chat: %v", got)
	}

	// Link again, then switch off from Telegram with /stop.
	k.ok("POST", "/me/telegram/link", nil, &link)
	bot.say(chat, "private", "/start "+strings.TrimPrefix(link.URL, "https://t.me/edo_test_bot?start="))
	bot.say(chat, "private", "/stop")
	poll()
	replies := bot.take()
	k.ok("GET", "/me/telegram/", nil, &st)
	if len(replies) != 2 || replies[1] != "555: Telegram bildirishnomalari o'chirildi." || st.Linked {
		t.Fatalf("after /stop: %v, linked=%v", replies, st.Linked)
	}

	// Someone who has left cannot link a chat, even with a code issued before.
	k.ok("POST", "/me/telegram/link", nil, &link)
	a.ok("POST", fmt.Sprintf("/employees/%d/dismiss", w.karimovID), nil, nil)
	bot.say(chat, "private", "/start "+strings.TrimPrefix(link.URL, "https://t.me/edo_test_bot?start="))
	poll()
	if got := bot.take(); len(got) != 1 || !strings.Contains(got[0], "yaroqsiz") {
		t.Fatalf("link by someone who left: %v", got)
	}

	// Switched off by the administrator: nothing is sent and linking is refused.
	a.ok("PUT", "/settings/telegram.enabled", map[string]any{"value": false}, nil)
	w.saidov.fails("link while switched off", "POST", "/me/telegram/link", nil, 409, "ERR-CONFLICT")
}
