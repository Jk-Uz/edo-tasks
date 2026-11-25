package server_test

import (
	"testing"
)

func withDevLogin(e *env) { e.devLogin = true }

// Development sign-in does not exist unless the configuration turns it on.
func TestDevLoginIsOffByDefault(t *testing.T) {
	e := setup(t)
	anon := api{t: t, c: client(t), base: e.url + "/api/v1"}
	if status, _ := anon.do("GET", "/auth/dev/users", nil); status != 404 {
		t.Fatalf("dev users without the setting: %d, want 404", status)
	}
	if status, _ := anon.do("POST", "/auth/dev/login", map[string]any{"login": e.login}); status != 404 {
		t.Fatalf("dev login without the setting: %d, want 404", status)
	}
}

// When on, anyone may list the people with roles and sign in as one of them, or switch.
func TestDevLogin(t *testing.T) {
	e := setup(t, withDevLogin)
	anon := api{t: t, c: client(t), base: e.url + "/api/v1"}

	var users []struct {
		Login    string
		FullName string
		Roles    []string
	}
	anon.ok("GET", "/auth/dev/users", nil, &users)
	found := false
	for _, u := range users {
		if u.Login == e.login && len(u.Roles) == 1 && u.Roles[0] == "ADMIN" {
			found = true
		}
	}
	if !found {
		t.Fatalf("the administrator is not offered: %+v", users)
	}

	anon.fails("unknown person", "POST", "/auth/dev/login", map[string]any{"login": "nobody"}, 401, "AUTH-INVALID-CREDENTIALS")
	anon.fails("no login", "POST", "/auth/dev/login", map[string]any{}, 400, "ERR-BAD-REQUEST")

	var me struct{ Login string }
	anon.ok("POST", "/auth/dev/login", map[string]any{"login": e.login}, &me)
	if me.Login != e.login {
		t.Fatalf("signed in as %q", me.Login)
	}
	anon.ok("GET", "/me", nil, &me)
	if me.Login != e.login {
		t.Fatalf("/me after dev sign-in: %q", me.Login)
	}
	// Switching again from inside replaces the session.
	anon.ok("POST", "/auth/dev/login", map[string]any{"login": e.login}, nil)
	anon.ok("GET", "/me", nil, &me)
}
