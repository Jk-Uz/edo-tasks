package server_test

// The urban.uz sign-in shared with the other urban services: the SSO access token in the
// urban_at cookie or Authorization: Bearer, checked at user-api's account address.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"edo-backend/internal/config"
)

const urbanPINFL = "31234567890123"

func withUrban(f *fakeUrban, cacheTTL time.Duration) func(*env) {
	return func(e *env) {
		e.urbanSSO = config.UrbanSSO{
			Enabled:      true,
			AuthorizeURI: f.srv.URL + "/oauth/authorize",
			TokenURI:     f.srv.URL + "/oauth/token",
			AccountURI:   f.srv.URL + "/oauth/account",
			LogoutURI:    f.srv.URL + "/logout-application",
			ClientID:     urbanClientID, ClientSecret: urbanClientSecret,
			ClientIDHeaderName: "App-Client-Id",
			Timeout:            5 * time.Second,
			CacheTTL:           cacheTTL,
			Cookie:             config.UrbanCookie{Name: "urban_at", Secure: true, Expiration: 6 * time.Hour},
			AllowBearerHeader:  true,
		}
	}
}

// issue plays the person signing in to another urban service: the SSO hands out a token.
func (f *fakeUrban) issue(pinfl string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	tok := "at-" + randomHex(8)
	f.tokens[tok] = pinfl
	return tok
}

func (f *fakeUrban) setDown(down bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.down = down
}

func bearerCall(t *testing.T, c *http.Client, u, token string) (*http.Response, envelope) {
	t.Helper()
	req, _ := http.NewRequest("GET", u, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("GET %s: %v", u, err)
	}
	return resp, env
}

func setUrbanCookie(t *testing.T, c *http.Client, base, token string) {
	t.Helper()
	u, _ := url.Parse(base)
	c.Jar.SetCookies(u, []*http.Cookie{{Name: "urban_at", Value: token, Path: "/"}})
}

func TestUrbanTokenFromOtherService(t *testing.T) {
	f := newFakeUrban(t)
	e := setup(t, withUrban(f, 30*time.Second))
	api := e.url + "/api/v1"
	id := addEmployee(t, e, "Karimov Alisher", "karimov", urbanPINFL, "")
	if _, err := e.pool.Exec(t.Context(), `insert into role_assignment (employee_id, role) values ($1, 'GIVER')`, id); err != nil {
		t.Fatal(err)
	}

	// Bearer header, as the operator frontend and Swagger send it.
	tok := f.issue(urbanPINFL)
	resp, env := bearerCall(t, client(t), api+"/me", tok)
	if resp.StatusCode != 200 || !strings.Contains(string(env.Data), `"login":"karimov"`) || !strings.Contains(string(env.Data), `"GIVER"`) {
		t.Fatalf("bearer /me: %d %s", resp.StatusCode, env.Data)
	}

	// The urban_at cookie a sibling service on the same host has set.
	c := client(t)
	setUrbanCookie(t, c, e.url, tok)
	if resp, env := call(t, c, "GET", api+"/me", "", nil); resp.StatusCode != 200 {
		t.Fatalf("cookie /me: %d %s", resp.StatusCode, env.Code)
	}

	// A token the SSO does not know: 401 by header; by cookie the cookie is dropped.
	if resp, env := bearerCall(t, client(t), api+"/me", "at-unknown"); resp.StatusCode != 401 || env.Code != "AUTH-NO-SESSION" {
		t.Fatalf("unknown bearer: %d %s", resp.StatusCode, env.Code)
	}
	c2 := client(t)
	setUrbanCookie(t, c2, e.url, "at-stale")
	resp, _ = call(t, c2, "GET", api+"/me", "", nil)
	if resp.StatusCode != 401 || !strings.Contains(strings.Join(resp.Header.Values("Set-Cookie"), ";"), "urban_at=;") {
		t.Fatalf("stale cookie: %d %v", resp.StatusCode, resp.Header.Values("Set-Cookie"))
	}
	// Public routes keep working with a stale token.
	if resp, _ := call(t, c2, "GET", api+"/auth/providers", "", nil); resp.StatusCode != 200 {
		t.Fatalf("providers with stale cookie: %d", resp.StatusCode)
	}

	// Signed in at the SSO, but not registered here: 403, also on role-protected routes.
	other := f.issue("39999999999999")
	if resp, env := bearerCall(t, client(t), api+"/me", other); resp.StatusCode != 403 || env.Code != "AUTH-NOT-REGISTERED" {
		t.Fatalf("not registered: %d %s", resp.StatusCode, env.Code)
	}
	if resp, env := bearerCall(t, client(t), api+"/employees", other); resp.StatusCode != 403 || env.Code != "AUTH-NOT-REGISTERED" {
		t.Fatalf("not registered, admin route: %d %s", resp.StatusCode, env.Code)
	}

	// A dismissed person is refused even with a good token.
	if _, err := e.pool.Exec(t.Context(), `update employee set status = 'LEFT' where id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if resp, env := bearerCall(t, client(t), api+"/me", tok); resp.StatusCode != 403 || env.Code != "AUTH-NOT-REGISTERED" {
		t.Fatalf("dismissed: %d %s", resp.StatusCode, env.Code)
	}
}

func TestUrbanTokenCacheAndOutage(t *testing.T) {
	f := newFakeUrban(t)
	e := setup(t, withUrban(f, 30*time.Second))
	api := e.url + "/api/v1"
	addEmployee(t, e, "Karimov Alisher", "karimov", urbanPINFL, "")
	tok := f.issue(urbanPINFL)
	if resp, _ := bearerCall(t, client(t), api+"/me", tok); resp.StatusCode != 200 {
		t.Fatalf("first: %d", resp.StatusCode)
	}
	f.setDown(true)
	f.mu.Lock()
	delete(f.tokens, tok) // the SSO would now refuse it — the cached answer is still trusted
	f.mu.Unlock()
	if resp, _ := bearerCall(t, client(t), api+"/me", tok); resp.StatusCode != 200 {
		t.Fatalf("cached: %d", resp.StatusCode)
	}

	// Without the cache, an SSO outage is 503, not "signed out".
	f2 := newFakeUrban(t)
	e2 := setup(t, withUrban(f2, 0))
	addEmployee(t, e2, "Karimov Alisher", "karimov", urbanPINFL, "")
	tok2 := f2.issue(urbanPINFL)
	f2.srv.Close() // user-api cannot be reached
	if resp, env := bearerCall(t, client(t), e2.url+"/api/v1/me", tok2); resp.StatusCode != 503 || env.Code != "AUTH-SSO-UNAVAILABLE" {
		t.Fatalf("sso down: %d %s", resp.StatusCode, env.Code)
	}
}

func TestUrbanTicketAndLogout(t *testing.T) {
	f := newFakeUrban(t)
	e := setup(t, withUrban(f, 30*time.Second))
	api := e.url + "/api/v1"
	addEmployee(t, e, "Karimov Alisher", "karimov", urbanPINFL, "")

	// The sign-in method is offered on the login page.
	_, env := call(t, client(t), "GET", api+"/auth/providers", "", nil)
	if !strings.Contains(string(env.Data), `"code":"urban"`) {
		t.Fatalf("providers: %s", env.Data)
	}

	// Frontend-run redirect: the code comes back to the frontend, which calls /auth/ticket.
	c := client(t)
	resp, env := call(t, c, "GET", api+"/auth/ticket/"+f.signIn(urbanPINFL), "", nil)
	if resp.StatusCode != 200 || !strings.Contains(string(env.Data), `"login":"karimov"`) {
		t.Fatalf("ticket: %d %s %s", resp.StatusCode, env.Code, env.Data)
	}
	if resp, _ := call(t, c, "GET", api+"/me", "", nil); resp.StatusCode != 200 {
		t.Fatalf("me after ticket: %d", resp.StatusCode)
	}
	if resp, env := call(t, client(t), "GET", api+"/auth/ticket/code-used", "", nil); resp.StatusCode != 401 || env.Code != "AUTH-SSO-FAILED" {
		t.Fatalf("bad code: %d %s", resp.StatusCode, env.Code)
	}
	// Not registered: refused and written to the audit log.
	if resp, env := call(t, client(t), "GET", api+"/auth/ticket/"+f.signIn("38888888888888"), "", nil); resp.StatusCode != 403 || env.Code != "AUTH-NOT-REGISTERED" {
		t.Fatalf("ticket not registered: %d %s", resp.StatusCode, env.Code)
	}
	if a := auditActions(t, e); !strings.Contains(a, "LOGIN,") || !strings.Contains(a, "LOGIN_REFUSED") {
		t.Fatalf("audit: %s", a)
	}

	// Signing out ends the SSO session too (single sign-out, as in the other services).
	if resp, _ := call(t, c, "POST", api+"/auth/logout", "", nil); resp.StatusCode != 200 {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	f.mu.Lock()
	n := len(f.logouts)
	f.mu.Unlock()
	if n != 1 {
		t.Fatalf("sso logouts: %d", n)
	}
	if resp, _ := call(t, c, "GET", api+"/me", "", nil); resp.StatusCode != 401 {
		t.Fatalf("me after logout: %d", resp.StatusCode)
	}

	// Server-run redirect: /auth/login/urban → SSO page → /auth/callback/urban → wanted page.
	b := browser(t)
	loc := location(t, get(t, b, api+"/auth/login/urban?returnTo=/tasks/7"))
	if !strings.HasPrefix(loc.String(), f.srv.URL+"/oauth/authorize") || loc.Query().Get("client_id") != urbanClientID ||
		loc.Query().Get("redirect_uri") != e.url+"/api/v1/auth/callback/urban" || loc.Query().Get("response_type") != "code" {
		t.Fatalf("authorize redirect: %s", loc)
	}
	back := location(t, get(t, b, api+"/auth/callback/urban?code="+f.signIn(urbanPINFL)))
	if back.Path != "/tasks/7" {
		t.Fatalf("callback went to %s", back)
	}
	if resp, _ := call(t, b, "GET", api+"/me", "", nil); resp.StatusCode != 200 {
		t.Fatalf("me after callback: %d", resp.StatusCode)
	}
	bad := location(t, get(t, browser(t), api+"/auth/callback/urban?code=nope"))
	if bad.Path != "/login" || bad.Query().Get("error") != "AUTH-SSO-FAILED" {
		t.Fatalf("bad callback: %s", bad)
	}
}

func TestUrbanOffByDefault(t *testing.T) {
	f := newFakeUrban(t)
	e := setup(t)
	api := e.url + "/api/v1"
	addEmployee(t, e, "Karimov Alisher", "karimov", urbanPINFL, "")
	if resp, _ := bearerCall(t, client(t), api+"/me", f.issue(urbanPINFL)); resp.StatusCode != 401 {
		t.Fatalf("bearer accepted while off: %d", resp.StatusCode)
	}
	_, env := call(t, client(t), "GET", api+"/auth/providers", "", nil)
	if strings.Contains(string(env.Data), `"urban"`) {
		t.Fatalf("offered while off: %s", env.Data)
	}
}
