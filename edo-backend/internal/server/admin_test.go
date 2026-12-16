package server_test

// References, settings, custom fields, numbering and organisation, through the HTTP API.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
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

// name gives a text in all three languages (units require them all).
func name(uz string) map[string]string { return map[string]string{"uz": uz, "uz-Cyrl": uz, "ru": uz} }

func asAdmin(t *testing.T, e *env) api {
	return api{t: t, c: adminClient(t, e), base: e.url + "/api/v1"}
}

// signInAs opens a session for an employee straight in the database. Only administrators
// sign in with a password now (the rest use urban.uz), so the people of a test have none;
// the password argument is ignored.
func signInAs(t *testing.T, e *env, login, _ string) api {
	t.Helper()
	ctx := context.Background()
	raw := make([]byte, 32)
	rand.Read(raw)
	token := hex.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	if _, err := e.pool.Exec(ctx,
		`insert into auth_session (employee_id, provider_id, token_hash, expires_at)
		 values ((select id from employee where lower(login) = lower($1)), (select id from auth_provider where code = 'local'), $2, now() + interval '1 hour')`,
		login, sum[:]); err != nil {
		t.Fatalf("session for %s: %v", login, err)
	}
	c := client(t)
	u, _ := url.Parse(e.url)
	c.Jar.SetCookies(u, []*http.Cookie{{Name: "edo_session", Value: token, Path: "/", Secure: true, HttpOnly: true}})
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
		 values ('RT-1', $1, $2, $3, $5, $4, 'EQUAL', 'ONCE', '2030-01-01')`, rt.ID, typ, form.ID, giver, e.vault.Seal(crypt.TaskText, "x")); err != nil {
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

	s := buildStructure(t, a)
	ex := addPerson(t, a, "Karimov A.", "EXECUTOR", s.deptA)
	x := signInAs(t, e, ex.Login, "")

	// An executor reads the lists the task form needs...
	x.ok("GET", "/references/doc-types/", nil, nil)
	x.ok("GET", "/custom-fields/", nil, nil)
	x.ok("GET", "/task-form", nil, nil)
	// ...but changes nothing and does not see staff or structure (section 2.9).
	for _, c := range []struct{ method, path string }{
		{"POST", "/references/doc-types/"}, {"POST", "/custom-fields/"}, {"GET", "/settings/"},
		{"PUT", "/settings/task.max_executors"}, {"GET", "/employees"}, {"GET", "/organizations"},
		{"POST", "/employees"}, {"POST", "/org-units"},
		{"PATCH", fmt.Sprintf("/employees/%d", ex.ID)}, {"POST", fmt.Sprintf("/employees/%d/password", ex.ID)},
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
		 values ('RT-3', $1, $2, $3, $5, $4, 'EQUAL', 'ONCE', '2030-01-01')`, rt.ID, typ.ID, form.ID, giver, e.vault.Seal(crypt.TaskText, "x")); err != nil {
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
			 values ($1, $2, $3, $4, $6, $5, 'EQUAL', 'ONCE', '2030-01-01')`, number, rt.ID, typ.ID, form.ID, giver, e.vault.Seal(crypt.TaskText, "x")); err != nil {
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

	// 8 workers × (10 − 2 failed) = 64 committed; with RT-3 taken by hand the
	// numbers run RT-1…RT-65 without a gap, although a quarter of the sends rolled back.
	committed := workers * (each - each/4)
	if len(seen) != committed {
		t.Fatalf("%d distinct numbers, want %d", len(seen), committed)
	}
	for i := 1; i <= committed+1; i++ {
		n := fmt.Sprintf("RT-%d", i)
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

	// Many old tasks entered with their own numbers: numbering steps over all of them.
	if _, err := e.pool.Exec(ctx,
		`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date)
		 select 'RT-' || g, $1, $2, $3, $5, $4, 'EQUAL', 'ONCE', '2030-01-01' from generate_series(66, 1565) g`,
		rt.ID, typ.ID, form.ID, giver, e.vault.Seal(crypt.TaskText, "x")); err != nil {
		t.Fatal(err)
	}
	if n, err := send(false); err != nil || n != "RT-1566" {
		t.Fatalf("number after 1500 old ones: %q %v", n, err)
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
		 values ('RT-1', $1, $2, $3, $5, $4, 'EQUAL', 'ONCE', '2030-01-01', $6)`, doc, typ, frm, giver,
		e.vault.Seal(crypt.TaskText, "x"), e.vault.Seal(crypt.TaskCustom, `{"priority": "high"}`)); err != nil {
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
	org                                       int64
	rais, depA, depB, deptA, deptB, sectionA1 int64
}

// buildStructure makes the two-level tree: blocks Rais, Deputy A and Deputy B, with the
// bo'lims Boshqarma A and Bo'lim A1 under Deputy A and Boshqarma B under Deputy B.
func buildStructure(t *testing.T, a api) structure {
	t.Helper()
	var s structure
	unit := func(label string, parent int64) int64 {
		body := map[string]any{"name": name(label)}
		if parent != 0 {
			body["parentId"] = parent
		} else {
			body["block"] = true
		}
		var out struct {
			ID             int64 `json:"id"`
			OrganizationID int64 `json:"organizationId"`
		}
		a.ok("POST", "/org-units", body, &out)
		s.org = out.OrganizationID
		return out.ID
	}
	s.rais = unit("Rais", 0)
	s.depA = unit("Rais o'rinbosari A", 0)
	s.depB = unit("Rais o'rinbosari B", 0)
	s.deptA = unit("Boshqarma A", s.depA)
	s.deptB = unit("Boshqarma B", s.depB)
	s.sectionA1 = unit("Bo'lim A1", s.depA)
	return s
}

var pinflSeq atomic.Int64

// newPINFL is a unique 14-digit PINFL for a test person.
func newPINFL() string { return fmt.Sprintf("3%013d", pinflSeq.Add(1)) }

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

// person is an employee as the administration endpoints return them.
type person struct {
	ID          int64
	Login       string
	Phone       *string
	PINFL       *string
	Status      string
	HasPassword bool
	UnitID      *int64
	BlockID     *int64
	Role        *string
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

// addPerson registers someone through the add form: name, phone, PINFL, role and unit.
func addPerson(t *testing.T, a api, fullName, role string, unit int64) person {
	t.Helper()
	var p person
	a.ok("POST", "/employees", map[string]any{"fullName": fullName, "phone": "90 123 45 67", "pinfl": newPINFL(),
		"role": role, "unitId": unit}, &p)
	return p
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
	same("after creation", closureOf(t, e, names), want(append(self, "A>dA:1", "A>A1:1", "B>dB:1")...))

	// One tree, no organisation to choose: blocks first, then bo'lims.
	var units []struct {
		ID     int64
		Depth  int
		TypeID int64
	}
	a.ok("GET", "/org-units", nil, &units)
	if len(units) != 6 || units[0].ID != s.rais || units[0].Depth != 0 || units[5].ID != s.sectionA1 || units[5].Depth != 1 {
		t.Fatalf("unit list: %+v", units)
	}
	if units[0].TypeID == units[5].TypeID {
		t.Errorf("a block and a bo'lim share the unit type %d", units[0].TypeID)
	}
	var orgs []struct{ ID int64 }
	a.ok("GET", "/organizations", nil, &orgs)
	if len(orgs) != 1 || orgs[0].ID != s.org {
		t.Fatalf("organisations: %+v", orgs)
	}

	// Two levels only.
	a.fails("bo'lim under a bo'lim", "POST", "/org-units", map[string]any{"name": name("x"), "parentId": s.deptA}, 400, "ERR-VALIDATION")

	// A bo'lim says which block (rais o'rinbosari) it is under; a block says it is one.
	a.fails("bo'lim without a block", "POST", "/org-units", map[string]any{"name": name("x")}, 400, "ERR-VALIDATION")
	a.fails("block with a parent", "POST", "/org-units", map[string]any{"name": name("x"), "block": true, "parentId": s.depA}, 400, "ERR-VALIDATION")
	// The name in all three languages, on create and on rename.
	for lang := range name("x") {
		n := name("x")
		delete(n, lang)
		a.fails("bo'lim without "+lang, "POST", "/org-units", map[string]any{"name": n, "parentId": s.depA}, 400, "ERR-VALIDATION")
		n[lang] = "  "
		a.fails("rename with a blank "+lang, "PATCH", fmt.Sprintf("/org-units/%d", s.deptA), map[string]any{"name": n}, 400, "ERR-VALIDATION")
	}
	// Without an order a new bo'lim goes last in its block.
	var last struct {
		ID        int64
		SortOrder int
	}
	e.pool.Exec(context.Background(), `update org_unit set sort_order = 7 where id = $1`, s.deptA)
	a.ok("POST", "/org-units", map[string]any{"name": map[string]string{"uz": "Yangi bo'lim", "uz-Cyrl": "Янги бўлим", "ru": "Новый отдел"}, "parentId": s.depA}, &last)
	if last.SortOrder < 8 {
		t.Errorf("new bo'lim order %d, want after 7", last.SortOrder)
	}
	if _, err := e.pool.Exec(context.Background(), `delete from org_unit_closure where descendant_id = $1; `, last.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `delete from org_unit where id = $1`, last.ID); err != nil {
		t.Fatal(err)
	}
	a.fails("move a block", "POST", fmt.Sprintf("/org-units/%d/move", s.depA), map[string]any{"parentId": s.depB}, 400, "ERR-VALIDATION")
	a.fails("move a bo'lim under a bo'lim", "POST", fmt.Sprintf("/org-units/%d/move", s.deptA), map[string]any{"parentId": s.deptB}, 400, "ERR-VALIDATION")
	a.fails("move a bo'lim to the top", "POST", fmt.Sprintf("/org-units/%d/move", s.deptA), map[string]any{"parentId": nil}, 400, "ERR-VALIDATION")

	// Move Dept A from Deputy A to Deputy B.
	a.ok("POST", fmt.Sprintf("/org-units/%d/move", s.deptA), map[string]any{"parentId": s.depB}, nil)
	same("after move", closureOf(t, e, names), want(append(self, "B>dA:1", "A>A1:1", "B>dB:1")...))

	// A unit with active bo'lims or members cannot be made inactive (BR-080).
	a.fails("deactivate a block with bo'lims", "PATCH", fmt.Sprintf("/org-units/%d", s.depA), map[string]any{"active": false}, 409, "MSG-14")
	addPerson(t, a, "Saidov O.", "EXECUTOR", s.sectionA1)
	a.fails("deactivate a bo'lim with members", "PATCH", fmt.Sprintf("/org-units/%d", s.sectionA1), map[string]any{"active": false}, 409, "MSG-14")
	a.ok("PATCH", fmt.Sprintf("/org-units/%d", s.rais), map[string]any{"active": false, "name": name("Rahbariyat"), "sortOrder": 9}, nil)
	a.fails("new bo'lim under an inactive block", "POST", "/org-units", map[string]any{"name": name("x"), "parentId": s.rais}, 400, "ERR-VALIDATION")
	a.fails("move to an inactive block", "POST", fmt.Sprintf("/org-units/%d/move", s.deptA), map[string]any{"parentId": s.rais}, 400, "ERR-VALIDATION")
}

func TestEmployeesWorkplacesAndRoles(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	ctx := context.Background()

	// The add form: name, PINFL, role and bo'lim required; the phone is optional.
	const pinfl = "31234567890123"
	var k person
	a.ok("POST", "/employees", map[string]any{"fullName": " Karimov Alisher ", "phone": "+998 (90) 123-45-67", "pinfl": pinfl,
		"role": "EXECUTOR", "unitId": s.sectionA1}, &k)
	if k.HasPassword || k.Status != "ACTIVE" || k.Login != pinfl || *k.Phone != "+998901234567" || *k.Role != "EXECUTOR" ||
		*k.UnitID != s.sectionA1 || *k.BlockID != s.depA || len(k.Employments) != 1 || len(k.Roles) != 1 {
		t.Fatalf("new employee: %+v", k)
	}
	full := func(kv ...any) map[string]any {
		m := map[string]any{"fullName": "x", "phone": "901234567", "pinfl": newPINFL(), "role": "EXECUTOR", "unitId": s.deptA}
		for i := 0; i < len(kv); i += 2 {
			if kv[i+1] == nil {
				delete(m, kv[i].(string))
			} else {
				m[kv[i].(string)] = kv[i+1]
			}
		}
		return m
	}
	for name, body := range map[string]map[string]any{
		"no pinfl":            full("pinfl", nil),
		"no role":             full("role", nil),
		"no bo'lim":           full("unitId", nil),
		"bad phone":           full("phone", "12345"),
		"bad pinfl":           full("pinfl", "123"),
		"pinfl taken":         full("pinfl", pinfl),
		"unknown role":        full("role", "GIVER"),
		"bo'lim not existing": full("unitId", 999999),
	} {
		a.fails(name, "POST", "/employees", body, 400, "ERR-VALIDATION")
	}
	// No phone, or a blank one: added without a phone.
	var np person
	a.ok("POST", "/employees", full("phone", nil), &np)
	if np.Phone != nil {
		t.Errorf("no phone sent, stored %q", *np.Phone)
	}
	a.ok("POST", fmt.Sprintf("/employees/%d/dismiss", np.ID), nil, nil) // keeps the pickers below as they were
	a.ok("POST", "/employees", full("phone", "  "), &np)
	if np.Phone != nil {
		t.Errorf("blank phone sent, stored %q", *np.Phone)
	}
	// A blank phone clears it on update; leaving it out keeps it.
	a.ok("PATCH", fmt.Sprintf("/employees/%d", np.ID), map[string]any{"phone": "90 765 43 21"}, &np)
	if np.Phone == nil || *np.Phone != "+998907654321" {
		t.Fatalf("phone set: %v", np.Phone)
	}
	a.ok("PATCH", fmt.Sprintf("/employees/%d", np.ID), map[string]any{"unitId": s.deptB}, &np)
	if np.Phone == nil {
		t.Fatal("phone lost when not sent")
	}
	a.ok("PATCH", fmt.Sprintf("/employees/%d", np.ID), map[string]any{"phone": ""}, &np)
	if np.Phone != nil {
		t.Errorf("phone not cleared: %q", *np.Phone)
	}
	a.ok("POST", fmt.Sprintf("/employees/%d/dismiss", np.ID), nil, nil)
	a.fails("pinfl cleared", "PATCH", fmt.Sprintf("/employees/%d", k.ID), map[string]any{"pinfl": ""}, 400, "ERR-VALIDATION")
	a.fails("unknown employee", "GET", "/employees/999999", nil, 404, "ERR-NOT-FOUND")

	// A new bo'lim is a transfer from today: the old workplace is closed yesterday and kept.
	e.pool.Exec(ctx, `update employment set start_date = edo_today() - 10 where employee_id = $1`, k.ID)
	path := fmt.Sprintf("/employees/%d", k.ID)
	a.ok("PATCH", path, map[string]any{"unitId": s.deptB}, &k)
	if len(k.Employments) != 2 || k.Employments[0].UnitID != s.deptB || k.Employments[0].EndDate != nil ||
		k.Employments[1].UnitID != s.sectionA1 || k.Employments[1].EndDate == nil || *k.BlockID != s.depB {
		t.Fatalf("after transfer: %+v", k)
	}

	// Rais o'rinbosari: executor plus head of their own unit; the scope follows a transfer.
	a.ok("PATCH", path, map[string]any{"role": "DEPUTY", "unitId": s.depA}, &k)
	scope := func() string {
		var out []string
		for _, r := range k.Roles {
			if r.ScopeUnitID != nil {
				out = append(out, fmt.Sprintf("%s:%d", r.Role, *r.ScopeUnitID))
			} else {
				out = append(out, r.Role)
			}
		}
		return strings.Join(out, ",")
	}
	if *k.Role != "DEPUTY" || scope() != fmt.Sprintf("EXECUTOR,HEAD:%d", s.depA) {
		t.Fatalf("deputy: role %v, rows %s", *k.Role, scope())
	}
	a.ok("PATCH", path, map[string]any{"unitId": s.depB}, &k)
	if scope() != fmt.Sprintf("EXECUTOR,HEAD:%d", s.depB) {
		t.Fatalf("deputy after transfer: %s", scope())
	}

	// The executor picker: by unit, and by unit with everything below it (BR-013); a
	// nazoratchi is never offered.
	ctrl := addPerson(t, a, "Nazoratchi N.", "CONTROLLER", s.deptA)
	var people []idOnly
	a.ok("GET", fmt.Sprintf("/org-units/%d/employees?recursive=true&executors=true", s.depA), nil, &people)
	if len(people) != 0 {
		t.Fatalf("block A offers %+v; the nazoratchi must not be offered", people)
	}
	a.ok("GET", fmt.Sprintf("/org-units/%d/employees?recursive=true", s.depA), nil, &people)
	if len(people) != 1 || people[0].ID != ctrl.ID {
		t.Fatalf("members of block A: %+v", people)
	}
	// List filters and search; "%" in the search is a literal, not a wildcard.
	for query, wantCount := range map[string]int{"?q=karim": 1, "?q=%25": 0, "?q=" + pinfl: 1, "?q=901234567": 2,
		fmt.Sprintf("?unitId=%d", s.depB): 1, fmt.Sprintf("?unitId=%d", s.sectionA1): 0, "?status=ACTIVE": 3,
		"?role=DEPUTY": 1, "?role=CONTROLLER": 1, "?role=ADMIN": 1, "?executors=true": 1} {
		status, env := a.do("GET", "/employees"+query, nil)
		var got []idOnly
		json.Unmarshal(env.Data, &got)
		if status != 200 || len(got) != wantCount {
			t.Errorf("employees%s: %d rows (status %d), want %d", query, len(got), status, wantCount)
		}
	}
	a.fails("bad role filter", "GET", "/employees?role=GIVER", nil, 400, "ERR-VALIDATION")

	// The removed endpoints are gone.
	for _, c := range []struct{ method, path string }{
		{"POST", path + "/employments"}, {"POST", path + "/roles"}, {"GET", "/positions"}, {"POST", "/organizations"},
	} {
		if status, _ := a.do(c.method, c.path, map[string]any{}); status != 404 && status != 405 {
			t.Errorf("%s %s: %d, want it gone", c.method, c.path, status)
		}
	}

	// Signed in (through urban.uz in real life), a deputy reads staff and changes nothing.
	x := signInAs(t, e, pinfl, "")
	var me auth.Principal
	x.ok("GET", "/me", nil, &me)
	if len(me.Roles) != 2 {
		t.Fatalf("/me: %+v", me.Roles)
	}
	x.ok("GET", "/employees", nil, nil)
	x.fails("deputy creates an employee", "POST", "/employees", map[string]any{}, 403, "AUTH-FORBIDDEN")

	// Only administrators have a password, and only they sign in with one.
	a.fails("password for a deputy", "POST", path+"/password", map[string]any{"password": "long-enough-1"}, 409, "ERR-CONFLICT")
	pw := "karimov-" + randomHex(6)
	a.ok("PATCH", path, map[string]any{"role": "ADMIN"}, &k)
	if k.Login != pinfl || *k.Role != "ADMIN" {
		t.Fatalf("admin: %+v", k)
	}
	x.ok("GET", "/settings/", nil, nil) // roles are re-read on every request
	a.ok("POST", path+"/password", map[string]any{"password": pw}, nil)
	x.fails("session after password reset", "GET", "/me", nil, 401, "AUTH-NO-SESSION")
	if resp, _ := call(t, client(t), "POST", e.url+"/api/v1/auth/login", "", loginBody(pinfl, pw)); resp.StatusCode != 200 {
		t.Fatalf("administrator's password sign-in: %d", resp.StatusCode)
	}
	a.ok("PATCH", path, map[string]any{"role": "EXECUTOR"}, &k)
	if resp, env := call(t, client(t), "POST", e.url+"/api/v1/auth/login", "", loginBody(pinfl, pw)); resp.StatusCode != 401 || env.Code != "AUTH-INVALID-CREDENTIALS" {
		t.Fatalf("non-administrator's password sign-in: %d %s", resp.StatusCode, env.Code)
	}

	// The last administrator cannot lose the role or be dismissed (BR-088).
	var adminID int64
	e.pool.QueryRow(ctx, `select employee_id from role_assignment where role = 'ADMIN'`).Scan(&adminID)
	a.fails("last admin becomes an executor", "PATCH", fmt.Sprintf("/employees/%d", adminID), map[string]any{"role": "EXECUTOR"}, 409, "MSG-18")
	a.fails("dismiss the last admin", "POST", fmt.Sprintf("/employees/%d/dismiss", adminID), nil, 409, "MSG-18")
	// With a second administrator it becomes possible.
	a.ok("PATCH", path, map[string]any{"role": "ADMIN"}, nil)
	a.ok("PATCH", fmt.Sprintf("/employees/%d", adminID), map[string]any{"role": "EXECUTOR", "unitId": s.deptA, "pinfl": newPINFL()}, nil)
	a.fails("former admin acts", "GET", "/settings/", nil, 403, "AUTH-FORBIDDEN")
}

func TestDismissal(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	ctx := context.Background()

	k := addPerson(t, a, "Karimov A.", "EXECUTOR", s.deptA)
	x := signInAs(t, e, k.Login, "")

	// Three tasks: one open where he is executor, one where he is already released, one completed.
	var doc, typ, frm, giver int64
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('DOC_TYPE', 'RT', '{"uz": "x"}') returning id`).Scan(&doc)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_TYPE', 'IT', '{"uz": "x"}') returning id`).Scan(&typ)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_FORM', 'AX', '{"uz": "x"}') returning id`).Scan(&frm)
	e.pool.QueryRow(ctx, `select employee_id from role_assignment where role = 'ADMIN'`).Scan(&giver)
	task := func(number, exStatus string, completed bool) (id int64) {
		if err := e.pool.QueryRow(ctx,
			`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date, completed_at)
			 values ($1, $2, $3, $4, $7, $5, 'EQUAL', 'ONCE', '2030-01-01', case when $6 then now() end) returning id`,
			number, doc, typ, frm, giver, completed, e.vault.Seal(crypt.TaskText, "x")).Scan(&id); err != nil {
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

	// Someone who becomes a nazoratchi can no longer execute: their open tasks wait for the giver.
	o := addPerson(t, a, "Olimov O.", "EXECUTOR", s.deptA)
	other := task("RT-4", "IN_PROGRESS", false)
	e.pool.Exec(ctx, `update task_executor set employee_id = $2 where task_id = $1`, other, o.ID)
	a.ok("PATCH", fmt.Sprintf("/employees/%d", o.ID), map[string]any{"role": "CONTROLLER"}, nil)

	var res struct{ TasksToReassign, SessionsEnded int64 }
	a.ok("POST", fmt.Sprintf("/employees/%d/dismiss", k.ID), nil, &res)
	if res.TasksToReassign != 1 || res.SessionsEnded != 1 {
		t.Fatalf("dismissal result: %+v", res)
	}
	flag := func(id int64) (f bool) {
		e.pool.QueryRow(ctx, `select needs_reassign from task where id = $1`, id).Scan(&f)
		return
	}
	if !flag(open) || flag(released) || flag(done) || !flag(other) {
		t.Fatalf("reassign flags: open=%v released=%v done=%v new nazoratchi's=%v", flag(open), flag(released), flag(done), flag(other))
	}
	// He is out at once; his record and history stay (BR-085).
	x.fails("session after dismissal", "GET", "/me", nil, 401, "AUTH-NO-SESSION")
	var d struct {
		Status      string
		Employments []struct{ EndDate *string }
	}
	a.ok("GET", fmt.Sprintf("/employees/%d", k.ID), nil, &d)
	if d.Status != "LEFT" || len(d.Employments) != 1 || d.Employments[0].EndDate == nil {
		t.Fatalf("after dismissal: %+v", d)
	}
	// He is in no list any more, not even when asked for.
	var listed []idOnly
	a.ok("GET", "/employees?size=100", nil, &listed)
	for _, p := range listed {
		if p.ID == k.ID {
			t.Fatalf("the employee list still shows him")
		}
	}
	a.fails("list people who left", "GET", "/employees?status=LEFT", nil, 400, "ERR-VALIDATION")
	// His login, PINFL and linked accounts are given up: the same person can be added again.
	var login string
	var pinfl *string
	var identities int
	e.pool.QueryRow(ctx, `select login, pinfl, (select count(*) from employee_identity where employee_id = id) from employee where id = $1`, k.ID).
		Scan(&login, &pinfl, &identities)
	if login != fmt.Sprintf("~left-%d", k.ID) || pinfl != nil || identities != 0 {
		t.Fatalf("identifiers kept: login %q, pinfl %v, %d identities", login, pinfl, identities)
	}
	// He is no longer offered as an executor, and nothing more can be given to him.
	var people []idOnly
	a.ok("GET", fmt.Sprintf("/org-units/%d/employees?recursive=true&executors=true", s.depA), nil, &people)
	if len(people) != 0 {
		t.Fatalf("picker still offers %+v", people)
	}
	a.fails("dismiss twice", "POST", fmt.Sprintf("/employees/%d/dismiss", k.ID), nil, 409, "ERR-CONFLICT")
	a.fails("role for someone who left", "PATCH", fmt.Sprintf("/employees/%d", k.ID), map[string]any{"role": "CONTROLLER"}, 409, "ERR-CONFLICT")
	a.fails("bo'lim for someone who left", "PATCH", fmt.Sprintf("/employees/%d", k.ID), map[string]any{"unitId": s.deptB}, 409, "ERR-CONFLICT")

	// Every administration change above is in the audit log.
	var n int
	e.pool.QueryRow(ctx, `select count(*) from audit_log where action = 'ORG_CHANGED' and details ->> 'op' = 'dismissed'`).Scan(&n)
	if n != 1 || !strings.Contains(auditActions(t, e), "ORG_CHANGED") {
		t.Fatalf("audit: %d dismissals logged; actions: %s", n, auditActions(t, e))
	}
	// The same person can be added again, as a new employee with his PINFL.
	var again person
	a.ok("POST", "/employees", map[string]any{"fullName": "Karimov A.", "phone": "90 123 45 67", "pinfl": k.Login,
		"role": "EXECUTOR", "unitId": s.deptA}, &again)
	if again.ID == k.ID || again.Login != k.Login {
		t.Fatalf("added again: %+v (was %+v)", again, k)
	}
}

func TestLinkingAnAccountByHand(t *testing.T) {
	e := setup(t, withSSO)
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	sso := newFakeUrban(t)
	p := createProvider(t, e, a.c, "urban", "CUSTOM", sso.config(map[string]any{"auto_link": ""}))

	k := addPerson(t, a, "Karimov A.", "EXECUTOR", s.deptA)
	other := addPerson(t, a, "Other", "EXECUTOR", s.deptA)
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
