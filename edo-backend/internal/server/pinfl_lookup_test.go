package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"edo-backend/internal/config"
	"edo-backend/internal/reestr"
)

// fakeReestr stands in for the population register: reestr-user-api's login answers a
// bare token, reestr-indv-admin-api the person. The first token it hands out is refused
// once, as an expired one would be.
type fakeReestr struct {
	srv     *httptest.Server
	logins  atomic.Int32
	queries atomic.Int32
}

const (
	knownPinfl  = "31207850120012"
	secondPinfl = "41508920230045"
	thirdPinfl  = "50101950110033"
)

// registerPeople: the fake register's people, in capitals as the register writes them
// (uz last, first, middle; ru last, first, middle).
var registerPeople = map[string][6]string{
	knownPinfl:  {"ABDURAXIMOV", "MUXAMMADYUSUF", "MAXAMMATJON O'G'LI", "АБДУРАХИМОВ", "МУХАММАДЮСУФ", "МАХАММАТЖОН УГЛИ"},
	secondPinfl: {"KARIMOV", "AZIZ", "BOTIR O'G'LI", "", "", ""},
	thirdPinfl:  {"TOSHMATOVA", "DILNOZA", "ALISHER QIZI", "", "", ""},
}

func newFakeReestr(t *testing.T) *fakeReestr {
	f := &fakeReestr{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Username, Password string }
		json.NewDecoder(r.Body).Decode(&in)
		if in.Username != "edo" || in.Password != "pw" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		n := f.logins.Add(1)
		w.Write([]byte(map[int32]string{1: "old-token"}[n] + map[bool]string{true: "new-token"}[n > 1]))
	})
	mux.HandleFunc("GET /person", func(w http.ResponseWriter, r *http.Request) {
		f.queries.Add(1)
		if r.Header.Get("Authorization") != "Bearer new-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		p, ok := registerPeople[r.URL.Query().Get("pinfl")]
		if !ok {
			json.NewEncoder(w).Encode(map[string]any{"success": false, "message": "not found", "data": nil})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
			"pinfl":          r.URL.Query().Get("pinfl"),
			"lastName":       map[string]string{"uz": p[0], "ru": p[3]},
			"firstName":      map[string]string{"uz": p[1], "ru": p[4]},
			"middleName":     map[string]string{"uz": p[2], "ru": p[5]},
			"birthDate":      "1985-07-12",
			"passportNumber": "1234567", "address": "not for EDO",
		}})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeReestr) client() *reestr.Client {
	return reestr.New(config.Reestr{LoginURL: f.srv.URL + "/login", ServiceURL: f.srv.URL + "/person",
		Username: "edo", Password: "pw", Timeout: 5 * time.Second})
}

func TestPinflLookup(t *testing.T) {
	// Without a configured register the lookup says so, and the name is typed by hand.
	off := setup(t)
	asAdmin(t, off).fails("not configured", "GET", "/employees/lookup?pinfl="+knownPinfl, nil, 503, "PINFL-LOOKUP-OFF")

	reg := newFakeReestr(t)
	e := setup(t, func(e *env) { e.reestr = reg.client() })
	a := asAdmin(t, e)
	s := buildStructure(t, a)
	ctx := context.Background()

	type lookupT struct {
		PINFL, FullName, FullNameRu, LastName, FirstName, MiddleName, BirthDate string
		Employee                                                                *struct {
			ID       int64
			FullName string
		}
	}
	const name = "Abduraximov Muxammadyusuf Maxammatjon o'g'li"
	var got lookupT
	a.ok("GET", "/employees/lookup?pinfl="+knownPinfl, nil, &got)
	if got.FullName != name || got.FullNameRu != "Абдурахимов Мухаммадюсуф Махамматжон угли" ||
		got.LastName != "ABDURAXIMOV" || got.BirthDate != "1985-07-12" || got.PINFL != knownPinfl || got.Employee != nil {
		t.Fatalf("lookup: %+v", got)
	}
	// The expired token was replaced: two logins, the first query refused.
	if reg.logins.Load() != 2 || reg.queries.Load() != 2 {
		t.Errorf("logins %d, queries %d", reg.logins.Load(), reg.queries.Load())
	}
	// The token is kept: the next lookup needs no login.
	a.ok("GET", "/employees/lookup?pinfl="+knownPinfl, nil, &got)
	if reg.logins.Load() != 2 {
		t.Errorf("logged in again: %d", reg.logins.Load())
	}

	a.fails("unknown person", "GET", "/employees/lookup?pinfl=99999999999999", nil, 404, "PINFL-NOT-FOUND")
	a.fails("short", "GET", "/employees/lookup?pinfl=123", nil, 400, "ERR-VALIDATION")
	a.fails("letters", "GET", "/employees/lookup?pinfl=3120785012001x", nil, 400, "ERR-VALIDATION")

	// Create: the name is the register's; one typed in the form is not used, and none is needed.
	type empT struct {
		ID       int64
		FullName string
		Login    string
	}
	body := func(pinfl string, extra ...any) map[string]any {
		m := map[string]any{"phone": "90 123 45 67", "pinfl": pinfl, "role": "EXECUTOR", "unitId": s.deptA}
		for i := 0; i+1 < len(extra); i += 2 {
			m[extra[i].(string)] = extra[i+1]
		}
		return m
	}
	var abd, kar empT
	a.ok("POST", "/employees", body(knownPinfl, "fullName", "Typed By Hand"), &abd)
	if abd.FullName != name {
		t.Errorf("created with %q, want the register's %q", abd.FullName, name)
	}
	a.ok("POST", "/employees", body(secondPinfl), &kar)
	if kar.FullName != "Karimov Aziz Botir o'g'li" {
		t.Errorf("created without a name: %q", kar.FullName)
	}
	a.fails("create, nobody in the register", "POST", "/employees", body("99999999999999", "fullName", "X"), 404, "PINFL-NOT-FOUND")
	var n int
	e.pool.QueryRow(ctx, `select count(*) from employee where pinfl = '99999999999999'`).Scan(&n)
	if n != 0 {
		t.Error("an employee was created for a PINFL the register does not know")
	}

	// The lookup now names the employee who has the PINFL.
	a.ok("GET", "/employees/lookup?pinfl="+knownPinfl, nil, &got)
	if got.Employee == nil || got.Employee.ID != abd.ID || got.Employee.FullName != name {
		t.Errorf("existing employee: %+v", got.Employee)
	}

	// Update: a name sent alone is ignored; a new PINFL brings its own name.
	var upd empT
	a.ok("PATCH", fmt.Sprintf("/employees/%d", kar.ID), map[string]any{"fullName": "Someone Else"}, &upd)
	if upd.FullName != "Karimov Aziz Botir o'g'li" {
		t.Errorf("name changed by hand to %q", upd.FullName)
	}
	a.ok("PATCH", fmt.Sprintf("/employees/%d", kar.ID), map[string]any{"pinfl": thirdPinfl, "fullName": "Someone Else"}, &upd)
	if upd.FullName != "Toshmatova Dilnoza Alisher qizi" {
		t.Errorf("after a new PINFL: %q", upd.FullName)
	}
	a.fails("update, nobody in the register", "PATCH", fmt.Sprintf("/employees/%d", kar.ID), map[string]any{"pinfl": "99999999999999"}, 404, "PINFL-NOT-FOUND")

	// Administrators only.
	signInAs(t, e, thirdPinfl, "").fails("executor", "GET", "/employees/lookup?pinfl="+knownPinfl, nil, 403, "AUTH-FORBIDDEN")

	// Every lookup is in the audit log, with the PINFL masked and never in full.
	var masked, full int
	e.pool.QueryRow(ctx, `select count(*) filter (where object_id = '3120******0012'), count(*) filter (where object_id = $1)
	                        from audit_log where action = 'PINFL_LOOKUP'`, knownPinfl).Scan(&masked, &full)
	if masked < 4 || full != 0 {
		t.Errorf("audit: %d masked rows, %d with the full PINFL", masked, full)
	}

	// The register down: 502, and nobody is created.
	reg.srv.Close()
	a.fails("register down", "GET", "/employees/lookup?pinfl="+knownPinfl, nil, 502, "PINFL-LOOKUP-FAILED")
	a.fails("create, register down", "POST", "/employees", body("60101950110033"), 502, "PINFL-LOOKUP-FAILED")
}
