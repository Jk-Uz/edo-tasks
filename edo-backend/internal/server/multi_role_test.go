package server_test

// A person may hold several roles at once (say, nazoratchi and ijrochi): set in the staff form
// as userRoles, or given in urban.uz as several EDO_* roles.

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

type withRoles struct {
	ID        int64
	Login     string
	PINFL     *string
	Role      *string
	UserRoles []string
	Roles     []struct {
		Role        string
		ScopeUnitID *int64
	}
}

func rows(p withRoles) string {
	var out []string
	for _, r := range p.Roles {
		if r.ScopeUnitID != nil {
			out = append(out, fmt.Sprintf("%s:%d", r.Role, *r.ScopeUnitID))
		} else {
			out = append(out, r.Role)
		}
	}
	return strings.Join(out, ",")
}

func TestSeveralRolesForOnePerson(t *testing.T) {
	e := setup(t)
	a := asAdmin(t, e)
	s := buildStructure(t, a)

	// Nazoratchi and ijrochi together: gives tasks and can be given them.
	var p withRoles
	a.ok("POST", "/employees", map[string]any{"fullName": "Karimov Alisher", "phone": "901234567", "pinfl": newPINFL(),
		"userRoles": []string{"EXECUTOR", "CONTROLLER", "EXECUTOR"}, "unitId": s.deptA}, &p)
	if strings.Join(p.UserRoles, ",") != "CONTROLLER,EXECUTOR" || p.Role == nil || *p.Role != "CONTROLLER" {
		t.Fatalf("created: role %v, roles %v", p.Role, p.UserRoles)
	}
	if got := rows(p); !strings.Contains(got, "GIVER") || !strings.Contains(got, "EXECUTOR") || len(p.Roles) != 2 {
		t.Fatalf("role rows: %s", got)
	}
	inList := func(q string) bool {
		var list []withRoles
		a.ok("GET", "/employees?"+q, nil, &list)
		for _, x := range list {
			if x.ID == p.ID {
				return true
			}
		}
		return false
	}
	if !inList("role=CONTROLLER") || !inList("role=EXECUTOR") || inList("role=ADMIN") || !inList("executors=true&status=ACTIVE") {
		t.Fatal("filters by role do not see both roles")
	}

	// Rais o'rinbosari already executes: EXECUTOR next to DEPUTY is folded into it.
	url := fmt.Sprintf("/employees/%d", p.ID)
	a.ok("PATCH", url, map[string]any{"userRoles": []string{"DEPUTY", "EXECUTOR"}}, &p)
	if strings.Join(p.UserRoles, ",") != "DEPUTY" || rows(p) != fmt.Sprintf("EXECUTOR,HEAD:%d", s.deptA) && rows(p) != fmt.Sprintf("HEAD:%d,EXECUTOR", s.deptA) {
		t.Fatalf("deputy: roles %v, rows %s", p.UserRoles, rows(p))
	}

	// An administrator who also executes keeps a login of their own and may get a password.
	a.ok("PATCH", url, map[string]any{"userRoles": []string{"ADMIN", "EXECUTOR"}}, &p)
	if strings.Join(p.UserRoles, ",") != "ADMIN,EXECUTOR" {
		t.Fatalf("admin+executor: %v", p.UserRoles)
	}
	a.ok("POST", url+"/password", map[string]any{"password": "a-long-password"}, nil)

	// No role at all, or an unknown one, is refused.
	a.fails("empty roles", "PATCH", url, map[string]any{"userRoles": []string{}}, http.StatusBadRequest, "ERR-VALIDATION")
	a.fails("unknown role", "PATCH", url, map[string]any{"userRoles": []string{"BOSS"}}, http.StatusBadRequest, "ERR-VALIDATION")

	// The single role field still works and replaces the whole set.
	a.ok("PATCH", url, map[string]any{"role": "CONTROLLER"}, &p)
	if strings.Join(p.UserRoles, ",") != "CONTROLLER" || p.Login != *p.PINFL {
		t.Fatalf("single role: roles %v, login %s", p.UserRoles, p.Login)
	}
}

func TestSeveralRolesFromUrban(t *testing.T) {
	f := newFakeUrban(t)
	e := setup(t, withUrban(f, 0))
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	p := addPerson(t, a, "Karimov Alisher", "EXECUTOR", s.deptA)
	me := func() string {
		t.Helper()
		resp, env := bearerCall(t, client(t), e.url+"/api/v1/me", f.issue(*p.PINFL))
		if resp.StatusCode != 200 {
			t.Fatalf("/me: %d %s", resp.StatusCode, env.Code)
		}
		return string(env.Data)
	}
	get := func() withRoles {
		var out withRoles
		a.ok("GET", fmt.Sprintf("/employees/%d", p.ID), nil, &out)
		return out
	}

	// Every EDO role of the account is copied, not just the strongest.
	f.mu.Lock()
	f.roles[*p.PINFL] = []string{"EDO_IJROCHI", "EDO_NAZORATCHI", "OTHER_SERVICE"}
	f.mu.Unlock()
	if d := me(); !strings.Contains(d, `"GIVER"`) || !strings.Contains(d, `"EXECUTOR"`) {
		t.Fatalf("nazoratchi+ijrochi: %s", d)
	}
	if g := get(); strings.Join(g.UserRoles, ",") != "CONTROLLER,EXECUTOR" {
		t.Fatalf("staff view: %v", g.UserRoles)
	}

	// Nothing changes on the next fetch when the roles already match.
	var before int
	e.pool.QueryRow(t.Context(), `select count(*) from audit_log where action = 'ORG_CHANGED' and details ->> 'source' = 'urban'`).Scan(&before)
	time.Sleep(10 * time.Millisecond)
	me()
	var after int
	e.pool.QueryRow(t.Context(), `select count(*) from audit_log where action = 'ORG_CHANGED' and details ->> 'source' = 'urban'`).Scan(&after)
	if before != 1 || after != 1 {
		t.Fatalf("audit entries: %d then %d", before, after)
	}

	// Rais o'rinbosari and administrator: head of their bo'lim, executor, administrator.
	f.mu.Lock()
	f.roles[*p.PINFL] = []string{"EDO_RAIS_ORINBOSARI", "EDO_ADMIN"}
	f.mu.Unlock()
	d := me()
	if !strings.Contains(d, `"ADMIN"`) || !strings.Contains(d, fmt.Sprintf(`"role":"HEAD","scopeUnitId":%d`, s.deptA)) || !strings.Contains(d, `"EXECUTOR"`) {
		t.Fatalf("deputy+admin: %s", d)
	}
	if g := get(); strings.Join(g.UserRoles, ",") != "ADMIN,DEPUTY" {
		t.Fatalf("staff view: %v", g.UserRoles)
	}
}
