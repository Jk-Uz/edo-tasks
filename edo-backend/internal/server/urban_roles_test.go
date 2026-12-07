package server_test

// Roles given in urban.uz (EDO_ADMIN, EDO_NAZORATCHI, EDO_RAIS_ORINBOSARI, EDO_IJROCHI) are
// copied into the person's role when they sign in.

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestUrbanRolesAreCopiedAtSignIn(t *testing.T) {
	f := newFakeUrban(t)
	e := setup(t, withUrban(f, 0)) // no cache: every request asks user-api, so changes show at once
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	api := e.url + "/api/v1"

	p := addPerson(t, a, "Karimov Alisher", "EXECUTOR", s.deptA)
	pinfl := *p.PINFL
	me := func(want int) string {
		t.Helper()
		resp, env := bearerCall(t, client(t), api+"/me", f.issue(pinfl))
		if resp.StatusCode != want {
			t.Fatalf("/me: %d %s", resp.StatusCode, env.Code)
		}
		return string(env.Data)
	}
	get := func() person {
		t.Helper()
		var out person
		a.ok("GET", fmt.Sprintf("/employees/%d", p.ID), nil, &out)
		return out
	}
	source := func() *string {
		var s *string
		if err := e.pool.QueryRow(t.Context(), `select role_source from employee where id = $1`, p.ID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	setRoles := func(roles any) {
		f.mu.Lock()
		f.roles[pinfl] = roles
		f.mu.Unlock()
	}

	// No EDO role in urban.uz: the role set in EDO stays and the form may change it.
	if d := me(200); !strings.Contains(d, `"EXECUTOR"`) || strings.Contains(d, `"GIVER"`) {
		t.Fatalf("no sso role: %s", d)
	}
	if source() != nil {
		t.Fatal("marked as from urban.uz without an EDO role there")
	}

	// An open task of theirs, to see it flagged when they become a nazoratchi.
	ctx := t.Context()
	var doc, typ, frm, giver, task int64
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('DOC_TYPE', 'RT', '{"uz": "x"}') returning id`).Scan(&doc)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_TYPE', 'IT', '{"uz": "x"}') returning id`).Scan(&typ)
	e.pool.QueryRow(ctx, `insert into reference_item (kind, code, name) values ('TASK_FORM', 'AX', '{"uz": "x"}') returning id`).Scan(&frm)
	e.pool.QueryRow(ctx, `select employee_id from role_assignment where role = 'ADMIN'`).Scan(&giver)
	if err := e.pool.QueryRow(ctx,
		`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date)
		 values ('RT-1', $1, $2, $3, 'x', $4, 'EQUAL', 'ONCE', '2030-01-01') returning id`, doc, typ, frm, giver).Scan(&task); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `insert into task_executor (task_id, employee_id, role, status) values ($1, $2, 'EQUAL', 'IN_PROGRESS')`, task, p.ID); err != nil {
		t.Fatal(err)
	}

	// EDO_NAZORATCHI (with roles of other services around it, as user-api sends them).
	setRoles([]string{"AGS_LEAD", "edo_nazoratchi"})
	if d := me(200); !strings.Contains(d, `"GIVER"`) || strings.Contains(d, `"EXECUTOR"`) {
		t.Fatalf("nazoratchi: %s", d)
	}
	if g := get(); g.Role == nil || *g.Role != "CONTROLLER" || source() == nil || *source() != "URBAN" {
		t.Fatalf("after sign-in: role %v, source %v", g.Role, source())
	}
	var flagged bool
	e.pool.QueryRow(t.Context(), `select needs_reassign from task where id = $1`, task).Scan(&flagged)
	if !flagged {
		t.Fatal("the open task of a new nazoratchi is not flagged for reassignment")
	}

	// The form cannot change a role that comes from urban.uz; other fields still change.
	a.fails("role from urban.uz", "PATCH", fmt.Sprintf("/employees/%d", p.ID), map[string]any{"role": "EXECUTOR"}, http.StatusConflict, "ERR-CONFLICT")
	a.ok("PATCH", fmt.Sprintf("/employees/%d", p.ID), map[string]any{"phone": "90 765 43 21"}, nil)

	// EDO_RAIS_ORINBOSARI: executor and head of their own bo'lim; roles may come as objects.
	setRoles([]map[string]string{{"code": "EDO_RAIS_ORINBOSARI"}})
	d := me(200)
	if !strings.Contains(d, `"EXECUTOR"`) || !strings.Contains(d, fmt.Sprintf(`"role":"HEAD","scopeUnitId":%d`, s.deptA)) {
		t.Fatalf("deputy: %s", d)
	}

	// Several EDO roles: the strongest wins. An administrator keeps a login of their own.
	setRoles([]string{"EDO_IJROCHI", "EDO_ADMIN"})
	if d := me(200); !strings.Contains(d, `"ADMIN"`) || strings.Contains(d, `"HEAD"`) {
		t.Fatalf("admin: %s", d)
	}
	// Back to ijrochi: the login follows the PINFL again.
	setRoles([]string{"EDO_IJROCHI"})
	if d := me(200); !strings.Contains(d, `"EXECUTOR"`) || strings.Contains(d, `"ADMIN"`) {
		t.Fatalf("ijrochi: %s", d)
	}
	if g := get(); g.Login != pinfl || g.HasPassword {
		t.Fatalf("ijrochi: login %s, password %v", g.Login, g.HasPassword)
	}

	// The EDO role is taken away in urban.uz: the last role stays, and EDO may change it again.
	setRoles([]string{"AGS_LEAD"})
	me(200)
	if source() != nil {
		t.Fatal("still marked as from urban.uz")
	}
	a.ok("PATCH", fmt.Sprintf("/employees/%d", p.ID), map[string]any{"role": "CONTROLLER"}, nil)

	// Every change is in the audit log.
	var n int
	e.pool.QueryRow(t.Context(),
		`select count(*) from audit_log where action = 'ORG_CHANGED' and details ->> 'source' = 'urban'`).Scan(&n)
	if n != 4 {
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
