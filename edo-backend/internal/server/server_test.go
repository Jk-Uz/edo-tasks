package server_test

// Integration tests against a real PostgreSQL. Set EDO_TEST_DATABASE_URL, e.g.
//
//	EDO_TEST_DATABASE_URL=postgres://edo@127.0.0.1:55432/postgres?sslmode=disable
//
// Each run works in its own throw-away schema. Without the variable the tests are skipped.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/config"
	"edo-backend/internal/convert"
	"edo-backend/internal/crypt"
	"edo-backend/internal/db"
	"edo-backend/internal/file"
	"edo-backend/internal/history"
	"edo-backend/internal/job"
	"edo-backend/internal/migrations"
	"edo-backend/internal/reestr"
	"edo-backend/internal/secret"
	"edo-backend/internal/server"
	"edo-backend/internal/telegram"
)

type env struct {
	pool     *pgxpool.Pool
	url      string // base URL of the test server
	login    string
	password string
	authCfg  config.Auth

	// SSO tests
	svc          *auth.Service
	box          *secret.Box
	providerHTTP *http.Client // how the service reaches the fake providers

	// jobs and Telegram
	jobs        *job.Runner
	tg          *telegram.Service
	telegramAPI string         // address of the fake Bot API, when a test sets one
	reestr      *reestr.Client // population register for GET /employees/lookup; nil: off

	devLogin bool // development sign-in without a password

	urbanSSO config.UrbanSSO // urban.uz sign-in, when a test turns it on

	// files
	store   file.Storage // default: a directory of the test's own
	scanner file.Scanner // default: none
	files   *file.Service

	vault *crypt.Vault // the test installation's keys (a random master key)
}

func setup(t *testing.T, opts ...func(*env)) *env {
	t.Helper()
	base := os.Getenv("EDO_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("EDO_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	schema := "t_" + randomHex(6)

	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Exec(ctx, "create schema "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		admin.Exec(ctx, "drop schema "+schema+" cascade")
		admin.Close(ctx)
	})

	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	pool, err := db.Open(ctx, u.String()) // as the server opens it: the actor reaches data_change
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	runner, err := migrations.New(ctx, pool, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer runner.Close()
	if err := runner.Up(ctx); err != nil {
		t.Fatal(err)
	}

	e := &env{pool: pool, login: "Admin.Test", password: randomHex(12)}
	for _, o := range opts {
		o(e)
	}

	// The server starts first so its address is known; the handler is plugged in below.
	// TLS, because the session cookie is Secure and the client must send it back.
	var handler http.Handler
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	e.url = srv.URL
	httpClientBase = srv.Client()

	e.authCfg = config.Auth{
		PublicURL:      e.url,
		Session:        config.Session{CookieName: "edo_session", Secure: true, TTL: time.Hour},
		Local:          config.Local{MaxFailedLogins: 3, LockDuration: 10 * time.Minute},
		BootstrapAdmin: config.BootstrapAdmin{Login: e.login, Password: e.password, FullName: "Test Admin"},
		UrbanSSO:       e.urbanSSO,
	}
	audit := history.NewAudit(pool)
	svc, err := auth.NewService(pool, e.authCfg, audit, e.box, e.providerHTTP)
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	if err := svc.BootstrapAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	// A second start must not create a second administrator.
	if err := svc.BootstrapAdmin(ctx); err != nil {
		t.Fatal(err)
	}
	// As the server starts: keys, then the conversion, which on an empty installation only
	// adds the constraints that refuse plaintext.
	if e.vault, err = crypt.Load(ctx, pool, []byte(randomHex(16))); err != nil {
		t.Fatal(err)
	}
	if e.store == nil {
		var err error
		if e.store, err = file.NewStorage(ctx, config.Files{Path: t.TempDir()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := convert.Run(ctx, pool, e.vault, e.store); err != nil {
		t.Fatal(err)
	}
	e.tg = telegram.NewService(pool, e.box, nil, e.telegramAPI, e.url)
	e.tg.PollTimeout = 0
	e.files = file.NewService(pool, e.store, e.scanner, audit, e.vault)
	e.jobs = job.NewRunner(pool, e.tg.Deliver, e.files.Maintain)
	handler = server.New(server.Deps{
		Pool: pool, Auth: svc, Session: e.authCfg.Session, Audit: audit, Box: e.box, Vault: e.vault, Telegram: e.tg, Files: e.files, Version: "test",
		DevLogin: e.devLogin, CORS: config.CORS{AllowedOrigins: []string{"http://localhost:3000"}},
		Reestr: e.reestr,
	})
	return e
}

var httpClientBase *http.Client

// client returns an HTTP client with its own cookie jar (one browser).
func client(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	c := *httpClientBase
	c.Jar = jar
	return &c
}

type envelope struct {
	Success bool            `json:"success"`
	Code    string          `json:"code"`
	Reason  string          `json:"reason"`
	Data    json.RawMessage `json:"data"`
}

func call(t *testing.T, c *http.Client, method, url, lang string, body any) (*http.Response, envelope) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if lang != "" {
		req.Header.Set("Accept-Language", lang)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatalf("%s %s: response is not the JSON envelope: %v", method, url, err)
	}
	return resp, env
}

func loginBody(login, password string) map[string]string {
	return map[string]string{"login": login, "password": password}
}

func TestSignInFlow(t *testing.T) {
	e := setup(t)
	api := e.url + "/api/v1"
	c := client(t)

	// Health needs no session.
	resp, err := c.Get(e.url + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v %v", resp, err)
	}
	resp.Body.Close()

	// The login page lists the local provider, named in the requested language.
	resp, env := call(t, c, "GET", api+"/auth/providers", "ru", nil)
	var providers []auth.Provider
	json.Unmarshal(env.Data, &providers)
	if resp.StatusCode != 200 || len(providers) != 1 || providers[0].Code != "local" || providers[0].Name != "Логин и пароль" {
		t.Fatalf("providers: %d %+v", resp.StatusCode, providers)
	}

	// No session yet.
	resp, env = call(t, c, "GET", api+"/me", "ru", nil)
	if resp.StatusCode != 401 || env.Code != "AUTH-NO-SESSION" || env.Reason != "Вход в систему не выполнен." {
		t.Fatalf("anonymous /me: %d %+v", resp.StatusCode, env)
	}

	// Malformed body.
	resp, env = call(t, c, "POST", api+"/auth/login", "", map[string]string{"login": e.login})
	if resp.StatusCode != 400 || env.Code != "ERR-BAD-REQUEST" {
		t.Fatalf("login without password: %d %+v", resp.StatusCode, env)
	}

	// Wrong password and unknown login give the same answer.
	resp, wrong := call(t, c, "POST", api+"/auth/login", "", loginBody(e.login, "wrong"))
	resp2, unknown := call(t, c, "POST", api+"/auth/login", "", loginBody("nobody", "wrong"))
	if resp.StatusCode != 401 || resp2.StatusCode != 401 || wrong.Code != unknown.Code || wrong.Reason != unknown.Reason {
		t.Fatalf("wrong password %d %+v / unknown login %d %+v", resp.StatusCode, wrong, resp2.StatusCode, unknown)
	}
	if len(resp.Cookies()) != 0 {
		t.Fatal("failed login set a cookie")
	}

	// Correct password; login is case-insensitive.
	resp, env = call(t, c, "POST", api+"/auth/login", "", loginBody(strings.ToLower(e.login), e.password))
	if resp.StatusCode != 200 || !env.Success {
		t.Fatalf("login: %d %+v", resp.StatusCode, env)
	}
	cookies := resp.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("want one cookie, got %d", len(cookies))
	}
	ck := cookies[0]
	if !ck.HttpOnly || !ck.Secure || ck.SameSite != http.SameSiteStrictMode || ck.Path != "/" || ck.MaxAge != 3600 {
		t.Fatalf("session cookie attributes: %+v", ck)
	}
	if strings.Contains(string(env.Data), ck.Value) {
		t.Fatal("session token leaked into the response body")
	}

	// Only the hash of the token is stored.
	var stored int
	e.pool.QueryRow(context.Background(),
		`select count(*) from auth_session where encode(token_hash, 'escape') = $1`, ck.Value).Scan(&stored)
	if stored != 0 {
		t.Fatal("raw session token is stored in the database")
	}

	// /me returns the person and the role.
	resp, env = call(t, c, "GET", api+"/me", "", nil)
	var me auth.Principal
	json.Unmarshal(env.Data, &me)
	if resp.StatusCode != 200 || me.Login != e.login || me.FullName != "Test Admin" || me.Locale != "uz" ||
		len(me.Roles) != 1 || me.Roles[0].Role != auth.RoleAdmin || me.Roles[0].ScopeUnitID != nil {
		t.Fatalf("/me: %d %+v", resp.StatusCode, me)
	}
	if strings.Contains(string(env.Data), "password") || strings.Contains(string(env.Data), "argon2") {
		t.Fatalf("/me exposes password data: %s", env.Data)
	}

	// Another browser has no session.
	other := client(t)
	if resp, _ := call(t, other, "GET", api+"/me", "", nil); resp.StatusCode != 401 {
		t.Fatalf("second client without cookie: %d", resp.StatusCode)
	}

	// Logout ends the session on the server, not just in the browser.
	if resp, _ := call(t, c, "POST", api+"/auth/logout", "", nil); resp.StatusCode != 200 {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	stolen := client(t)
	u, _ := url.Parse(e.url)
	stolen.Jar.SetCookies(u, []*http.Cookie{{Name: ck.Name, Value: ck.Value, Path: "/", Secure: true}})
	if resp, _ := call(t, stolen, "GET", api+"/me", "", nil); resp.StatusCode != 401 {
		t.Fatalf("token still works after logout: %d", resp.StatusCode)
	}

	// Unknown API path uses the envelope too.
	resp, env = call(t, c, "GET", api+"/nope", "uz-Cyrl", nil)
	if resp.StatusCode != 404 || env.Code != "ERR-NOT-FOUND" || env.Reason != "Маълумот топилмади." {
		t.Fatalf("404: %d %+v", resp.StatusCode, env)
	}

	// Audit trail of the above.
	rows, _ := e.pool.Query(context.Background(), `select action from audit_log order by id`)
	actions, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	want := "ADMIN_BOOTSTRAP,LOGIN_FAILED,LOGIN_FAILED,LOGIN,LOGOUT"
	if got := strings.Join(actions, ","); got != want {
		t.Fatalf("audit log:\n got %s\nwant %s", got, want)
	}
}

func TestLockoutAfterFailedAttempts(t *testing.T) {
	e := setup(t)
	api := e.url + "/api/v1"
	c := client(t)

	for i := 1; i <= 3; i++ { // MaxFailedLogins = 3
		if resp, _ := call(t, c, "POST", api+"/auth/login", "", loginBody(e.login, "wrong")); resp.StatusCode != 401 {
			t.Fatalf("attempt %d: %d", i, resp.StatusCode)
		}
	}
	// Locked now — even the correct password is refused, with the wait time.
	resp, env := call(t, c, "POST", api+"/auth/login", "uz", loginBody(e.login, e.password))
	if resp.StatusCode != http.StatusLocked || env.Code != "AUTH-LOCKED" || !strings.Contains(env.Reason, "10 daqiqadan") {
		t.Fatalf("locked login: %d %+v", resp.StatusCode, env)
	}

	// After the lock passes the person can sign in again.
	if _, err := e.pool.Exec(context.Background(),
		`update employee set locked_until = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if resp, _ := call(t, c, "POST", api+"/auth/login", "", loginBody(e.login, e.password)); resp.StatusCode != 200 {
		t.Fatalf("login after lock expired: %d", resp.StatusCode)
	}
}

func TestSessionStopsWorkingWhenAccessIsWithdrawn(t *testing.T) {
	e := setup(t)
	api := e.url + "/api/v1"
	ctx := context.Background()

	signIn := func() *http.Client {
		c := client(t)
		if resp, _ := call(t, c, "POST", api+"/auth/login", "", loginBody(e.login, e.password)); resp.StatusCode != 200 {
			t.Fatalf("login: %d", resp.StatusCode)
		}
		return c
	}
	status := func(c *http.Client) int {
		resp, _ := call(t, c, "GET", api+"/me", "", nil)
		return resp.StatusCode
	}

	// Saved language is used when the browser asks for none we support.
	c := signIn()
	e.pool.Exec(ctx, `update employee set locale = 'ru'`)
	resp, env := call(t, c, "GET", api+"/nope", "en-US", nil)
	if resp.StatusCode != 404 || env.Reason != "Данные не найдены." {
		t.Fatalf("saved locale not used: %+v", env)
	}

	// Expired session.
	e.pool.Exec(ctx, `update auth_session set expires_at = now() - interval '1 second'`)
	if s := status(c); s != 401 {
		t.Fatalf("expired session: %d", s)
	}

	// Revoked by an administrator.
	c = signIn()
	e.pool.Exec(ctx, `update auth_session set revoked_at = now() where revoked_at is null`)
	if s := status(c); s != 401 {
		t.Fatalf("revoked session: %d", s)
	}

	// Person left the organisation: live session dies and sign-in is refused.
	c = signIn()
	e.pool.Exec(ctx, `update employee set status = 'LEFT'`)
	if s := status(c); s != 401 {
		t.Fatalf("session of a person who left: %d", s)
	}
	if resp, _ := call(t, client(t), "POST", api+"/auth/login", "", loginBody(e.login, e.password)); resp.StatusCode != 401 {
		t.Fatalf("login of a person who left: %d", resp.StatusCode)
	}
	e.pool.Exec(ctx, `update employee set status = 'ACTIVE'`)

	// Local login switched off for the installation.
	e.pool.Exec(ctx, `update auth_provider set enabled = false where code = 'local'`)
	resp, env = call(t, client(t), "POST", api+"/auth/login", "", loginBody(e.login, e.password))
	if resp.StatusCode != 403 || env.Code != "AUTH-LOCAL-DISABLED" {
		t.Fatalf("login with local provider disabled: %d %+v", resp.StatusCode, env)
	}
}

func TestRoleValidityPeriod(t *testing.T) {
	e := setup(t)
	api := e.url + "/api/v1"
	ctx := context.Background()
	c := client(t)
	call(t, c, "POST", api+"/auth/login", "", loginBody(e.login, e.password))

	roles := func() []string {
		_, env := call(t, c, "GET", api+"/me", "", nil)
		var me auth.Principal
		json.Unmarshal(env.Data, &me)
		out := []string{}
		for _, r := range me.Roles {
			out = append(out, r.Role)
		}
		return out
	}
	var id int64
	e.pool.QueryRow(ctx, `select id from employee`).Scan(&id)
	e.pool.Exec(ctx, `insert into role_assignment (employee_id, role, valid_to) values ($1, 'GIVER', edo_today() - 1)`, id)
	e.pool.Exec(ctx, `insert into role_assignment (employee_id, role, valid_from) values ($1, 'HEAD', edo_today() + 1)`, id)
	e.pool.Exec(ctx, `insert into role_assignment (employee_id, role, valid_from, valid_to) values ($1, 'EXECUTOR', edo_today(), edo_today())`, id)
	if got := strings.Join(roles(), ","); got != "ADMIN,EXECUTOR" {
		t.Fatalf("roles = %s, want only those valid today (ADMIN,EXECUTOR)", got)
	}
}

func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}
