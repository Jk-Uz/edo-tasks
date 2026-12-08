package server_test

// Sign-in through outside providers, against fake providers that speak the real protocols:
// a fake UrbanLab SSO and a fake OpenID Connect issuer that signs real ID tokens.

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"edo-backend/internal/auth"
	"edo-backend/internal/secret"
)

// withSSO gives the installation a secret key and lets the service reach test servers.
func withSSO(e *env) {
	key := make([]byte, 32)
	rand.Read(key)
	box, err := secret.New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		panic(err)
	}
	e.box = box
	e.providerHTTP = &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}, // test servers only
	}
}

// browser is a client that keeps cookies and does not follow redirects, so each step can be checked.
func browser(t *testing.T) *http.Client {
	c := client(t)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func get(t *testing.T, c *http.Client, u string) *http.Response {
	t.Helper()
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func location(t *testing.T, resp *http.Response) *url.URL {
	t.Helper()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("status %d, want a redirect", resp.StatusCode)
	}
	u, err := url.Parse(resp.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func adminClient(t *testing.T, e *env) *http.Client {
	t.Helper()
	c := client(t)
	if resp, _ := call(t, c, "POST", e.url+"/api/v1/auth/login", "", loginBody(e.login, e.password)); resp.StatusCode != 200 {
		t.Fatalf("admin login: %d", resp.StatusCode)
	}
	return c
}

func addEmployee(t *testing.T, e *env, name, login, pinfl, email string) int64 {
	t.Helper()
	var id int64
	err := e.pool.QueryRow(context.Background(),
		`insert into employee (full_name, login, pinfl, email) values ($1, $2, nullif($3, ''), nullif($4, '')) returning id`,
		name, login, pinfl, email).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func auditActions(t *testing.T, e *env) string {
	t.Helper()
	rows, _ := e.pool.Query(context.Background(), `select action from audit_log order by id`)
	var out []string
	for rows.Next() {
		var a string
		rows.Scan(&a)
		out = append(out, a)
	}
	return strings.Join(out, ",")
}

// ---------- fake UrbanLab SSO ----------

type fakeUrban struct {
	srv *httptest.Server
	mu  sync.Mutex
	// code → pinfl of the person who "signed in with E-imzo"
	codes   map[string]string
	tokens  map[string]string // access token → pinfl
	logouts []string
	down    bool
	roles   map[string]any // pinfl → the account's "roles"; default: roles of other services only
}

const urbanClientID, urbanClientSecret = "2865", "urban-test-secret"

func newFakeUrban(t *testing.T) *fakeUrban {
	f := &fakeUrban{codes: map[string]string{}, tokens: map[string]string{}, roles: map[string]any{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		q := r.URL.Query()
		if f.down {
			w.WriteHeader(503)
			return
		}
		pinfl, ok := f.codes[q.Get("code")]
		if !ok || q.Get("client_id") != urbanClientID || q.Get("client_secret") != urbanClientSecret ||
			q.Get("grant_type") != "authorization_code" {
			w.WriteHeader(400)
			return
		}
		delete(f.codes, q.Get("code")) // one-time
		tok := "at-" + randomHex(8)
		f.tokens[tok] = pinfl
		json.NewEncoder(w).Encode(map[string]any{"access_token": tok, "token_type": "Bearer", "expires_in": 21600})
	})
	authed := func(r *http.Request) (string, bool) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		pinfl, ok := f.tokens[tok]
		return tok, ok && r.Header.Get("App-Client-Id") == urbanClientID && pinfl != ""
	}
	mux.HandleFunc("GET /oauth/account", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		tok, ok := authed(r)
		if !ok {
			w.WriteHeader(401)
			return
		}
		var roles any = []string{"admin", "AGS_LEAD", "EDO_NAZORATCHI"} // EDO_*: the urban.uz role in EDO
		if r, ok := f.roles[f.tokens[tok]]; ok {
			roles = r
		}
		json.NewEncoder(w).Encode(map[string]any{
			"userLegacyId": "legacy-1", "pinfl": f.tokens[tok], "username": "u" + f.tokens[tok],
			"name": "KARIMOV ALISHER", "roles": roles, "organizationName": "Urban Lab",
		})
	})
	mux.HandleFunc("GET /logout-application", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		tok, ok := authed(r)
		if !ok {
			w.WriteHeader(401)
			return
		}
		f.logouts = append(f.logouts, tok)
		delete(f.tokens, tok)
		json.NewEncoder(w).Encode(map[string]any{"data": true})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// signIn plays the person signing in on the SSO page; the SSO would then redirect with this code.
func (f *fakeUrban) signIn(pinfl string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	code := "code-" + randomHex(6)
	f.codes[code] = pinfl
	return code
}

func (f *fakeUrban) config(extra map[string]any) map[string]any {
	cfg := map[string]any{
		"driver":        "urbansso",
		"authorize_uri": f.srv.URL + "/oauth/authorize",
		"token_uri":     f.srv.URL + "/oauth/token",
		"account_uri":   f.srv.URL + "/oauth/account",
		"logout_uri":    f.srv.URL + "/logout-application",
		"client_id":     urbanClientID,
		"client_secret": urbanClientSecret,
		"auto_link":     "pinfl",
	}
	for k, v := range extra {
		cfg[k] = v
	}
	return cfg
}

func createProvider(t *testing.T, e *env, admin *http.Client, code, typ string, cfg map[string]any) auth.ProviderAdmin {
	t.Helper()
	resp, env := call(t, admin, "POST", e.url+"/api/v1/admin/auth-providers/", "", map[string]any{
		"code": code, "type": typ, "displayName": map[string]string{"uz": "Tashqi kirish", "ru": "Внешний вход"}, "config": cfg,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("create provider: %d %+v", resp.StatusCode, env)
	}
	var p auth.ProviderAdmin
	json.Unmarshal(env.Data, &p)
	return p
}

func TestUrbanLabSSO(t *testing.T) {
	e := setup(t, withSSO)
	api := e.url + "/api/v1"
	sso := newFakeUrban(t)
	admin := adminClient(t, e)
	ctx := context.Background()

	p := createProvider(t, e, admin, "urban", "CUSTOM", sso.config(nil))
	if p.CallbackURL != api+"/auth/callback/urban" {
		t.Fatalf("callback URL to register at the SSO: %q", p.CallbackURL)
	}
	// The client secret is never returned and is not stored readable.
	if p.Config["client_secret"] != "********" {
		t.Fatalf("secret returned by the API: %v", p.Config["client_secret"])
	}
	var stored string
	e.pool.QueryRow(ctx, `select config ->> 'client_secret' from auth_provider where code = 'urban'`).Scan(&stored)
	if !strings.HasPrefix(stored, "enc:v1:") || strings.Contains(stored, urbanClientSecret) {
		t.Fatalf("secret is stored unencrypted: %q", stored)
	}

	// The login page now offers both ways in.
	_, env := call(t, client(t), "GET", api+"/auth/providers", "ru", nil)
	var offered []auth.Provider
	json.Unmarshal(env.Data, &offered)
	if len(offered) != 2 || offered[1].Code != "urban" || offered[1].Name != "Внешний вход" {
		t.Fatalf("providers on the login page: %+v", offered)
	}

	const pinfl = "31234567890123"
	employeeID := addEmployee(t, e, "Karimov Alisher", "karimov.a", pinfl, "")
	e.pool.Exec(ctx, `insert into role_assignment (employee_id, role) values ($1, 'EXECUTOR')`, employeeID)

	// 1. Start: the browser is sent to the SSO with our client id and callback address.
	b := browser(t)
	to := location(t, get(t, b, api+"/auth/login/urban?returnTo=/tasks/15"))
	q := to.Query()
	if !strings.HasPrefix(to.String(), sso.srv.URL+"/oauth/authorize?") || q.Get("client_id") != urbanClientID ||
		q.Get("redirect_uri") != api+"/auth/callback/urban" || q.Get("response_type") != "code" || q.Get("state") == "" {
		t.Fatalf("authorize redirect: %s", to)
	}
	if strings.Contains(to.String(), urbanClientSecret) {
		t.Fatal("client secret sent to the browser")
	}

	// 2. The person signs in at the SSO, which sends the browser back with a code.
	//    This SSO does not return our state, so none is sent.
	code := sso.signIn(pinfl)
	resp := get(t, b, api+"/auth/callback/urban?code="+code)
	if to := location(t, resp); to.String() != "/tasks/15" {
		t.Fatalf("after sign-in the browser goes to %s, want /tasks/15", to)
	}

	// 3. Signed in as our employee, with OUR roles — the SSO's "admin" role gives nothing here.
	_, env = call(t, b, "GET", api+"/me", "", nil)
	var me auth.Principal
	json.Unmarshal(env.Data, &me)
	if me.EmployeeID != employeeID || me.Login != "karimov.a" || len(me.Roles) != 1 || me.Roles[0].Role != auth.RoleExecutor {
		t.Fatalf("/me after SSO: %+v", me)
	}
	if resp, _ := call(t, b, "GET", api+"/admin/auth-providers/", "", nil); resp.StatusCode != 403 {
		t.Fatalf("an SSO 'admin' reached the admin API: %d", resp.StatusCode)
	}

	// The account is now linked, so the next sign-in does not depend on PINFL matching.
	var linked int
	e.pool.QueryRow(ctx, `select count(*) from employee_identity where employee_id = $1 and external_subject = $2`,
		employeeID, pinfl).Scan(&linked)
	if linked != 1 {
		t.Fatalf("identity links: %d", linked)
	}

	// 4. Logout ends the SSO session too, and the SSO token is erased from our database.
	if resp, _ := call(t, b, "POST", api+"/auth/logout", "", nil); resp.StatusCode != 200 {
		t.Fatalf("logout: %d", resp.StatusCode)
	}
	if len(sso.logouts) != 1 {
		t.Fatalf("SSO logout calls: %d, want 1", len(sso.logouts))
	}
	var tokensLeft int
	e.pool.QueryRow(ctx, `select count(*) from auth_session where provider_token is not null`).Scan(&tokensLeft)
	if tokensLeft != 0 {
		t.Fatal("provider token kept after logout")
	}

	// A code cannot be replayed, and a callback without a started sign-in is refused.
	b2 := browser(t)
	get(t, b2, api+"/auth/login/urban")
	if to := location(t, get(t, b2, api+"/auth/callback/urban?code="+code)); to.String() != "/login?error=AUTH-SSO-FAILED" {
		t.Fatalf("replayed code: %s", to)
	}
	fresh := sso.signIn(pinfl)
	if to := location(t, get(t, browser(t), api+"/auth/callback/urban?code="+fresh)); to.String() != "/login?error=AUTH-SSO-FAILED" {
		t.Fatalf("callback without a flow cookie: %s", to)
	}

	// Someone the administrator has not registered is refused, and that is audited.
	b3 := browser(t)
	get(t, b3, api+"/auth/login/urban")
	if to := location(t, get(t, b3, api+"/auth/callback/urban?code="+sso.signIn("39999999999999"))); to.String() != "/login?error=AUTH-NOT-REGISTERED" {
		t.Fatalf("unregistered person: %s", to)
	}
	if resp, _ := call(t, b3, "GET", api+"/me", "", nil); resp.StatusCode != 401 {
		t.Fatal("unregistered person got a session")
	}

	// A linked person who has left is refused as well.
	e.pool.Exec(ctx, `update employee set status = 'LEFT' where id = $1`, employeeID)
	b4 := browser(t)
	get(t, b4, api+"/auth/login/urban")
	if to := location(t, get(t, b4, api+"/auth/callback/urban?code="+sso.signIn(pinfl))); to.String() != "/login?error=AUTH-NOT-REGISTERED" {
		t.Fatalf("person who left: %s", to)
	}
	e.pool.Exec(ctx, `update employee set status = 'ACTIVE' where id = $1`, employeeID)

	// SSO down: a clear "try later", not a refusal.
	sso.down = true
	b5 := browser(t)
	get(t, b5, api+"/auth/login/urban")
	if to := location(t, get(t, b5, api+"/auth/callback/urban?code="+sso.signIn(pinfl))); to.String() != "/login?error=AUTH-SSO-UNAVAILABLE" {
		t.Fatalf("SSO down: %s", to)
	}
	sso.down = false

	// returnTo cannot send people to another site.
	b6 := browser(t)
	get(t, b6, api+"/auth/login/urban?returnTo=https://evil.example/")
	if to := location(t, get(t, b6, api+"/auth/callback/urban?code="+sso.signIn(pinfl))); to.String() != "/" {
		t.Fatalf("open redirect: %s", to)
	}

	want := "ADMIN_BOOTSTRAP,LOGIN,AUTH_PROVIDER_SAVED,IDENTITY_LINKED,LOGIN,LOGOUT," +
		"LOGIN_FAILED,LOGIN_FAILED,LOGIN_REFUSED,LOGIN_REFUSED,LOGIN"
	if got := auditActions(t, e); got != want {
		t.Fatalf("audit log:\n got %s\nwant %s", got, want)
	}
}

func TestWithoutAutoLinkOnlyLinkedAccountsGetIn(t *testing.T) {
	e := setup(t, withSSO)
	api := e.url + "/api/v1"
	sso := newFakeUrban(t)
	p := createProvider(t, e, adminClient(t, e), "urban", "CUSTOM", sso.config(map[string]any{"auto_link": ""}))

	const pinfl = "31234567890123"
	id := addEmployee(t, e, "Karimov Alisher", "karimov.a", pinfl, "")

	b := browser(t)
	get(t, b, api+"/auth/login/urban")
	if to := location(t, get(t, b, api+"/auth/callback/urban?code="+sso.signIn(pinfl))); to.String() != "/login?error=AUTH-NOT-REGISTERED" {
		t.Fatalf("unlinked account with auto-link off: %s", to)
	}
	// The administrator links the account; now it works.
	e.pool.Exec(context.Background(),
		`insert into employee_identity (employee_id, provider_id, external_subject) values ($1, $2, $3)`, id, p.ID, pinfl)
	get(t, b, api+"/auth/login/urban")
	if to := location(t, get(t, b, api+"/auth/callback/urban?code="+sso.signIn(pinfl))); to.String() != "/" {
		t.Fatalf("linked account: %s", to)
	}
}

// ---------- fake OpenID Connect issuer ----------

type fakeOIDC struct {
	srv    *httptest.Server
	key    *rsa.PrivateKey
	signer jose.Signer
	mu     sync.Mutex
	// code → what the issuer remembers about that authorization
	grants map[string]oidcGrant
	// knobs for negative tests
	wrongNonce, wrongAudience, expired bool
}

type oidcGrant struct {
	claims    map[string]any
	nonce     string
	challenge string // PKCE S256 challenge sent to the authorize endpoint
	redirect  string
}

const oidcClientID, oidcClientSecret = "edo-client", "oidc-test-secret"

func newFakeOIDC(t *testing.T) *fakeOIDC {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeOIDC{key: key, signer: signer, grants: map[string]oidcGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/authorize",
			"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/keys",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{
			{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		r.ParseForm()
		id, secret, basic := r.BasicAuth()
		if !basic {
			id, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		g, ok := f.grants[r.Form.Get("code")]
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !ok || id != oidcClientID || secret != oidcClientSecret || r.Form.Get("redirect_uri") != g.redirect ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		delete(f.grants, r.Form.Get("code"))

		claims := map[string]any{"nonce": g.nonce}
		for k, v := range g.claims {
			claims[k] = v
		}
		std := jwt.Claims{Issuer: f.srv.URL, Audience: jwt.Audience{oidcClientID},
			IssuedAt: jwt.NewNumericDate(time.Now()), Expiry: jwt.NewNumericDate(time.Now().Add(5 * time.Minute))}
		if f.wrongNonce {
			claims["nonce"] = "someone-elses-nonce"
		}
		if f.wrongAudience {
			std.Audience = jwt.Audience{"another-application"}
		}
		if f.expired {
			std.Expiry = jwt.NewNumericDate(time.Now().Add(-time.Hour))
		}
		idToken, err := jwt.Signed(f.signer).Claims(std).Claims(claims).Serialize()
		if err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"access_token": "at", "token_type": "Bearer", "expires_in": 300, "id_token": idToken})
	})
	f.srv = httptest.NewTLSServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// signIn plays the person signing in at the issuer after the redirect `to`, and returns
// the callback address the issuer would send the browser to.
func (f *fakeOIDC) signIn(t *testing.T, to *url.URL, claims map[string]any) string {
	t.Helper()
	q := to.Query()
	if !strings.HasPrefix(to.String(), f.srv.URL+"/authorize?") || q.Get("client_id") != oidcClientID ||
		q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
		q.Get("nonce") == "" || q.Get("state") == "" || !strings.Contains(q.Get("scope"), "openid") {
		t.Fatalf("authorize request: %s", to)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	code := "c-" + randomHex(6)
	f.grants[code] = oidcGrant{claims: claims, nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
	return fmt.Sprintf("%s?code=%s&state=%s", q.Get("redirect_uri"), code, url.QueryEscape(q.Get("state")))
}

func (f *fakeOIDC) config() map[string]any {
	return map[string]any{"issuer": f.srv.URL, "client_id": oidcClientID, "client_secret": oidcClientSecret, "auto_link": "email"}
}

func TestOIDC(t *testing.T) {
	e := setup(t, withSSO)
	api := e.url + "/api/v1"
	idp := newFakeOIDC(t)
	createProvider(t, e, adminClient(t, e), "corp", "OIDC", idp.config())
	employeeID := addEmployee(t, e, "Yusupova Dilnoza", "yusupova.d", "", "Yusupova.D@example.uz")

	begin := func() (*http.Client, *url.URL) {
		b := browser(t)
		return b, location(t, get(t, b, api+"/auth/login/corp?returnTo=/dashboard"))
	}
	person := map[string]any{"sub": "okta|42", "email": "yusupova.d@example.uz", "email_verified": true, "name": "Dilnoza"}

	// Happy path: PKCE, nonce and state all checked; matched by verified e-mail.
	b, to := begin()
	if dest := location(t, get(t, b, idp.signIn(t, to, person))); dest.String() != "/dashboard" {
		t.Fatalf("after OIDC sign-in: %s", dest)
	}
	_, env := call(t, b, "GET", api+"/me", "", nil)
	var me auth.Principal
	json.Unmarshal(env.Data, &me)
	if me.EmployeeID != employeeID {
		t.Fatalf("/me after OIDC: %+v", me)
	}

	refused := func(name string, b *http.Client, callback string, wantError string) {
		t.Helper()
		if dest := location(t, get(t, b, callback)); dest.String() != "/login?error="+wantError {
			t.Errorf("%s: redirected to %s, want error %s", name, dest, wantError)
		}
		if resp, _ := call(t, b, "GET", api+"/me", "", nil); resp.StatusCode != 401 {
			t.Errorf("%s: a session was opened", name)
		}
	}

	// Wrong state (an attacker's link opened in the victim's browser).
	b, to = begin()
	cb := idp.signIn(t, to, person)
	refused("tampered state", b, strings.Replace(cb, "state=", "state=x", 1), "AUTH-SSO-FAILED")

	// A callback from one browser's sign-in used in another browser.
	_, to = begin()
	other, _ := begin()
	refused("another browser's code", other, idp.signIn(t, to, person), "AUTH-SSO-FAILED")

	// ID token problems: replayed nonce, token for another application, expired token.
	for name, knob := range map[string]*bool{"wrong nonce": &idp.wrongNonce, "wrong audience": &idp.wrongAudience, "expired token": &idp.expired} {
		*knob = true
		b, to = begin()
		refused(name, b, idp.signIn(t, to, person), "AUTH-SSO-FAILED")
		*knob = false
	}

	// An unverified e-mail must not be used to pick an employee.
	b, to = begin()
	refused("unverified e-mail", b, idp.signIn(t, to, map[string]any{
		"sub": "okta|77", "email": "yusupova.d@example.uz", "email_verified": false}), "AUTH-NOT-REGISTERED")

	// A different account at the issuer with nobody matching here.
	b, to = begin()
	refused("unknown person", b, idp.signIn(t, to, map[string]any{
		"sub": "okta|99", "email": "stranger@example.uz", "email_verified": true}), "AUTH-NOT-REGISTERED")
}

func TestProviderAdministration(t *testing.T) {
	e := setup(t, withSSO)
	api := e.url + "/api/v1/admin/auth-providers/"
	admin := adminClient(t, e)
	sso := newFakeUrban(t)
	ctx := context.Background()

	// Only administrators.
	if resp, _ := call(t, client(t), "GET", api, "", nil); resp.StatusCode != 401 {
		t.Fatalf("anonymous: %d", resp.StatusCode)
	}

	bad := func(name string, body map[string]any) {
		t.Helper()
		resp, env := call(t, admin, "POST", api, "", body)
		if resp.StatusCode != 400 || env.Code != "ERR-VALIDATION" {
			t.Errorf("%s: %d %+v", name, resp.StatusCode, env)
		}
	}
	name := map[string]string{"uz": "Kirish"}
	bad("bad code", map[string]any{"code": "Bad Code", "type": "CUSTOM", "displayName": name, "config": sso.config(nil)})
	bad("local type", map[string]any{"code": "second-local", "type": "LOCAL", "displayName": name})
	bad("no uzbek name", map[string]any{"code": "x1", "type": "CUSTOM", "displayName": map[string]string{"ru": "Вход"}, "config": sso.config(nil)})
	bad("unknown driver", map[string]any{"code": "x2", "type": "CUSTOM", "displayName": name, "config": map[string]any{"driver": "nope"}})
	bad("missing secret", map[string]any{"code": "x3", "type": "CUSTOM", "displayName": name, "config": sso.config(map[string]any{"client_secret": ""})})
	bad("bad url", map[string]any{"code": "x4", "type": "OIDC", "displayName": name, "config": map[string]any{"issuer": "not a url", "client_id": "a", "client_secret": "b"}})
	bad("bad auto_link", map[string]any{"code": "x5", "type": "CUSTOM", "displayName": name, "config": sso.config(map[string]any{"auto_link": "phone"})})
	bad("saml", map[string]any{"code": "x6", "type": "SAML2", "displayName": name, "config": map[string]any{}})

	p := createProvider(t, e, admin, "urban", "CUSTOM", sso.config(nil))
	bad("duplicate code", map[string]any{"code": "urban", "type": "CUSTOM", "displayName": name, "config": sso.config(nil)})

	// Editing the configuration without retyping the secret keeps the stored secret.
	cfg := sso.config(map[string]any{"client_secret": "********", "client_id_header": "App-Client-Id"})
	resp, env := call(t, admin, "PATCH", api+fmt.Sprint(p.ID), "", map[string]any{"config": cfg})
	if resp.StatusCode != 200 {
		t.Fatalf("update: %d %+v", resp.StatusCode, env)
	}
	const pinfl = "31234567890123"
	addEmployee(t, e, "Karimov Alisher", "karimov.a", pinfl, "")
	b := browser(t)
	get(t, b, e.url+"/api/v1/auth/login/urban")
	if to := location(t, get(t, b, e.url+"/api/v1/auth/callback/urban?code="+sso.signIn(pinfl))); to.String() != "/" {
		t.Fatalf("sign-in after an edit that kept the secret: %s", to)
	}

	// A provider that has been used cannot be deleted, only disabled.
	resp, env = call(t, admin, "DELETE", api+fmt.Sprint(p.ID), "", nil)
	if resp.StatusCode != 409 || env.Code != "ERR-CONFLICT" {
		t.Fatalf("delete used provider: %d %+v", resp.StatusCode, env)
	}
	if resp, _ := call(t, admin, "PATCH", api+fmt.Sprint(p.ID), "", map[string]any{"enabled": false}); resp.StatusCode != 200 {
		t.Fatalf("disable: %d", resp.StatusCode)
	}
	if to := location(t, get(t, browser(t), e.url+"/api/v1/auth/login/urban")); to.String() != "/login?error=AUTH-PROVIDER-NOT-FOUND" {
		t.Fatalf("sign-in through a disabled provider: %s", to)
	}

	// The last enabled provider cannot be switched off: nobody could sign in any more.
	var localID int64
	e.pool.QueryRow(ctx, `select id from auth_provider where code = 'local'`).Scan(&localID)
	resp, env = call(t, admin, "PATCH", api+fmt.Sprint(localID), "", map[string]any{"enabled": false})
	if resp.StatusCode != 409 || env.Code != "AUTH-LAST-PROVIDER" {
		t.Fatalf("disable last provider: %d %+v", resp.StatusCode, env)
	}
	var stillEnabled bool
	e.pool.QueryRow(ctx, `select enabled from auth_provider where code = 'local'`).Scan(&stillEnabled)
	if !stillEnabled {
		t.Fatal("the refused change was saved anyway")
	}
	if resp, _ := call(t, admin, "DELETE", api+fmt.Sprint(localID), "", nil); resp.StatusCode != 400 {
		t.Fatalf("delete local provider: %d", resp.StatusCode)
	}

	// An unused provider can be deleted.
	unused := createProvider(t, e, admin, "spare", "CUSTOM", sso.config(nil))
	if resp, _ := call(t, admin, "DELETE", api+fmt.Sprint(unused.ID), "", nil); resp.StatusCode != 200 {
		t.Fatalf("delete unused provider: %d", resp.StatusCode)
	}
}

func TestSSOWithoutSecretKey(t *testing.T) {
	e := setup(t) // no key configured
	admin := adminClient(t, e)
	resp, env := call(t, admin, "POST", e.url+"/api/v1/admin/auth-providers/", "", map[string]any{
		"code": "urban", "type": "CUSTOM", "displayName": map[string]string{"uz": "Kirish"},
		"config": map[string]any{"driver": "urbansso"},
	})
	if resp.StatusCode != 503 || env.Code != "AUTH-SSO-NOT-CONFIGURED" {
		t.Fatalf("create provider without a secret key: %d %+v", resp.StatusCode, env)
	}
	if to := location(t, get(t, browser(t), e.url+"/api/v1/auth/login/urban")); to.String() != "/login?error=AUTH-SSO-NOT-CONFIGURED" {
		t.Fatalf("SSO login without a secret key: %s", to)
	}
}
