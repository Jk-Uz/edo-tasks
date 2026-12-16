package server_test

// Roles given in urban.uz (EDO_ADMIN, EDO_NAZORATCHI, EDO_RAIS_ORINBOSARI, EDO_IJROCHI) are
// copied into the person's role when they sign in.

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"edo-backend/internal/crypt"
)

func TestUrbanRolesAreCopiedAtSignIn(t *testing.T) {
	f := newFakeUrban(t)
	e := setup(t, withUrban(f, 0)) // no cache: every request asks user-api, so changes show at once
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	api := e.url + "/api/v1"

	// With urban.uz on, the staff form sets no roles: a role sent is ignored, and none is needed.
	p := addPerson(t, a, "Karimov Alisher", "CONTROLLER", s.deptA)
	var bare struct{ UserRoles []string }
	a.ok("POST", "/employees", map[string]any{"fullName": "Olimov O.", "phone": "901234567", "pinfl": newPINFL(), "unitId": s.deptA}, &bare)
	pinfl := *p.PINFL
	me := func(want int, wantCode string) string {
		t.Helper()
		resp, env := bearerCall(t, client(t), api+"/me", f.issue(pinfl))
		if resp.StatusCode != want || (wantCode != "" && env.Code != wantCode) {
			t.Fatalf("/me: %d %s, want %d %s", resp.StatusCode, env.Code, want, wantCode)
		}
		return string(env.Data)
	}
	get := func() withRoles {
		t.Helper()
		var out withRoles
		a.ok("GET", fmt.Sprintf("/employees/%d", p.ID), nil, &out)
		return out
	}
	setRoles := func(roles any) {
		f.mu.Lock()
		f.roles[pinfl] = roles
		f.mu.Unlock()
	}
	if g := get(); len(g.UserRoles) != 0 || len(bare.UserRoles) != 0 {
		t.Fatalf("roles before sign-in: %v %v", g.UserRoles, bare.UserRoles)
	}

	// No EDO role in urban.uz: refused, with a message of its own.
	setRoles([]string{"AGS_LEAD"})
	me(403, "AUTH-NO-ROLE")

	// EDO_IJROCHI: an executor from now on.
	setRoles([]string{"EDO_IJROCHI"})
	if d := me(200, ""); !strings.Contains(d, `"EXECUTOR"`) {
		t.Fatalf("ijrochi: %s", d)
	}

	// An open task of theirs, to see it flagged when they stop executing.
	ctx := t.Context()
	var doc, typ, frm, giver, task int64
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('DOC_TYPE', 'RT', '{"uz": "x"}') returning id`).Scan(&doc)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_TYPE', 'IT', '{"uz": "x"}') returning id`).Scan(&typ)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_FORM', 'AX', '{"uz": "x"}') returning id`).Scan(&frm)
	e.pool.QueryRow(ctx, `select employee_id from role_assignment where role = 'ADMIN'`).Scan(&giver)
	if err := e.pool.QueryRow(ctx,
		`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date)
		 values ('RT-1', $1, $2, $3, $5, $4, 'EQUAL', 'ONCE', '2030-01-01') returning id`, doc, typ, frm, giver, e.vault.Seal(crypt.TaskText, "x")).Scan(&task); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `insert into task_executor (task_id, employee_id, role, status) values ($1, $2, 'EQUAL', 'IN_PROGRESS')`, task, p.ID); err != nil {
		t.Fatal(err)
	}

	// EDO_NAZORATCHI only (with roles of other services around it, as user-api sends them).
	setRoles([]string{"AGS_LEAD", "edo_nazoratchi"})
	if d := me(200, ""); !strings.Contains(d, `"GIVER"`) || strings.Contains(d, `"EXECUTOR"`) {
		t.Fatalf("nazoratchi: %s", d)
	}
	var flagged bool
	e.pool.QueryRow(ctx, `select needs_reassign from task where id = $1`, task).Scan(&flagged)
	if !flagged {
		t.Fatal("the open task of someone who stopped executing is not flagged for reassignment")
	}

	// The form does not change roles; other fields still change.
	a.ok("PATCH", fmt.Sprintf("/employees/%d", p.ID), map[string]any{"role": "EXECUTOR", "userRoles": []string{"ADMIN"}, "phone": "90 765 43 21"}, nil)
	if g := get(); strings.Join(g.UserRoles, ",") != "CONTROLLER" {
		t.Fatalf("form changed the roles: %v", g.UserRoles)
	}

	// EDO_RAIS_ORINBOSARI: executor and head of their own bo'lim; roles may come as objects.
	setRoles([]map[string]string{{"code": "EDO_RAIS_ORINBOSARI"}})
	d := me(200, "")
	if !strings.Contains(d, `"EXECUTOR"`) || !strings.Contains(d, fmt.Sprintf(`"role":"HEAD","scopeUnitId":%d`, s.deptA)) {
		t.Fatalf("deputy: %s", d)
	}

	// Several EDO roles: all of them. An administrator keeps a login of their own.
	setRoles([]string{"EDO_IJROCHI", "EDO_ADMIN"})
	if d := me(200, ""); !strings.Contains(d, `"ADMIN"`) || !strings.Contains(d, `"EXECUTOR"`) || strings.Contains(d, `"HEAD"`) {
		t.Fatalf("admin+ijrochi: %s", d)
	}
	// Back to ijrochi: the login follows the PINFL again.
	setRoles([]string{"EDO_IJROCHI"})
	if d := me(200, ""); !strings.Contains(d, `"EXECUTOR"`) || strings.Contains(d, `"ADMIN"`) {
		t.Fatalf("ijrochi: %s", d)
	}
	if g := get(); g.Login != pinfl {
		t.Fatalf("ijrochi: login %s", g.Login)
	}

	// The EDO role is taken away in urban.uz: every role here goes, and the person is refused.
	setRoles([]string{"AGS_LEAD"})
	me(403, "AUTH-NO-ROLE")
	if g := get(); len(g.UserRoles) != 0 {
		t.Fatalf("roles left: %v", g.UserRoles)
	}

	// Every change is in the audit log.
	var n int
	e.pool.QueryRow(ctx, `select count(*) from audit_log where action = 'ORG_CHANGED' and details ->> 'source' = 'urban'`).Scan(&n)
	if n != 6 {
		t.Fatalf("audit entries: %d", n)
	}
}

func TestUrbanTicketReturnsTokenAndCORS(t *testing.T) {
	f := newFakeUrban(t)
	e := setup(t, withUrban(f, 30*time.Second))
	addEmployee(t, e, "Karimov Alisher", "karimov", urbanPINFL, "")

	// The token comes back in the body too, for a frontend on another origin that sends Bearer.
	resp, env := call(t, client(t), "GET", e.url+"/api/v1/auth/ticket/"+f.signIn(urbanPINFL), "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(env.Data), `"access_token":"at-`) ||
		!strings.Contains(string(env.Data), `"user":{`) {
		t.Fatalf("ticket: %d %s", resp.StatusCode, env.Data)
	}

	// A frontend on localhost:3000 may call the API with credentials, as with the other urban services.
	req, _ := http.NewRequest("OPTIONS", e.url+"/api/v1/auth/ticket/x", nil)
	req.Header.Set("Origin", "http://localhost:3000")
	req.Header.Set("Access-Control-Request-Method", "GET")
	pre, err := client(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	pre.Body.Close()
	if pre.Header.Get("Access-Control-Allow-Origin") != "http://localhost:3000" || pre.Header.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatalf("preflight: %d %v", pre.StatusCode, pre.Header)
	}
	req, _ = http.NewRequest("GET", e.url+"/api/v1/auth/providers", nil)
	req.Header.Set("Origin", "https://evil.example")
	r2, err := client(t).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r2.Body.Close()
	if r2.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("an unknown origin is allowed")
	}
}
