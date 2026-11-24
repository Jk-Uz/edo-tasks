package server_test

// References, settings, custom fields, numbering and organisation, through the HTTP API.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/auth"
	"edo-backend/internal/numbering"
)

// api is one signed-in client talking to the test server.
type api struct {
	t    *testing.T
	c    *http.Client
	base string
}

func (a api) do(method, path string, body any) (int, envelope) {
	a.t.Helper()
	resp, env := call(a.t, a.c, method, a.base+path, "", body)
	return resp.StatusCode, env
}

// ok performs a request that must succeed and decodes data into out (may be nil).
func (a api) ok(method, path string, body, out any) {
	a.t.Helper()
	status, env := a.do(method, path, body)
	if status != 200 {
		a.t.Fatalf("%s %s: %d %s — %s", method, path, status, env.Code, env.Reason)
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			a.t.Fatalf("%s %s: %v in %s", method, path, err, env.Data)
		}
	}
}

// fails performs a request that must be refused with the given status and code.
func (a api) fails(name, method, path string, body any, wantStatus int, wantCode string) {
	a.t.Helper()
	status, env := a.do(method, path, body)
	if status != wantStatus || env.Code != wantCode {
		a.t.Errorf("%s: got %d %s (%s), want %d %s", name, status, env.Code, env.Reason, wantStatus, wantCode)
	}
}

type idOnly struct {
	ID int64 `json:"id"`
}

func name(uz string) map[string]string { return map[string]string{"uz": uz} }

func asAdmin(t *testing.T, e *env) api {
	return api{t: t, c: adminClient(t, e), base: e.url + "/api/v1"}
}

// signInAs creates a session for an employee with the given password.
func signInAs(t *testing.T, e *env, login, password string) api {
	t.Helper()
	c := client(t)
	if resp, env := call(t, c, "POST", e.url+"/api/v1/auth/login", "", loginBody(login, password)); resp.StatusCode != 200 {
		t.Fatalf("login as %s: %d %+v", login, resp.StatusCode, env)
	}
	return api{t: t, c: c, base: e.url + "/api/v1"}
}

func TestReferences(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	ctx := context.Background()

	var rt, inf, form idOnly
	a.ok("POST", "/references/doc-types/", map[string]any{"code": "RT", "name": map[string]string{"uz": "Rais topshirig'i", "ru": "Поручение председателя"}, "sortOrder": 1}, &rt)
	a.ok("POST", "/references/doc-types/", map[string]any{"code": "IF", "name": name("Ichki faoliyat"), "sortOrder": 2, "numberTemplate": "IF/{YY}/{NNN}"}, &inf)
	a.ok("POST", "/references/task-forms/", map[string]any{"code": "AX", "name": name("Axborot")}, &form)

	a.fails("duplicate code in one list", "POST", "/references/doc-types/", map[string]any{"code": "RT", "name": name("x")}, 400, "ERR-VALIDATION")
	a.fails("no uzbek name", "POST", "/references/doc-types/", map[string]any{"code": "ZZ", "name": map[string]string{"ru": "x"}}, 400, "ERR-VALIDATION")
	a.fails("unknown language", "POST", "/references/doc-types/", map[string]any{"code": "ZZ", "name": map[string]string{"uz": "x", "en": "x"}}, 400, "ERR-VALIDATION")
	a.fails("bad code", "POST", "/references/doc-types/", map[string]any{"code": "R T", "name": name("x")}, 400, "ERR-VALIDATION")
	a.fails("template on a non-document list", "POST", "/references/task-forms/", map[string]any{"code": "ZZ", "name": name("x"), "numberTemplate": "{NNNN}"}, 400, "ERR-VALIDATION")
	a.fails("broken template", "POST", "/references/doc-types/", map[string]any{"code": "ZZ", "name": name("x"), "numberTemplate": "{DOC}"}, 400, "ERR-VALIDATION")
	a.fails("unknown list", "GET", "/references/colours/", nil, 404, "ERR-NOT-FOUND")
	a.fails("code change", "PATCH", fmt.Sprintf("/references/doc-types/%d", rt.ID), map[string]any{"code": "XX"}, 400, "ERR-VALIDATION")
	a.fails("id from another list", "PATCH", fmt.Sprintf("/references/task-forms/%d", rt.ID), map[string]any{"sortOrder": 5}, 404, "ERR-NOT-FOUND")
	// The same code is fine in a different list.
	a.ok("POST", "/references/task-types/", map[string]any{"code": "RT", "name": name("x")}, nil)

	// Label follows the request language and falls back to Uzbek.
	_, env := call(t, a.c, "GET", a.base+"/references/doc-types/", "ru", nil)
	var list []struct {
		Code, Label string
		Active      bool
	}
	json.Unmarshal(env.Data, &list)
	if len(list) != 2 || list[0].Label != "Поручение председателя" || list[1].Label != "Ichki faoliyat" {
		t.Fatalf("list in Russian: %+v", list)
	}

	// A value in use cannot be deleted, only made inactive; then pickers stop offering it
	// while the task keeps it (BR-004).
	var giver int64
	e.pool.QueryRow(ctx, `select id from employee limit 1`).Scan(&giver)
	var typ int64
	e.pool.QueryRow(ctx, `select id from reference_item where kind = 'TASK_TYPE'`).Scan(&typ)
	if _, err := e.pool.Exec(ctx,
		`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date)
		 values ('RT-1', $1, $2, $3, 'x', $4, 'EQUAL', 'ONCE', '2030-01-01')`, rt.ID, typ, form.ID, giver); err != nil {
		t.Fatal(err)
	}
	a.fails("delete a used value", "DELETE", fmt.Sprintf("/references/doc-types/%d", rt.ID), nil, 409, "ERR-CONFLICT")
	a.ok("PATCH", fmt.Sprintf("/references/doc-types/%d", rt.ID), map[string]any{"active": false}, nil)
	a.ok("GET", "/references/doc-types/", nil, &list)
	if len(list) != 1 || list[0].Code != "IF" {
		t.Fatalf("picker after deactivation: %+v", list)
	}
	a.ok("GET", "/references/doc-types/?all=true", nil, &list)
	if len(list) != 2 {
		t.Fatalf("administration list: %+v", list)
	}
	var still int
	e.pool.QueryRow(ctx, `select count(*) from task t join reference_item r on r.id = t.doc_type_id where r.code = 'RT'`).Scan(&still)
	if still != 1 {
		t.Fatal("the task lost its document type")
	}
	// An unused value can be deleted.
	a.ok("DELETE", fmt.Sprintf("/references/doc-types/%d", inf.ID), nil, nil)

	// Clearing a number template override.
	var withTpl struct{ NumberTemplate *string }
	a.ok("PATCH", fmt.Sprintf("/references/doc-types/%d", rt.ID), map[string]any{"numberTemplate": "{DOC}.{NNNN}"}, &withTpl)
	if withTpl.NumberTemplate == nil || *withTpl.NumberTemplate != "{DOC}.{NNNN}" {
		t.Fatalf("template not saved: %+v", withTpl)
	}
	var cleared struct{ NumberTemplate *string } // a fresh value: the field is omitted when empty
	a.ok("PATCH", fmt.Sprintf("/references/doc-types/%d", rt.ID), map[string]any{"numberTemplate": ""}, &cleared)
	if cleared.NumberTemplate != nil {
		t.Fatalf("template not cleared: %v", *cleared.NumberTemplate)
	}
}

func TestOnlyAdministratorsChangeAdministrationData(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)

	pw := "executor-" + randomHex(6)
	var ex idOnly
	a.ok("POST", "/employees", map[string]any{"fullName": "Karimov A.", "login": "karimov.a", "password": pw}, &ex)
	a.ok("POST", fmt.Sprintf("/employees/%d/roles", ex.ID), map[string]any{"role": "EXECUTOR"}, nil)
	x := signInAs(t, e, "karimov.a", pw)

	// An executor reads the lists the task form needs...
	x.ok("GET", "/references/doc-types/", nil, nil)
	x.ok("GET", "/custom-fields/", nil, nil)
	x.ok("GET", "/task-form", nil, nil)
	// ...but changes nothing and does not see staff or structure (section 2.9).
	for _, c := range []struct{ method, path string }{
		{"POST", "/references/doc-types/"}, {"POST", "/custom-fields/"}, {"GET", "/settings/"},
		{"PUT", "/settings/task.max_executors"}, {"GET", "/employees"}, {"GET", "/organizations"},
		{"GET", "/positions"}, {"POST", "/employees"}, {"POST", "/org-units"},
		{"POST", fmt.Sprintf("/employees/%d/roles", ex.ID)}, {"POST", fmt.Sprintf("/employees/%d/password", ex.ID)},
		{"GET", "/admin/auth-providers/"},
	} {
		x.fails("executor "+c.method+" "+c.path, c.method, c.path, map[string]any{}, 403, "AUTH-FORBIDDEN")
	}
	// The "all=true" switch is for administrators; for others it is ignored, not an error.
	a.ok("POST", "/references/doc-types/", map[string]any{"code": "OLD", "name": name("Eski"), "active": false}, nil)
	var seen []idOnly
	x.ok("GET", "/references/doc-types/?all=true", nil, &seen)
	if len(seen) != 0 {
		t.Fatalf("an executor saw inactive values: %+v", seen)
	}
	// Branding is public: the login page needs it before anyone signs in.
	anon := api{t: t, c: client(t), base: e.url + "/api/v1"}
	var b struct{ SystemName string }
	_, env := call(t, anon.c, "GET", anon.base+"/public/branding", "ru", nil)
	json.Unmarshal(env.Data, &b)
	if b.SystemName != "ЭДО Поручения" {
		t.Fatalf("branding: %+v", b)
	}
	anon.fails("anonymous reads references", "GET", "/references/doc-types/", nil, 401, "AUTH-NO-SESSION")
}

func TestSettings(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	set := func(key string, v any) (int, envelope) {
		return a.do("PUT", "/settings/"+key, map[string]any{"value": v})
	}

	good := map[string]any{
		"task.number_template": "{DOC}/{YY}-{NNNNN}", "task.max_executors": 30, "reminder.time": "08:30",
		"reminder.late_interval_days": 2, "file.max_size_mb": 100, "file.allowed_types": []string{"pdf", "docx"},
		"branding.system_name": map[string]string{"uz": "Topshiriqlar nazorati"}, "telegram.enabled": true,
		"telegram.detail_level": "FULL", "app.timezone": "Asia/Samarkand",
	}
	for k, v := range good {
		if status, env := set(k, v); status != 200 {
			t.Errorf("%s = %v refused: %d %s", k, v, status, env.Reason)
		}
	}
	bad := map[string]any{
		"task.number_template": "{DOC}", "task.max_executors": 0, "reminder.time": "25:00",
		"reminder.late_interval_days": "often", "file.max_size_mb": 99999, "file.allowed_types": []string{".PDF"},
		"branding.system_name": map[string]string{"ru": "без узбекского"}, "telegram.enabled": "yes",
		"telegram.detail_level": "EVERYTHING", "app.timezone": "Mars/Olympus",
	}
	for k, v := range bad {
		// Each refusal is a message the administrator reads in their language (SET-...).
		if status, env := set(k, v); status != 400 || !strings.HasPrefix(env.Code, "SET-") || strings.HasPrefix(env.Reason, "SET-") {
			t.Errorf("%s = %v accepted: %d %s", k, v, status, env.Code)
		}
	}
	if status, _ := set("database.password", "x"); status != 404 {
		t.Errorf("unknown key: %d", status)
	}

	var all map[string]json.RawMessage
	a.ok("GET", "/settings/", nil, &all)
	if string(all["task.max_executors"]) != "30" || string(all["reminder.time"]) != `"08:30"` {
		t.Fatalf("stored settings: %s", all)
	}
	// The database's idea of "today" follows the time zone setting.
	var tz string
	e.pool.QueryRow(context.Background(), `select value #>> '{}' from system_setting where key = 'app.timezone'`).Scan(&tz)
	if tz != "Asia/Samarkand" {
		t.Fatalf("time zone: %s", tz)
	}

	var prev struct{ Examples []string }
	a.ok("POST", "/settings/number-template/preview", map[string]any{"template": "{DOC}-{YYYY}-{NNNN}", "docCode": "IF"}, &prev)
	year := time.Now().Year()
	if len(prev.Examples) != 2 || prev.Examples[0] != fmt.Sprintf("IF-%d-0001", year) || prev.Examples[1] != fmt.Sprintf("IF-%d-0142", year) {
		t.Fatalf("preview: %+v", prev)
	}
	a.fails("preview of a broken template", "POST", "/settings/number-template/preview", map[string]any{"template": "{X}"}, 400, "ERR-VALIDATION")
}

func TestNumbersAreUniqueUnderLoad(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	ctx := context.Background()
	var rt, typ, form idOnly
	a.ok("POST", "/references/doc-types/", map[string]any{"code": "RT", "name": name("Rais topshirig'i")}, &rt)
	a.ok("POST", "/references/task-types/", map[string]any{"code": "IT", "name": name("IT")}, &typ)
	a.ok("POST", "/references/task-forms/", map[string]any{"code": "AX", "name": name("Axborot")}, &form)
	var giver int64
	e.pool.QueryRow(ctx, `select id from employee limit 1`).Scan(&giver)

	day := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	// A number entered by hand earlier must be skipped, not issued twice.
	if _, err := e.pool.Exec(ctx,
		`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date)
		 values ('RT-2026-0003', $1, $2, $3, 'x', $4, 'EQUAL', 'ONCE', '2030-01-01')`, rt.ID, typ.ID, form.ID, giver); err != nil {
		t.Fatal(err)
	}

	// send issues a number and creates the task in one transaction, as the real send will.
	send := func(fail bool) (string, error) {
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			return "", err
		}
		defer tx.Rollback(ctx)
		tpl, code, err := numbering.ForDocType(ctx, tx, rt.ID)
		if err != nil {
			return "", err
		}
		number, err := tpl.Issue(ctx, tx, code, day)
		if err != nil {
			return "", err
		}
		if fail {
			return number, nil // rolled back: the number must be reused
		}
		if _, err := tx.Exec(ctx,
			`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date)
			 values ($1, $2, $3, $4, 'x', $5, 'EQUAL', 'ONCE', '2030-01-01')`, number, rt.ID, typ.ID, form.ID, giver); err != nil {
			return "", err
		}
		return number, tx.Commit(ctx)
	}

	const workers, each = 8, 10
	var mu sync.Mutex
	seen := map[string]bool{}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				n, err := send(i%4 == 3) // every fourth send fails after taking a number
				if err != nil {
					t.Error(err)
					return
				}
				if i%4 == 3 {
					continue
				}
				mu.Lock()
				if seen[n] {
					t.Errorf("number %s issued twice", n)
				}
				seen[n] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	// 8 workers × (10 − 2 failed) = 64 committed; with RT-2026-0003 taken by hand the
	// numbers run 0001…0065 without a gap, although a quarter of the sends rolled back.
	committed := workers * (each - each/4)
	if len(seen) != committed {
		t.Fatalf("%d distinct numbers, want %d", len(seen), committed)
	}
	for i := 1; i <= committed+1; i++ {
		n := fmt.Sprintf("RT-2026-%04d", i)
		if i == 3 {
			if seen[n] {
				t.Errorf("%s was entered by hand and issued again", n)
			}
			continue
		}
		if !seen[n] {
			t.Errorf("gap: %s was never issued", n)
		}
	}

	// A document type's own template takes over, with its own counter.
	a.ok("PATCH", fmt.Sprintf("/references/doc-types/%d", rt.ID), map[string]any{"numberTemplate": "R-{NN}"}, nil)
	if n, err := send(false); err != nil || n != "R-01" {
		t.Fatalf("number from the document type's template: %q %v", n, err)
	}
	// The installation template applies when the type has none.
	a.ok("PATCH", fmt.Sprintf("/references/doc-types/%d", rt.ID), map[string]any{"numberTemplate": ""}, nil)
	a.ok("PUT", "/settings/task.number_template", map[string]any{"value": "{YYYY}/{DOC}/{NNN}"}, nil)
	if n, err := send(false); err != nil || n != "2026/RT/001" {
		t.Fatalf("number from the installation template: %q %v", n, err)
	}
}

func TestCustomFields(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	ctx := context.Background()
	opt := func(code string, active bool) map[string]any {
		return map[string]any{"code": code, "label": name(code), "active": active}
	}

	var prio, note idOnly
	a.ok("POST", "/custom-fields/", map[string]any{"code": "priority", "label": name("Muhimlik"), "type": "SELECT",
		"options": []any{opt("high", true), opt("low", true)}, "required": true, "filterable": true}, &prio)
	a.ok("POST", "/custom-fields/", map[string]any{"code": "note", "label": name("Izoh"), "type": "TEXT"}, &note)

	a.fails("duplicate code", "POST", "/custom-fields/", map[string]any{"code": "note", "label": name("x"), "type": "TEXT"}, 400, "ERR-VALIDATION")
	a.fails("bad code", "POST", "/custom-fields/", map[string]any{"code": "Note 2", "label": name("x"), "type": "TEXT"}, 400, "ERR-VALIDATION")
	a.fails("unknown type", "POST", "/custom-fields/", map[string]any{"code": "x1", "label": name("x"), "type": "FILE"}, 400, "ERR-VALIDATION")
	a.fails("select without options", "POST", "/custom-fields/", map[string]any{"code": "x2", "label": name("x"), "type": "SELECT"}, 400, "ERR-VALIDATION")
	a.fails("options on a text field", "POST", "/custom-fields/", map[string]any{"code": "x3", "label": name("x"), "type": "TEXT", "options": []any{opt("a", true)}}, 400, "ERR-VALIDATION")
	a.fails("repeated option", "POST", "/custom-fields/", map[string]any{"code": "x4", "label": name("x"), "type": "SELECT", "options": []any{opt("a", true), opt("a", true)}}, 400, "ERR-VALIDATION")
	a.fails("type change", "PATCH", fmt.Sprintf("/custom-fields/%d", prio.ID), map[string]any{"type": "TEXT"}, 400, "ERR-VALIDATION")
	a.fails("option removed", "PATCH", fmt.Sprintf("/custom-fields/%d", prio.ID), map[string]any{"options": []any{opt("high", true)}}, 400, "ERR-VALIDATION")

	// Options can be added and retired.
	var f struct {
		Options []struct {
			Code   string
			Active bool
		}
		Required, Filterable bool
	}
	a.ok("PATCH", fmt.Sprintf("/custom-fields/%d", prio.ID), map[string]any{
		"options": []any{opt("high", true), opt("low", false), opt("urgent", true)}}, &f)
	if len(f.Options) != 3 || f.Options[1].Active || !f.Required || !f.Filterable {
		t.Fatalf("after option update: %+v", f)
	}

	// The task form gets references and active custom fields together.
	var form struct {
		DocTypes     []idOnly
		CustomFields []struct{ Code string }
	}
	a.ok("PATCH", fmt.Sprintf("/custom-fields/%d", note.ID), map[string]any{"active": false}, nil)
	a.ok("GET", "/task-form", nil, &form)
	if len(form.CustomFields) != 1 || form.CustomFields[0].Code != "priority" || form.DocTypes == nil {
		t.Fatalf("task form: %+v", form)
	}

	// A field some task has a value for cannot be deleted.
	var doc, typ, frm, giver int64
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('DOC_TYPE', 'RT', '{"uz": "x"}') returning id`).Scan(&doc)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_TYPE', 'IT', '{"uz": "x"}') returning id`).Scan(&typ)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_FORM', 'AX', '{"uz": "x"}') returning id`).Scan(&frm)
	e.pool.QueryRow(ctx, `select id from employee limit 1`).Scan(&giver)
	if _, err := e.pool.Exec(ctx,
		`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date, custom)
		 values ('RT-1', $1, $2, $3, 'x', $4, 'EQUAL', 'ONCE', '2030-01-01', '{"priority": "high"}')`, doc, typ, frm, giver); err != nil {
		t.Fatal(err)
	}
	a.fails("delete a field with values", "DELETE", fmt.Sprintf("/custom-fields/%d", prio.ID), nil, 409, "ERR-CONFLICT")
	a.ok("DELETE", fmt.Sprintf("/custom-fields/%d", note.ID), nil, nil)
	a.fails("delete twice", "DELETE", fmt.Sprintf("/custom-fields/%d", note.ID), nil, 404, "ERR-NOT-FOUND")
}

// structure builds: Qo'mita with  Rais ─┬─ Deputy A ─── Dept A ─── Section A1
//
//	└─ Deputy B ─── Dept B
type structure struct {
	org, orgType, unitType                    int64
	rais, depA, depB, deptA, deptB, sectionA1 int64
	headPos, specPos                          int64
}

func buildStructure(t *testing.T, a api) structure {
	t.Helper()
	var s structure
	mk := func(path string, body map[string]any) int64 {
		var out idOnly
		a.ok("POST", path, body, &out)
		return out.ID
	}
	s.orgType = mk("/references/org-types/", map[string]any{"code": "GOV", "name": name("Davlat organi")})
	s.unitType = mk("/references/unit-types/", map[string]any{"code": "DEPT", "name": name("Bo'lim")})
	s.org = mk("/organizations", map[string]any{"code": "QOMITA", "name": name("Qo'mita"), "typeId": s.orgType})
	s.headPos = mk("/positions", map[string]any{"code": "HEAD", "name": name("Boshliq"), "category": "HEAD", "rank": 1, "defaultRole": "HEAD"})
	s.specPos = mk("/positions", map[string]any{"code": "SPEC", "name": name("Mutaxassis"), "category": "SPECIALIST", "rank": 5, "defaultRole": "EXECUTOR"})
	unit := func(label string, parent int64) int64 {
		body := map[string]any{"organizationId": s.org, "name": name(label), "typeId": s.unitType, "headPositionId": s.headPos}
		if parent != 0 {
			body["parentId"] = parent
		}
		return mk("/org-units", body)
	}
	s.rais = unit("Rais", 0)
	s.depA = unit("Rais o'rinbosari A", s.rais)
	s.depB = unit("Rais o'rinbosari B", s.rais)
	s.deptA = unit("Boshqarma A", s.depA)
	s.deptB = unit("Boshqarma B", s.depB)
	s.sectionA1 = unit("Bo'lim A1", s.deptA)
	return s
}

// closure returns the closure table as "ancestor>descendant:depth" strings for unit ids
// mapped to short names.
func closureOf(t *testing.T, e *env, names map[int64]string) map[string]bool {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `select ancestor_id, descendant_id, depth from org_unit_closure`)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	var anc, desc int64
	var depth int
	pgx.ForEachRow(rows, []any{&anc, &desc, &depth}, func() error {
		out[fmt.Sprintf("%s>%s:%d", names[anc], names[desc], depth)] = true
		return nil
	})
	return out
}

func TestUnitTree(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	names := map[int64]string{s.rais: "R", s.depA: "A", s.depB: "B", s.deptA: "dA", s.deptB: "dB", s.sectionA1: "A1"}

	want := func(pairs ...string) map[string]bool {
		m := map[string]bool{}
		for _, p := range pairs {
			m[p] = true
		}
		return m
	}
	same := func(when string, got, want map[string]bool) {
		t.Helper()
		for k := range want {
			if !got[k] {
				t.Errorf("%s: closure lacks %s", when, k)
			}
		}
		for k := range got {
			if !want[k] {
				t.Errorf("%s: closure has stale %s", when, k)
			}
		}
	}
	self := []string{"R>R:0", "A>A:0", "B>B:0", "dA>dA:0", "dB>dB:0", "A1>A1:0"}
	same("after creation", closureOf(t, e, names), want(append(self,
		"R>A:1", "R>B:1", "R>dA:2", "R>dB:2", "R>A1:3", "A>dA:1", "A>A1:2", "B>dB:1", "dA>A1:1")...))

	var units []struct {
		ID    int64
		Depth int
		Label string
	}
	a.ok("GET", fmt.Sprintf("/org-units?organizationId=%d", s.org), nil, &units)
	if len(units) != 6 || units[0].ID != s.rais || units[0].Depth != 0 || units[5].ID != s.sectionA1 || units[5].Depth != 3 {
		t.Fatalf("unit list: %+v", units)
	}

	// A unit cannot go under itself or its own descendant.
	a.fails("move under itself", "POST", fmt.Sprintf("/org-units/%d/move", s.depA), map[string]any{"parentId": s.depA}, 400, "MSG-15")
	a.fails("move under own descendant", "POST", fmt.Sprintf("/org-units/%d/move", s.depA), map[string]any{"parentId": s.sectionA1}, 400, "MSG-15")
	same("after refused moves", closureOf(t, e, names), want(append(self,
		"R>A:1", "R>B:1", "R>dA:2", "R>dB:2", "R>A1:3", "A>dA:1", "A>A1:2", "B>dB:1", "dA>A1:1")...))

	// Move Dept A (with Section A1) from Deputy A to Deputy B.
	a.ok("POST", fmt.Sprintf("/org-units/%d/move", s.deptA), map[string]any{"parentId": s.depB}, nil)
	same("after move", closureOf(t, e, names), want(append(self,
		"R>A:1", "R>B:1", "R>dA:2", "R>dB:2", "R>A1:3", "B>dA:1", "B>A1:2", "B>dB:1", "dA>A1:1")...))

	// Move it to the top of the organisation.
	a.ok("POST", fmt.Sprintf("/org-units/%d/move", s.deptA), map[string]any{"parentId": nil}, nil)
	same("after move to top", closureOf(t, e, names), want(append(self,
		"R>A:1", "R>B:1", "R>dB:2", "B>dB:1", "dA>A1:1")...))

	// A unit with active sub-units or staff cannot be made inactive (BR-080).
	a.fails("deactivate a unit with sub-units", "PATCH", fmt.Sprintf("/org-units/%d", s.deptA), map[string]any{"active": false}, 409, "MSG-14")
	var emp idOnly
	a.ok("POST", "/employees", map[string]any{"fullName": "Saidov O.", "login": "saidov.o"}, &emp)
	a.ok("POST", fmt.Sprintf("/employees/%d/employments", emp.ID), map[string]any{"unitId": s.sectionA1, "positionId": s.specPos}, nil)
	a.fails("deactivate a unit with staff", "PATCH", fmt.Sprintf("/org-units/%d", s.sectionA1), map[string]any{"active": false}, 409, "MSG-14")
	a.ok("PATCH", fmt.Sprintf("/org-units/%d", s.depA), map[string]any{"active": false, "staffCount": 4}, nil)
	a.fails("new unit under an inactive parent", "POST", "/org-units",
		map[string]any{"organizationId": s.org, "name": name("x"), "typeId": s.unitType, "parentId": s.depA}, 400, "ERR-VALIDATION")

	// Organisations: one main organisation; a subordinate one needs a curator unit of the main one.
	a.fails("second main organisation", "POST", "/organizations", map[string]any{"code": "X", "name": name("x"), "typeId": s.orgType}, 400, "ERR-VALIDATION")
	a.fails("subordinate without curator", "POST", "/organizations", map[string]any{"code": "KAD", "name": name("Kadastr"), "typeId": s.orgType, "parentId": s.org}, 400, "ERR-VALIDATION")
	var kad idOnly
	a.ok("POST", "/organizations", map[string]any{"code": "KAD", "name": name("Kadastr agentligi"), "typeId": s.orgType,
		"parentId": s.org, "curatorUnitId": s.depB, "inStaff": false}, &kad)
	a.fails("deactivate the main organisation", "PATCH", fmt.Sprintf("/organizations/%d", s.org), map[string]any{"active": false}, 400, "ERR-VALIDATION")
	a.fails("unit parent from another organisation", "POST", "/org-units",
		map[string]any{"organizationId": kad.ID, "name": name("x"), "typeId": s.unitType, "parentId": s.rais}, 400, "ERR-VALIDATION")
}

func TestEmployeesWorkplacesAndRoles(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	ctx := context.Background()

	type detail struct {
		ID          int64
		Status      string
		HasPassword bool
		UnitID      *int64
		Employments []struct {
			ID        int64
			UnitID    int64
			StartDate string
			EndDate   *string
			IsPrimary bool
		}
		Roles []struct {
			ID          int64
			Role        string
			ScopeUnitID *int64
		}
	}
	const pinfl = "31234567890123"
	var k detail
	a.ok("POST", "/employees", map[string]any{"fullName": " Karimov Alisher ", "login": "karimov.a", "pinfl": pinfl, "email": "Karimov@example.uz"}, &k)
	if k.HasPassword || k.Status != "ACTIVE" {
		t.Fatalf("new employee: %+v", k)
	}
	a.fails("login taken (other case)", "POST", "/employees", map[string]any{"fullName": "x", "login": "KARIMOV.A"}, 400, "MSG-17")
	a.fails("pinfl taken", "POST", "/employees", map[string]any{"fullName": "x", "login": "other1", "pinfl": pinfl}, 400, "ERR-VALIDATION")
	a.fails("email taken (other case)", "POST", "/employees", map[string]any{"fullName": "x", "login": "other2", "email": "karimov@EXAMPLE.uz"}, 400, "MSG-17")
	a.fails("bad pinfl", "POST", "/employees", map[string]any{"fullName": "x", "login": "other3", "pinfl": "123"}, 400, "ERR-VALIDATION")
	a.fails("short password", "POST", "/employees", map[string]any{"fullName": "x", "login": "other4", "password": "short"}, 400, "ERR-VALIDATION")
	a.fails("login change", "PATCH", fmt.Sprintf("/employees/%d", k.ID), map[string]any{"login": "new"}, 400, "ERR-VALIDATION")
	a.fails("unknown employee", "GET", "/employees/999999", nil, 404, "ERR-NOT-FOUND")

	// Appointment suggests the position's role; the administrator decides (BR-087).
	var appointed struct {
		Employee      detail
		SuggestedRole *string
	}
	path := fmt.Sprintf("/employees/%d/employments", k.ID)
	a.ok("POST", path, map[string]any{"unitId": s.sectionA1, "positionId": s.specPos, "startDate": "2026-01-10"}, &appointed)
	if appointed.SuggestedRole == nil || *appointed.SuggestedRole != "EXECUTOR" || *appointed.Employee.UnitID != s.sectionA1 {
		t.Fatalf("appointment: %+v", appointed)
	}
	// Transfer: the old primary workplace is closed the day before and kept in the history (BR-083).
	a.fails("transfer dated before the current workplace", "POST", path, map[string]any{"unitId": s.deptB, "positionId": s.specPos, "startDate": "2026-01-10"}, 400, "ERR-VALIDATION")
	a.ok("POST", path, map[string]any{"unitId": s.deptB, "positionId": s.specPos, "startDate": "2026-03-01"}, &appointed)
	w := appointed.Employee.Employments
	if len(w) != 2 || w[0].UnitID != s.deptB || w[0].EndDate != nil || w[1].UnitID != s.sectionA1 || w[1].EndDate == nil || *w[1].EndDate != "2026-02-28" {
		t.Fatalf("after transfer: %+v", w)
	}
	// A second, non-primary workplace does not close the primary one.
	a.ok("POST", path, map[string]any{"unitId": s.deptA, "positionId": s.specPos, "startDate": "2026-03-05", "isPrimary": false}, &appointed)
	if len(appointed.Employee.Employments) != 3 || *appointed.Employee.UnitID != s.deptB {
		t.Fatalf("after second workplace: %+v", appointed.Employee)
	}

	// The executor picker: by unit, and by unit with everything below it (BR-013).
	var people []idOnly
	a.ok("GET", fmt.Sprintf("/org-units/%d/employees", s.depA), nil, &people)
	if len(people) != 0 {
		t.Fatalf("Deputy A itself has no staff: %+v", people)
	}
	a.ok("GET", fmt.Sprintf("/org-units/%d/employees?recursive=true", s.depA), nil, &people)
	if len(people) != 1 || people[0].ID != k.ID {
		t.Fatalf("Deputy A's vertical: %+v", people)
	}
	// List filters and search; "%" in the search is a literal, not a wildcard.
	for query, wantCount := range map[string]int{"?q=karim": 1, "?q=%25": 0, "?q=" + pinfl: 1,
		fmt.Sprintf("?unitId=%d", s.depB): 1, fmt.Sprintf("?unitId=%d", s.sectionA1): 0, "?status=LEFT": 0} {
		status, env := a.do("GET", "/employees"+query, nil)
		var got []idOnly
		json.Unmarshal(env.Data, &got)
		if status != 200 || len(got) != wantCount {
			t.Errorf("employees%s: %d rows (status %d), want %d", query, len(got), status, wantCount)
		}
	}

	// Roles.
	roles := fmt.Sprintf("/employees/%d/roles", k.ID)
	a.fails("unknown role", "POST", roles, map[string]any{"role": "BOSS"}, 400, "ERR-VALIDATION")
	a.fails("executor with a scope", "POST", roles, map[string]any{"role": "EXECUTOR", "scopeUnitId": s.depA}, 400, "ERR-VALIDATION")
	a.fails("scope that does not exist", "POST", roles, map[string]any{"role": "HEAD", "scopeUnitId": 999999}, 400, "ERR-VALIDATION")
	a.fails("validTo before validFrom", "POST", roles, map[string]any{"role": "HEAD", "validFrom": "2026-05-01", "validTo": "2026-04-01"}, 400, "ERR-VALIDATION")
	a.ok("POST", roles, map[string]any{"role": "HEAD", "scopeUnitId": s.depB}, &k)
	a.fails("same role and scope twice", "POST", roles, map[string]any{"role": "HEAD", "scopeUnitId": s.depB}, 409, "ERR-CONFLICT")
	a.ok("POST", roles, map[string]any{"role": "EXECUTOR"}, &k)
	if len(k.Roles) != 2 {
		t.Fatalf("roles: %+v", k.Roles)
	}

	// Password: set by the administrator; the person can then sign in, and sees their roles.
	pw := "karimov-" + randomHex(6)
	a.ok("POST", fmt.Sprintf("/employees/%d/password", k.ID), map[string]any{"password": pw}, nil)
	x := signInAs(t, e, "karimov.a", pw)
	var me auth.Principal
	x.ok("GET", "/me", nil, &me)
	if len(me.Roles) != 2 || me.Roles[1].Role != "HEAD" || *me.Roles[1].ScopeUnitID != s.depB {
		t.Fatalf("/me: %+v", me.Roles)
	}
	// A head reads staff and structure; changes nothing.
	x.ok("GET", "/employees", nil, nil)
	x.fails("head creates an employee", "POST", "/employees", map[string]any{}, 403, "AUTH-FORBIDDEN")
	// A new password ends existing sessions.
	a.ok("POST", fmt.Sprintf("/employees/%d/password", k.ID), map[string]any{"password": pw + "x"}, nil)
	x.fails("session after password reset", "GET", "/me", nil, 401, "AUTH-NO-SESSION")

	// The last administrator cannot lose the role or be dismissed (BR-088).
	var adminID, adminRole int64
	e.pool.QueryRow(ctx, `select employee_id, id from role_assignment where role = 'ADMIN'`).Scan(&adminID, &adminRole)
	a.fails("remove the last admin role", "DELETE", fmt.Sprintf("/role-assignments/%d", adminRole), nil, 409, "MSG-18")
	a.fails("dismiss the last admin", "POST", fmt.Sprintf("/employees/%d/dismiss", adminID), nil, 409, "MSG-18")
	// With a second administrator it becomes possible.
	a.ok("POST", roles, map[string]any{"role": "ADMIN"}, nil)
	a.ok("DELETE", fmt.Sprintf("/role-assignments/%d", adminRole), nil, nil)
	a.fails("former admin acts", "GET", "/settings/", nil, 403, "AUTH-FORBIDDEN")
}

func TestDismissal(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	ctx := context.Background()

	pw := "karimov-" + randomHex(6)
	var k idOnly
	a.ok("POST", "/employees", map[string]any{"fullName": "Karimov A.", "login": "karimov.a", "password": pw}, &k)
	a.ok("POST", fmt.Sprintf("/employees/%d/employments", k.ID), map[string]any{"unitId": s.deptA, "positionId": s.specPos}, nil)
	a.ok("POST", fmt.Sprintf("/employees/%d/roles", k.ID), map[string]any{"role": "EXECUTOR"}, nil)
	x := signInAs(t, e, "karimov.a", pw)

	// Three tasks: one open where he is executor, one where he is already released, one completed.
	var doc, typ, frm, giver int64
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('DOC_TYPE', 'RT', '{"uz": "x"}') returning id`).Scan(&doc)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_TYPE', 'IT', '{"uz": "x"}') returning id`).Scan(&typ)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_FORM', 'AX', '{"uz": "x"}') returning id`).Scan(&frm)
	e.pool.QueryRow(ctx, `select employee_id from role_assignment where role = 'ADMIN'`).Scan(&giver)
	task := func(number, exStatus string, completed bool) (id int64) {
		if err := e.pool.QueryRow(ctx,
			`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date, completed_at)
			 values ($1, $2, $3, $4, 'x', $5, 'EQUAL', 'ONCE', '2030-01-01', case when $6 then now() end) returning id`,
			number, doc, typ, frm, giver, completed).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `insert into task_executor (task_id, employee_id, role, status) values ($1, $2, 'EQUAL', $3)`, id, k.ID, exStatus); err != nil {
			t.Fatal(err)
		}
		return
	}
	open := task("RT-1", "IN_PROGRESS", false)
	released := task("RT-2", "RELEASED", false)
	done := task("RT-3", "RELEASED", true)

	var res struct{ TasksToReassign, SessionsEnded int64 }
	a.ok("POST", fmt.Sprintf("/employees/%d/dismiss", k.ID), nil, &res)
	if res.TasksToReassign != 1 || res.SessionsEnded != 1 {
		t.Fatalf("dismissal result: %+v", res)
	}
	flag := func(id int64) (f bool) {
		e.pool.QueryRow(ctx, `select needs_reassign from task where id = $1`, id).Scan(&f)
		return
	}
	if !flag(open) || flag(released) || flag(done) {
		t.Fatalf("reassign flags: open=%v released=%v done=%v", flag(open), flag(released), flag(done))
	}
	// He is out at once and cannot come back; his record and history stay (BR-085).
	x.fails("session after dismissal", "GET", "/me", nil, 401, "AUTH-NO-SESSION")
	if resp, _ := call(t, client(t), "POST", e.url+"/api/v1/auth/login", "", loginBody("karimov.a", pw)); resp.StatusCode != 401 {
		t.Fatalf("login after dismissal: %d", resp.StatusCode)
	}
	var d struct {
		Status      string
		Employments []struct{ EndDate *string }
	}
	a.ok("GET", fmt.Sprintf("/employees/%d", k.ID), nil, &d)
	if d.Status != "LEFT" || len(d.Employments) != 1 || d.Employments[0].EndDate == nil {
		t.Fatalf("after dismissal: %+v", d)
	}
	// He is no longer offered as an executor, and nothing more can be given to him.
	var people []idOnly
	a.ok("GET", fmt.Sprintf("/org-units/%d/employees?recursive=true", s.rais), nil, &people)
	if len(people) != 0 {
		t.Fatalf("picker still offers him: %+v", people)
	}
	a.fails("dismiss twice", "POST", fmt.Sprintf("/employees/%d/dismiss", k.ID), nil, 409, "ERR-CONFLICT")
	a.fails("role for someone who left", "POST", fmt.Sprintf("/employees/%d/roles", k.ID), map[string]any{"role": "GIVER"}, 409, "ERR-CONFLICT")
	a.fails("workplace for someone who left", "POST", fmt.Sprintf("/employees/%d/employments", k.ID), map[string]any{"unitId": s.deptA, "positionId": s.specPos}, 409, "ERR-CONFLICT")

	// Every administration change above is in the audit log.
	var n int
	e.pool.QueryRow(ctx, `select count(*) from audit_log where action = 'ORG_CHANGED' and details ->> 'op' = 'dismissed'`).Scan(&n)
	if n != 1 || !strings.Contains(auditActions(t, e), "REFERENCE_CHANGED") {
		t.Fatalf("audit: %d dismissals logged; actions: %s", n, auditActions(t, e))
	}
}

func TestLinkingAnAccountByHand(t *testing.T) {
	e := setup(t, withSSO)
	a := asAdmin(t, e)
	sso := newFakeUrban(t)
	p := createProvider(t, e, a.c, "urban", "CUSTOM", sso.config(map[string]any{"auto_link": ""}))

	var k, other idOnly
	a.ok("POST", "/employees", map[string]any{"fullName": "Karimov A.", "login": "karimov.a"}, &k)
	a.ok("POST", "/employees", map[string]any{"fullName": "Other", "login": "other"}, &other)
	const subject = "31234567890123"

	var localID int64
	e.pool.QueryRow(context.Background(), `select id from auth_provider where code = 'local'`).Scan(&localID)
	link := fmt.Sprintf("/employees/%d/identities", k.ID)
	a.fails("link to the local provider", "POST", link, map[string]any{"providerId": localID, "externalSubject": subject}, 400, "ERR-VALIDATION")
	a.fails("empty subject", "POST", link, map[string]any{"providerId": p.ID, "externalSubject": " "}, 400, "ERR-VALIDATION")

	var d struct {
		Identities []struct {
			ID           int64
			ProviderCode string
		}
	}
	a.ok("POST", link, map[string]any{"providerId": p.ID, "externalSubject": subject}, &d)
	if len(d.Identities) != 1 || d.Identities[0].ProviderCode != "urban" {
		t.Fatalf("identities: %+v", d)
	}
	a.fails("same account for another employee", "POST", fmt.Sprintf("/employees/%d/identities", other.ID),
		map[string]any{"providerId": p.ID, "externalSubject": subject}, 409, "ERR-CONFLICT")

	// The linked person gets in through the SSO although auto-link is off.
	b := browser(t)
	get(t, b, e.url+"/api/v1/auth/login/urban")
	if to := location(t, get(t, b, e.url+"/api/v1/auth/callback/urban?code="+sso.signIn(subject))); to.String() != "/" {
		t.Fatalf("sign-in with a hand-linked account: %s", to)
	}
	// Unlinked: refused again.
	a.ok("DELETE", fmt.Sprintf("/identities/%d", d.Identities[0].ID), nil, nil)
	b2 := browser(t)
	get(t, b2, e.url+"/api/v1/auth/login/urban")
	if to := location(t, get(t, b2, e.url+"/api/v1/auth/callback/urban?code="+sso.signIn(subject))); to.String() != "/login?error=AUTH-NOT-REGISTERED" {
		t.Fatalf("sign-in after unlinking: %s", to)
	}
}
