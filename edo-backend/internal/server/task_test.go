package server_test

// Drafts, sending a task, and who sees what.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"
)

// world is a small organisation with people in every role:
//
//	Rais (block)                                   giver, rais
//	Deputy A (block) ── Dept A, Section A1         heada; karimov (executor, Section A1)
//	Deputy B (block) ── Dept B, Kadastr agentligi  headb; saidov (Dept B), qodirov (Kadastr)
//
//	giver: task giver, whole organisation        rais:  head, no scope
//	headA: head of Deputy A's block              headB: head of Deputy B's block
//
// The role rows are written as given, so the tests keep exercising the access rules for
// every kind of row (docs/employee-roles-spec.md §3).
type world struct {
	t *testing.T
	e *env
	structure
	admin                                   api
	doc, typ, form                          int64
	giver, rais, headA, headB               api
	karimov, saidov, qodirov                api
	giverID, karimovID, saidovID, qodirovID int64
	kadUnit                                 int64
}

// person creates an employee in unit (the Rais block when 0) with exactly the given role
// rows, and signs them in.
func (w *world) person(login string, unit int64, roles ...map[string]any) (int64, api) {
	w.t.Helper()
	if unit == 0 {
		unit = w.structure.rais
	}
	var p idOnly
	w.admin.ok("POST", "/employees", map[string]any{"fullName": strings.ToUpper(login[:1]) + login[1:],
		"phone": "+998901234567", "pinfl": newPINFL(), "role": "EXECUTOR", "unitId": unit}, &p)
	grant(w.t, w.e, p.ID, roles...)
	ctx := context.Background()
	if _, err := w.e.pool.Exec(ctx, `update employee set login = $2 where id = $1`, p.ID, login); err != nil {
		w.t.Fatal(err)
	}
	return p.ID, signInAs(w.t, w.e, login, "")
}

// grant replaces a person's role rows with the given ones ({"role": ..., "scopeUnitId": ...}).
func grant(t *testing.T, e *env, id int64, roles ...map[string]any) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `delete from role_assignment where employee_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if _, err := e.pool.Exec(ctx,
			`insert into role_assignment (employee_id, role, scope_unit_id, valid_from, valid_to)
			 values ($1, $2, $3, nullif($4, '')::date, nullif($5, '')::date)`,
			id, r["role"], r["scopeUnitId"], fmt.Sprint(orEmpty(r["validFrom"])), fmt.Sprint(orEmpty(r["validTo"]))); err != nil {
			t.Fatal(err)
		}
	}
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func newWorld(t *testing.T) *world {
	t.Helper()
	e := setup(t)
	w := &world{t: t, e: e, admin: asAdmin(t, e)}
	w.structure = buildStructure(t, w.admin)
	mk := func(path string, body map[string]any) int64 {
		var out idOnly
		w.admin.ok("POST", path, body, &out)
		return out.ID
	}
	w.doc = mk("/references/doc-types/", map[string]any{"code": "RT", "name": map[string]string{"uz": "Rais topshirig'i", "ru": "Поручение председателя"}})
	w.typ = mk("/references/task-types/", map[string]any{"code": "IT", "name": name("IT")})
	w.form = mk("/references/task-forms/", map[string]any{"code": "AX", "name": name("Axborot")})

	// The former subordinate agency is a bo'lim of Deputy B's block.
	w.kadUnit = mk("/org-units", map[string]any{"name": name("Kadastr agentligi"), "parentId": w.depB})

	exec := map[string]any{"role": "EXECUTOR"}
	w.giverID, w.giver = w.person("giver", w.structure.rais, map[string]any{"role": "GIVER"})
	// A head is always over a unit: this one heads the Rahbariyat block (no "Rais" who sees all).
	_, w.rais = w.person("rais", w.structure.rais, map[string]any{"role": "HEAD", "scopeUnitId": w.structure.rais})
	_, w.headA = w.person("heada", w.depA, map[string]any{"role": "HEAD", "scopeUnitId": w.depA})
	_, w.headB = w.person("headb", w.depB, map[string]any{"role": "HEAD", "scopeUnitId": w.depB})
	w.karimovID, w.karimov = w.person("karimov", w.sectionA1, exec)
	w.saidovID, w.saidov = w.person("saidov", w.deptB, exec)
	w.qodirovID, w.qodirov = w.person("qodirov", w.kadUnit, exec)
	return w
}

func day(offset int) string { return time.Now().AddDate(0, 0, offset).Format("2006-01-02") }

// base is a valid one-off task for the given equal executors.
func (w *world) base(executors ...int64) map[string]any {
	ex := []map[string]any{}
	for _, id := range executors {
		ex = append(ex, map[string]any{"employeeId": id, "role": "EQUAL"})
	}
	return map[string]any{
		"docTypeId": w.doc, "taskTypeId": w.typ, "formId": w.form, "text": "Hisobot tayyorlansin",
		"distribution": "EQUAL", "executors": ex, "recurrence": "ONCE", "dueDate": day(10),
	}
}

func with(m map[string]any, kv ...any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		if kv[i+1] == nil {
			delete(out, kv[i].(string))
		} else {
			out[kv[i].(string)] = kv[i+1]
		}
	}
	return out
}

type cardT struct {
	ID       int64
	Number   string
	Status   string
	DaysLeft *int
	DueDate  *string
	SeriesID *int64
	Series   *struct {
		ID           int64
		Seq          int
		Status       string
		IntervalDays *int
		Weekday      *int
		StartDate    string
		EndDate      *string
	}
	CanManage bool
	DocType   struct{ Label string }
	Custom    map[string]any
	Executors []struct {
		EmployeeID int64
		Role       string
		Status     *string
		UnitName   *string
	}
	My *struct{ Role string }
}

func (w *world) send(body map[string]any) cardT {
	w.t.Helper()
	var c cardT
	w.giver.ok("POST", "/tasks", body, &c)
	return c
}

// visibleTo returns the numbers of the tasks a person gets from the list, sorted.
func visibleTo(a api, query string) []string {
	a.t.Helper()
	var items []struct{ Number string }
	a.ok("GET", "/tasks?size=200"+query, nil, &items)
	out := []string{}
	for _, it := range items {
		out = append(out, it.Number)
	}
	sort.Strings(out)
	return out
}

func TestSendTask(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	year := time.Now().Year()
	g := w.giver
	main := func(id int64) map[string]any { return map[string]any{"employeeId": id, "role": "MAIN"} }
	co := func(id int64) map[string]any { return map[string]any{"employeeId": id, "role": "CO"} }
	type1 := with(w.base(), "distribution", "MAIN_WITH_CO", "executors", []any{main(w.karimovID), co(w.saidovID)})

	// The number shown before sending is the number the task gets.
	var prev struct{ Number string }
	g.ok("GET", fmt.Sprintf("/task-numbers/preview?docTypeId=%d", w.doc), nil, &prev)
	if prev.Number != "RT-1" {
		t.Fatalf("preview: %s", prev.Number)
	}

	// Every refusal below must leave no trace: no task, no used number.
	refuse := func(why string, body map[string]any, code string) {
		t.Helper()
		g.fails(why, "POST", "/tasks", body, 400, code)
	}
	refuse("no text", with(w.base(w.karimovID), "text", "  "), "MSG-04")
	refuse("no executors", w.base(), "MSG-01")
	refuse("1-tur without co-executor", with(type1, "executors", []any{main(w.karimovID)}), "MSG-02")
	refuse("1-tur with two main executors", with(type1, "executors", []any{main(w.karimovID), main(w.saidovID)}), "MSG-02")
	refuse("1-tur with an equal executor", with(type1, "executors", []any{main(w.karimovID), co(w.saidovID), map[string]any{"employeeId": w.qodirovID, "role": "EQUAL"}}), "MSG-02")
	refuse("2-tur with a main executor", with(w.base(), "executors", []any{main(w.karimovID)}), "ERR-VALIDATION")
	refuse("same person twice", w.base(w.karimovID, w.karimovID), "ERR-VALIDATION")
	refuse("no deadline", with(w.base(w.karimovID), "dueDate", nil), "ERR-VALIDATION")
	refuse("permanent with a deadline", with(w.base(w.karimovID), "recurrence", "PERMANENT"), "ERR-VALIDATION")
	refuse("unknown recurrence", with(w.base(w.karimovID), "recurrence", "YEARLY"), "ERR-VALIDATION")
	refuse("interval on a one-off task", with(w.base(w.karimovID), "intervalDays", 3), "ERR-VALIDATION")
	refuse("every N days without N", with(w.base(w.karimovID), "recurrence", "EVERY_N_DAYS"), "ERR-VALIDATION")
	refuse("end before first deadline", with(w.base(w.karimovID), "recurrence", "WEEKLY", "endDate", day(5)), "ERR-VALIDATION")
	refuse("unknown employee", w.base(999999), "MSG-06")
	refuse("form given as document type", with(w.base(w.karimovID), "docTypeId", w.form), "ERR-VALIDATION")
	refuse("unknown custom field", with(w.base(w.karimovID), "custom", map[string]any{"salary": 1}), "ERR-VALIDATION")
	w.karimov.fails("an executor sends a task", "POST", "/tasks", w.base(w.saidovID), 403, "AUTH-FORBIDDEN")
	w.rais.fails("a head sends a task", "POST", "/tasks", w.base(w.saidovID), 403, "AUTH-FORBIDDEN")

	var tasks, counters int
	e := w.e
	e.pool.QueryRow(ctx, `select (select count(*) from task), (select count(*) from task_number_counter)`).Scan(&tasks, &counters)
	if tasks != 0 || counters != 0 {
		t.Fatalf("refused sends left %d task(s) and %d counter row(s)", tasks, counters)
	}

	// 2-tur: equal executors, each with a status.
	c := w.send(with(w.base(w.karimovID, w.saidovID), "basisDocNo", "12-RT", "basisDocDate", day(-3)))
	if c.Number != prev.Number || c.Status != "IN_PROGRESS" || *c.DaysLeft != 10 || !c.CanManage || len(c.Executors) != 2 {
		t.Fatalf("sent task: %+v", c)
	}
	for _, x := range c.Executors {
		if x.Role != "EQUAL" || x.Status == nil || *x.Status != "IN_PROGRESS" || x.UnitName == nil {
			t.Fatalf("executor: %+v", x)
		}
	}
	// History and notifications.
	var hist []struct {
		Action string
		Actor  *string
	}
	g.ok("GET", fmt.Sprintf("/tasks/%d/history", c.ID), nil, &hist)
	if len(hist) != 1 || hist[0].Action != "SENT" || hist[0].Actor == nil || *hist[0].Actor != "Giver" {
		t.Fatalf("history: %+v", hist)
	}
	var ntf int
	e.pool.QueryRow(ctx, `select count(*) from notification where type = 'NTF-01' and task_id = $1`, c.ID).Scan(&ntf)
	if ntf != 2 {
		t.Fatalf("NTF-01 notifications: %d, want one per executor", ntf)
	}

	// 1-tur: the co-executor has no status (BR-024).
	c1 := w.send(type1)
	if c1.Number != "RT-2" {
		t.Fatalf("second number: %s", c1.Number)
	}
	for _, x := range c1.Executors {
		if (x.Role == "CO") != (x.Status == nil) {
			t.Fatalf("1-tur executor: %+v", x)
		}
	}
	// The executor sees their own role on the card and cannot manage; labels follow the language.
	_, env := call(t, w.saidov.c, "GET", fmt.Sprintf("%s/tasks/%d", w.saidov.base, c1.ID), "ru", nil)
	var mine cardT
	json.Unmarshal(env.Data, &mine)
	if mine.My == nil || mine.My.Role != "CO" || mine.CanManage || mine.DocType.Label != "Поручение председателя" {
		t.Fatalf("co-executor's card: %+v", mine)
	}

	// A number entered by hand (an old task keeping its number, or the number of its source
	// document): it may repeat; automatic numbering and its preview skip it.
	manual := "RT-3"
	if got := w.send(with(w.base(w.karimovID), "number", manual)); got.Number != manual {
		t.Fatalf("manual number: %s", got.Number)
	}
	for range 3 { // reading the preview never moves the counter
		g.ok("GET", fmt.Sprintf("/task-numbers/preview?docTypeId=%d", w.doc), nil, &prev)
		if prev.Number != "RT-4" {
			t.Fatalf("preview after a manual number: %s", prev.Number)
		}
	}
	if got := w.send(with(w.base(w.karimovID), "number", manual)); got.Number != manual {
		t.Fatalf("a manual number used again: %s", got.Number)
	}
	refuse("manual number with bad characters", with(w.base(w.karimovID), "number", "RT<1>"), "ERR-VALIDATION")
	if got := w.send(w.base(w.karimovID)); got.Number != "RT-4" {
		t.Fatalf("number after a manual one: %s", got.Number)
	}

	// Permanent: no deadline, never overdue.
	perm := w.send(with(w.base(w.karimovID), "recurrence", "PERMANENT", "dueDate", nil))
	if perm.DueDate != nil || perm.DaysLeft != nil || perm.Status != "IN_PROGRESS" || perm.SeriesID != nil {
		t.Fatalf("permanent task: %+v", perm)
	}

	// Recurring: a series is created with the rule derived from the first deadline.
	weekly := w.send(with(w.base(w.karimovID), "recurrence", "WEEKLY", "endDate", day(100)))
	every3 := w.send(with(w.base(w.karimovID), "recurrence", "EVERY_N_DAYS", "intervalDays", 3))
	if weekly.SeriesID == nil || every3.SeriesID == nil {
		t.Fatal("recurring task has no series")
	}
	var wd, interval *int
	var seriesExecutors int
	e.pool.QueryRow(ctx, `select weekday, (select count(*) from task_series_executor where series_id = s.id) from task_series s where id = $1`, *weekly.SeriesID).Scan(&wd, &seriesExecutors)
	e.pool.QueryRow(ctx, `select interval_days from task_series where id = $1`, *every3.SeriesID).Scan(&interval)
	due, _ := time.Parse("2006-01-02", day(10))
	iso := int(due.Weekday())
	if iso == 0 {
		iso = 7
	}
	if wd == nil || *wd != iso || seriesExecutors != 1 || interval == nil || *interval != 3 {
		t.Fatalf("series: weekday=%v (want %d) executors=%d interval=%v", wd, iso, seriesExecutors, interval)
	}
	// The card carries the rule, read back from GET /tasks/{id} too.
	var got cardT
	w.giver.ok("GET", fmt.Sprintf("/tasks/%d", every3.ID), nil, &got)
	if sr := got.Series; sr == nil || sr.ID != *every3.SeriesID || sr.Seq != 1 || sr.Status != "ACTIVE" ||
		sr.IntervalDays == nil || *sr.IntervalDays != 3 || sr.Weekday != nil || sr.StartDate == "" || sr.EndDate != nil {
		t.Fatalf("card series: %+v", got.Series)
	}
	if weekly.Series == nil || weekly.Series.Weekday == nil || *weekly.Series.Weekday != iso ||
		weekly.Series.EndDate == nil || *weekly.Series.EndDate != day(100) || perm.Series != nil {
		t.Fatalf("weekly card series: %+v, permanent: %+v", weekly.Series, perm.Series)
	}
	// Monthly on the 31st: the first deadline may be a shorter month's last day, nothing else.
	feb := time.Date(year+1, 2, 28, 0, 0, 0, 0, time.UTC)
	if feb.AddDate(0, 0, 1).Month() == time.February { // leap year
		feb = feb.AddDate(0, 0, 1)
	}
	monthly := w.send(with(w.base(w.karimovID), "recurrence", "MONTHLY", "monthDay", 31, "dueDate", feb.Format("2006-01-02")))
	var md int
	e.pool.QueryRow(ctx, `select month_day from task_series where id = $1`, *monthly.SeriesID).Scan(&md)
	if md != 31 {
		t.Fatalf("monthly series day: %d", md)
	}
	refuse("monthly: deadline not on the chosen day", with(w.base(w.karimovID), "recurrence", "MONTHLY", "monthDay", 31, "dueDate", feb.AddDate(0, 0, -1).Format("2006-01-02")), "ERR-VALIDATION")

	// Someone who has left cannot be chosen (BR-012); an inactive list value neither (BR-001).
	w.admin.ok("POST", fmt.Sprintf("/employees/%d/dismiss", w.qodirovID), nil, nil)
	refuse("executor who left", w.base(w.qodirovID), "MSG-06")
	w.admin.ok("PATCH", fmt.Sprintf("/references/task-forms/%d", w.form), map[string]any{"active": false}, nil)
	refuse("inactive form", w.base(w.karimovID), "ERR-VALIDATION")
	w.admin.ok("PATCH", fmt.Sprintf("/references/task-forms/%d", w.form), map[string]any{"active": true}, nil)

	// Custom fields: required and checked on send, stored on the task.
	w.admin.ok("POST", "/custom-fields/", map[string]any{"code": "priority", "label": name("Muhimlik"), "type": "SELECT", "required": true,
		"options": []any{map[string]any{"code": "high", "label": name("Yuqori"), "active": true}}}, nil)
	refuse("required custom field missing", w.base(w.karimovID), "ERR-VALIDATION")
	refuse("custom value not an option", with(w.base(w.karimovID), "custom", map[string]any{"priority": "low"}), "ERR-VALIDATION")
	if got := w.send(with(w.base(w.karimovID), "custom", map[string]any{"priority": "high"})); got.Custom["priority"] != "high" {
		t.Fatalf("custom values on the task: %+v", got.Custom)
	}

	// The executor limit is a setting (BR-010).
	w.admin.ok("PUT", "/settings/task.max_executors", map[string]any{"value": 1}, nil)
	refuse("too many executors", with(w.base(w.karimovID, w.saidovID), "custom", map[string]any{"priority": "high"}), "ERR-VALIDATION")
}

func TestDrafts(t *testing.T) {
	w := newWorld(t)
	g := w.giver
	_, other := w.person("giver2", 0, map[string]any{"role": "GIVER"})

	// A draft may be incomplete — it is not a task yet.
	var d idOnly
	g.ok("POST", "/task-drafts", map[string]any{"payload": map[string]any{"text": "Chala"}}, &d)
	g.fails("payload that is not an object", "POST", "/task-drafts", map[string]any{"payload": []int{1}}, 400, "ERR-VALIDATION")
	g.fails("empty draft", "POST", "/task-drafts", map[string]any{"payload": map[string]any{"text": "  ", "dueDate": day(3)}}, 400, "MSG-04")
	g.fails("emptied draft", "PUT", fmt.Sprintf("/task-drafts/%d", d.ID), map[string]any{"payload": map[string]any{"docTypeId": w.doc}}, 400, "MSG-04")
	w.karimov.fails("an executor keeps drafts", "GET", "/task-drafts", nil, 403, "AUTH-FORBIDDEN")

	// Only the author sees, changes, sends or deletes it.
	path := fmt.Sprintf("/task-drafts/%d", d.ID)
	for _, c := range []struct{ method, path string }{{"GET", path}, {"PUT", path}, {"DELETE", path}, {"POST", path + "/send"}} {
		other.fails("another giver "+c.method, c.method, c.path, map[string]any{"payload": map[string]any{"text": "begona"}}, 404, "ERR-NOT-FOUND")
	}
	var theirs []idOnly
	other.ok("GET", "/task-drafts", nil, &theirs)
	if len(theirs) != 0 {
		t.Fatalf("another giver sees the draft: %+v", theirs)
	}
	// It is in no task list and no counter moved.
	if got := visibleTo(g, ""); len(got) != 0 {
		t.Fatalf("a draft appears among tasks: %v", got)
	}

	// Sending an incomplete draft is refused and the draft stays.
	g.fails("send an incomplete draft", "POST", path+"/send", nil, 400, "ERR-VALIDATION")
	var mineList []idOnly
	g.ok("GET", "/task-drafts", nil, &mineList)
	if len(mineList) != 1 {
		t.Fatalf("draft lost after a refused send: %+v", mineList)
	}

	// Completed and sent: it becomes a task and the draft is gone.
	g.ok("PUT", path, map[string]any{"payload": w.base(w.karimovID)}, nil)
	var c cardT
	g.ok("POST", path+"/send", nil, &c)
	if c.Status != "IN_PROGRESS" || len(c.Executors) != 1 {
		t.Fatalf("task from draft: %+v", c)
	}
	g.fails("the draft after sending", "GET", path, nil, 404, "ERR-NOT-FOUND")
	g.fails("send twice", "POST", path+"/send", nil, 404, "ERR-NOT-FOUND")
	if got := visibleTo(g, ""); len(got) != 1 {
		t.Fatalf("tasks after sending the draft: %v", got)
	}

	// The only thing a giver can delete is their own draft (BR-018).
	g.ok("POST", "/task-drafts", map[string]any{"payload": map[string]any{"text": "O'chiriladi"}}, &d)
	g.ok("DELETE", fmt.Sprintf("/task-drafts/%d", d.ID), nil, nil)
	g.fails("delete a task", "DELETE", fmt.Sprintf("/tasks/%d", c.ID), nil, 405, "ERR-METHOD-NOT-ALLOWED")
}

func TestVisibility(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	n := func(i int) string { return fmt.Sprintf("RT-%d", i) }

	t1 := w.send(with(w.base(w.karimovID), "text", "Yo'l loyihasi"))           // Deputy A's vertical
	t2 := w.send(with(w.base(w.saidovID), "text", "Byudjet 100% bajarilishi")) // Deputy B's vertical
	t3 := w.send(w.base(w.qodirovID))                                          // subordinate organisation curated by Deputy B
	t4 := w.send(w.base(w.karimovID, w.saidovID))                              // both verticals

	check := func(who string, a api, want ...string) {
		t.Helper()
		got := visibleTo(a, "")
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s sees %v, want %v", who, got, want)
		}
	}
	check("task giver", w.giver, n(1), n(2), n(3), n(4))
	check("head of the Rahbariyat block (no executors there)", w.rais)
	check("head of vertical A", w.headA, n(1), n(4))
	check("head of block B (incl. the former agency)", w.headB, n(2), n(3), n(4))
	check("executor Karimov", w.karimov, n(1), n(4))
	check("executor Saidov", w.saidov, n(2), n(4))
	check("executor in the subordinate organisation", w.qodirov, n(3))
	check("administrator", w.admin) // sees no task content (BR-059)

	// The card obeys the same rule, and a refusal is audited (MSG-12).
	w.headA.ok("GET", fmt.Sprintf("/tasks/%d", t1.ID), nil, nil)
	w.headA.fails("head A opens a task of vertical B", "GET", fmt.Sprintf("/tasks/%d", t2.ID), nil, 403, "MSG-12")
	w.karimov.fails("executor opens someone else's task", "GET", fmt.Sprintf("/tasks/%d", t3.ID), nil, 403, "MSG-12")
	w.karimov.fails("executor reads someone else's history", "GET", fmt.Sprintf("/tasks/%d/history", t3.ID), nil, 403, "MSG-12")
	w.admin.fails("administrator opens a task", "GET", fmt.Sprintf("/tasks/%d", t1.ID), nil, 403, "MSG-12")
	w.giver.fails("task that does not exist", "GET", "/tasks/999999", nil, 404, "ERR-NOT-FOUND")
	var denied int
	w.e.pool.QueryRow(ctx, `select count(*) from audit_log where action = 'ACCESS_DENIED'`).Scan(&denied)
	if denied != 4 {
		t.Errorf("%d refusals audited, want 4", denied)
	}
	// Filters cannot be used to look outside one's visibility.
	if got := visibleTo(w.karimov, fmt.Sprintf("&executorId=%d", w.saidovID)); strings.Join(got, ",") != n(4) {
		t.Errorf("Karimov filtering by Saidov gets %v, want only the shared task", got)
	}
	if got := visibleTo(w.headA, fmt.Sprintf("&unitId=%d", w.depB)); strings.Join(got, ",") != n(4) {
		t.Errorf("head A filtering by vertical B gets %v, want only the shared task", got)
	}

	// A transfer changes visibility at once (BR-092): Karimov moves to Dept B today.
	w.admin.ok("PATCH", fmt.Sprintf("/employees/%d", w.karimovID), map[string]any{"unitId": w.deptB}, nil)
	check("head A after Karimov left the vertical", w.headA)
	check("head B after Karimov joined the vertical", w.headB, n(1), n(2), n(3), n(4))
	check("Karimov himself", w.karimov, n(1), n(4))

	// A unit moved to another vertical takes its tasks along: Dept B goes under Deputy A.
	w.admin.ok("POST", fmt.Sprintf("/org-units/%d/move", w.deptB), map[string]any{"parentId": w.depA}, nil)
	check("head A after Dept B moved under Deputy A", w.headA, n(1), n(2), n(4))
	check("head B after losing Dept B", w.headB, n(3)) // Kadastr is still a bo'lim of block B

	// Filters, search and sorting (as the task giver, who sees everything).
	g := w.giver
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() - 2 where id = $1`, t1.ID)
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() where id = $1`, t2.ID)
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() + 2 where id = $1`, t3.ID)
	w.e.pool.Exec(ctx, `update task set completed_at = now(), completed_late = true where id = $1`, t4.ID)
	for query, want := range map[string]string{
		"&status=OVERDUE":                   n(1),
		"&status=IN_PROGRESS":               n(2) + "," + n(3),
		"&status=DONE":                      n(4),
		"&deadlineGroup=OVERDUE":            n(1),
		"&deadlineGroup=TODAY":              n(2),
		"&deadlineGroup=NEAR":               n(3),
		"&q=yo'l":                           n(1), // case-insensitive, in the text
		"&q=YOL":                            n(1), // apostrophes do not matter
		"&q=loyiha":                         n(1), // a word beginning
		"&q=йўл":                            n(1), // Cyrillic йўл is Latin yo'l
		"&q=oyiha":                          "",   // not the middle of a word (D17)
		"&q=100%25":                         n(2), // the word 100; "%" is no word
		"&q=byudjet+bajar":                  n(2), // every word, in any order
		"&q=byudjet+loyiha":                 "",   // ... all of them
		"&q=T-3":                            n(3), // in the number
		"&q=%25":                            "",   // punctuation alone finds nothing in the text
		"&mine=true":                        "",   // the giver is nobody's executor
		"&from=" + day(1) + "&to=" + day(5): n(3),
		fmt.Sprintf("&executorId=%d", w.qodirovID): n(3),
		fmt.Sprintf("&unitId=%d", w.kadUnit):       n(3),
		fmt.Sprintf("&giverId=%d", w.giverID):      n(1) + "," + n(2) + "," + n(3) + "," + n(4),
		fmt.Sprintf("&docType=%d", w.form):         "",
	} {
		if got := strings.Join(visibleTo(g, query), ","); got != want {
			t.Errorf("filter %q: %s, want %s", query, got, want)
		}
	}
	if got := strings.Join(visibleTo(w.saidov, "&mine=true"), ","); got != n(2)+","+n(4) {
		t.Errorf("Saidov's own tasks: %s", got)
	}
	g.fails("unknown status", "GET", "/tasks?status=LATE", nil, 400, "ERR-VALIDATION")
	g.fails("unknown sort", "GET", "/tasks?sort=text", nil, 400, "ERR-VALIDATION")
	g.fails("bad date", "GET", "/tasks?from=01.01.2026", nil, 400, "ERR-VALIDATION")
	g.fails("filter on a field that is not filterable", "GET", "/tasks?cf.priority=high", nil, 400, "ERR-VALIDATION")

	// Default order: nearest deadline first; paging reports the full count.
	var page []struct {
		Number    string
		Executors string
		MyRole    *string
	}
	status, env := g.do("GET", "/tasks?size=2&page=0", nil)
	json.Unmarshal(env.Data, &page)
	var paging struct {
		Paging struct{ Total int64 }
	}
	if status != 200 || len(page) != 2 || page[0].Number != n(1) || page[1].Number != n(2) {
		t.Fatalf("first page: %+v", page)
	}
	resp, _ := g.c.Get(g.base + "/tasks?size=2&page=1")
	json.NewDecoder(resp.Body).Decode(&paging)
	resp.Body.Close()
	if paging.Paging.Total != 4 {
		t.Fatalf("total: %d", paging.Paging.Total)
	}
	// The list shows executor names and the reader's own role.
	var saidovList []struct {
		Number    string
		Executors string
		MyRole    *string
	}
	w.saidov.ok("GET", "/tasks?sort=number", nil, &saidovList)
	if len(saidovList) != 2 || saidovList[1].Executors != "Karimov, Saidov" || saidovList[1].MyRole == nil || *saidovList[1].MyRole != "EQUAL" {
		t.Fatalf("Saidov's list: %+v", saidovList)
	}

	// Custom field filter.
	w.admin.ok("POST", "/custom-fields/", map[string]any{"code": "region", "label": name("Hudud"), "type": "TEXT", "filterable": true}, nil)
	w.send(with(w.base(w.saidovID), "custom", map[string]any{"region": "Toshkent"}))
	if got := strings.Join(visibleTo(g, "&cf.region=Toshkent"), ","); got != n(5) {
		t.Errorf("custom field filter: %s", got)
	}

	// List rows carry the values of fields marked "show in list", and only those.
	type row struct {
		Number string
		Custom map[string]any
	}
	customOf := func() map[string]any {
		var rows []row
		g.ok("GET", "/tasks?cf.region=Toshkent", nil, &rows)
		if len(rows) != 1 {
			t.Fatalf("rows: %+v", rows)
		}
		return rows[0].Custom
	}
	if c := customOf(); len(c) != 0 {
		t.Errorf("field not shown in list leaked into the row: %v", c)
	}
	var fields []struct {
		ID   int64
		Code string
	}
	w.admin.ok("GET", "/custom-fields/", nil, &fields)
	for _, f := range fields {
		if f.Code == "region" {
			w.admin.ok("PATCH", fmt.Sprintf("/custom-fields/%d", f.ID), map[string]any{"showInList": true}, nil)
		}
	}
	if c := customOf(); c["region"] != "Toshkent" || len(c) != 1 {
		t.Errorf("list row custom values: %v", c)
	}
}

// A one-off task may be sent with a deadline already past: it is overdue from the start.
// Moving a deadline later still refuses a past date (MSG-03).
func TestTaskPastDeadline(t *testing.T) {
	w := newWorld(t)
	g := w.giver
	var c struct {
		ID            int64
		DueDate       string
		Status        string
		DaysLeft      *int
		DeadlineGroup *string
	}
	g.ok("POST", "/tasks", with(w.base(w.karimovID), "dueDate", day(-3)), &c)
	if c.DueDate != day(-3) || c.Status != "OVERDUE" || c.DaysLeft == nil || *c.DaysLeft != -3 || c.DeadlineGroup == nil || *c.DeadlineGroup != "OVERDUE" {
		t.Fatalf("past deadline: %+v", c)
	}
	if n := listTotal(g, "deadlineGroup=OVERDUE"); n != 1 {
		t.Errorf("overdue list: %d", n)
	}
	g.fails("recurring start in the past", "POST", "/tasks", with(w.base(w.karimovID), "recurrence", "DAILY", "dueDate", nil, "startDate", day(-1)), 400, "ERR-VALIDATION")
}
