package server_test

import (
	"context"
	"encoding/json"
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

const knownPinfl = "31207850120012"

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
		if r.URL.Query().Get("pinfl") != knownPinfl {
			json.NewEncoder(w).Encode(map[string]any{"success": false, "message": "not found", "data": nil})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"success": true, "data": map[string]any{
			"pinfl":          knownPinfl,
			"lastName":       map[string]string{"uz": "ABDURAXIMOV", "ru": "АБДУРАХИМОВ"},
			"firstName":      map[string]string{"uz": "MUXAMMADYUSUF", "ru": "МУХАММАДЮСУФ"},
			"middleName":     map[string]string{"uz": "MAXAMMATJON O'G'LI", "ru": "МАХАММАТЖОН УГЛИ"},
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

	type lookupT struct {
		PINFL, FullName, FullNameRu, LastName, FirstName, MiddleName, BirthDate string
		Employee                                                                *struct {
			ID       int64
			FullName string
		}
	}
	var got lookupT
	a.ok("GET", "/employees/lookup?pinfl="+knownPinfl, nil, &got)
	if got.FullName != "ABDURAXIMOV MUXAMMADYUSUF MAXAMMATJON O'G'LI" || got.FullNameRu != "АБДУРАХИМОВ МУХАММАДЮСУФ МАХАММАТЖОН УГЛИ" ||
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

	// An employee who already has the PINFL is named, so the form can say so.
	k := addPerson(t, a, "Karimov A.", "EXECUTOR", s.deptA)
	if _, err := e.pool.Exec(context.Background(), `update employee set pinfl = $1 where id = $2`, knownPinfl, k.ID); err != nil {
		t.Fatal(err)
	}
	a.ok("GET", "/employees/lookup?pinfl="+knownPinfl, nil, &got)
	if got.Employee == nil || got.Employee.ID != k.ID || got.Employee.FullName != "Karimov A." {
		t.Errorf("existing employee: %+v", got.Employee)
	}

	// Administrators only.
	signInAs(t, e, k.Login, "").fails("executor", "GET", "/employees/lookup?pinfl="+knownPinfl, nil, 403, "AUTH-FORBIDDEN")

	// Every lookup is in the audit log, with the PINFL masked.
	var n int
	var masked string
	e.pool.QueryRow(context.Background(), `select count(*), min(object_id) from audit_log where action = 'PINFL_LOOKUP'`).Scan(&n, &masked)
	if n != 4 || masked != "3120******0012" {
		t.Errorf("audit: %d rows, object %q", n, masked)
	}

	// The register down: 502, not a crash.
	reg.srv.Close()
	a.fails("register down", "GET", "/employees/lookup?pinfl="+knownPinfl, nil, 502, "PINFL-LOOKUP-FAILED")
}
