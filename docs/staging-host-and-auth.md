# EDO backend — staging host and sign-in

## 1. Host

| What | Address |
|---|---|
| Base (through the gateway) | `https://stg-operator.urban.uz/api/edo-api` |
| API | `https://stg-operator.urban.uz/api/edo-api/api/v1/...` |
| Health | `https://stg-operator.urban.uz/api/edo-api/healthz` → `{"status":"up","version":"0.1.0"}` |
| Container (directly, internal network) | `http://172.24.60.33:10021` — Swarm service `stg-edo-backend_edo-backend`, network `gnk_apps` |
| Database | `council_applications_db` on `172.24.61.11:5432`, schema **`edo`** (concil's tables stay in `public`) |
| Profile | `APP_PROFILE=Staging` → `edo-backend/configs/application-Staging.yml` |

The gateway removes the `/api/edo-api` prefix. Every path in `docs/api-reference.md` (`/api/v1/...`, `/healthz`) goes after it unchanged.

Deploy: a push to `master` of `urban/backend/urbanlab-edo` runs GitLab CI.
1. `edo-backend-build` builds the image from `deploy/Dockerfile` and pushes it to `$DOCKER_REGISTRY`.
2. `edo-backend-deploy-staging` runs `docker stack deploy` on `runner@172.24.60.33` (stack `stg-edo-backend`, host port 10021).

`edo-backend-stop-staging` (manual) removes the stack.

The frontend is not deployed to staging yet. Only the API is on this host.

## 2. Sign-in methods

The API accepts three ways of signing in, checked in this order on every request:

| # | How the request carries it | Who uses it |
|---|---|---|
| 1 | `Authorization: Bearer <urban.uz access token>` | the urban frontends, Swagger, scripts |
| 2 | cookie **`edo_session`** (EDO's own session, from the login/password form) | the administrator |
| 3 | cookie **`urban_at`** (the urban.uz access token, shared by the urban services on the host) | anyone signed in to urban.uz |

A Bearer header wins over both cookies.

Requests without any of them are anonymous. Public routes (`/auth/*`, `/healthz`) still work. Everything else answers `401 AUTH-NO-SESSION`.

### 2.1 urban.uz SSO (same as urban-operator-api, urban-concil-application-api)

user-api is the shared SSO. People sign in there with E-imzo. EDO never sees the key.

```
browser ──► stg-auth.urban.uz  /oauth/authorize?client_id=2865&redirect_uri=…&response_type=code
        ◄── redirect_uri?code=…
EDO     ──► user-api /v1/oauth/token?client_id&client_secret&grant_type=authorization_code&code   → access_token
EDO     ──► user-api /oauth/account   (Authorization: Bearer <token>, App-Client-Id: 2865)       → account (pinfl, name…)
EDO     ──► user-api /logout-application (same headers)                                          → ends the SSO session
```

- **Token check.** Each token is checked at `/oauth/account`, and the answer is trusted for **30 s** (`cache-ttl`).
- **Single sign-on.** `urban_at` has `Path=/`, is HttpOnly and has `SameSite=Strict` on `stg-operator.urban.uz`. So **a person signed in to the operator app is signed in to EDO too**, with no extra step. The same applies the other way round.
- **Matching the person.** The account is matched to an **active EDO employee by PINFL (JShShIR)**. Units are managed in EDO. Nobody is created automatically.
  - If no active employee has that PINFL, the answer is `403 AUTH-NOT-REGISTERED`.
  - If the account has no PINFL, it is refused the same way.
- **Roles from urban.uz.** See §2.3.
- **Stale cookie.** A stale `urban_at` cookie is cleared (`Set-Cookie: urban_at=; Max-Age=0`) and the request continues anonymous.
- **Outage.** If user-api cannot be reached, the answer is `503 AUTH-SSO-UNAVAILABLE`, not "signed out".

### 2.2 Login and password (administrator)

`POST /api/v1/auth/login` with `{"login","password"}` sets `edo_session` (HttpOnly, SameSite=Strict, 12 h). This is how `admin` signs in.

Per `docs/employee-roles-spec.md` §5.6 (not implemented yet), password login will be limited to ADMIN.

### 2.3 Roles from urban.uz

The SSO administrator gives each person one of these roles in user-api (client 2865):

| urban.uz role | EDO role (staff form) | Stored in `role_assignment` |
|---|---|---|
| `EDO_ADMIN` | Administrator | ADMIN |
| `EDO_NAZORATCHI` | Nazoratchi (gives tasks) | GIVER |
| `EDO_RAIS_ORINBOSARI` | Rais o'rinbosari | EXECUTOR + HEAD of the person's own bo'lim |
| `EDO_IJROCHI` | Ijrochi | EXECUTOR |

- **When it is copied.** The role is copied whenever EDO fetches the account from user-api: at sign-in, then at most once per `cache-ttl` (30 s). It is not copied on every request.
- **Only source.** While the urban.uz sign-in is on, roles come only from here. The staff form doesn't set them, and `role`/`userRoles` in `POST`/`PATCH /employees` are ignored. An account with no `EDO_*` role loses every role in EDO and gets `403 AUTH-NO-ROLE`. The password-only `admin` is the exception: it keeps its ADMIN role.
- **Several roles.** Every `EDO_*` role of the account is copied. For example `EDO_NAZORATCHI` + `EDO_IJROCHI` gives GIVER + EXECUTOR rows. Case and a `ROLE_` prefix are ignored, and roles of other services are skipped.
- **The staff form.** It shows the roles read-only. Everything else (name, phone, bo'lim) is edited in EDO, and after a move a deputy's HEAD scope follows the new bo'lim. A person synced from urban.uz is marked `roleSource: "URBAN"`.
- **Before the first sign-in.** A new person has no roles yet, so they can't be picked as an executor until they have signed in once.
- **Side effects of a change.** These are the same as in the staff form:
  - A non-administrator loses their password, and their login becomes their PINFL.
  - Someone who becomes an administrator or nazoratchi has their open tasks flagged for the giver to reassign (NTF-13).
  - The change is written to the audit log as `ORG_CHANGED` with `source: "urban"`.
- **Last administrator.** The last active administrator is never demoted this way. The change is skipped and a warning is logged.

### 2.4 Frontends on another origin

`cors.allowed-origins` lists the origins allowed to call the API with credentials. This is the same list as concil: `localhost:3000`, `127.0.0.1:3000`, `localhost:3001`, `localhost:5173` and `https://*.urban.uz`.

A frontend on `localhost` does not get the `urban_at` cookie of `stg-operator.urban.uz`, because the cookie has SameSite=Strict. So it takes `access_token` from the `/auth/ticket` answer and sends it as `Authorization: Bearer`.

## 3. Endpoints

| Method and path | Auth | What it does |
|---|---|---|
| `GET /api/v1/auth/providers` | public | Sign-in methods for the login page: `{"code":"local","type":"LOCAL"}` and, when SSO is on, `{"code":"urban","type":"URBAN_SSO","name":"urban.uz orqali kirish"}` |
| `POST /api/v1/auth/login` | public | Login + password → `edo_session` cookie, body = the person (`id, fullName, login, locale, roles`) |
| `GET /api/v1/auth/login/urban?returnTo=/tasks/15` | public | **Server-run redirect**: 302 to the SSO page; remembers `returnTo` |
| `GET /api/v1/auth/callback/urban?code=…` | public | Where the SSO sends the browser back: code → token → `urban_at` cookie → 302 to `returnTo`. On error, 302 to `/login?error=<code>` |
| `GET /api/v1/auth/ticket/{code}` | public | **Frontend-run redirect** (as in operator/concil): code → token → `urban_at` cookie (6 h). Body: `{access_token, token_type, expires_in, refresh_token?, user: {id, fullName, login, locale, roles}}` |
| `GET /api/v1/me` | signed in | The signed-in person and roles |
| `POST /api/v1/auth/logout` (also `GET`) | — | Ends `edo_session`; if an urban token is present, also calls user-api logout and clears `urban_at` |

Errors use the usual envelope `{"success":false,"code":…,"reason":…}`:

| Status | Code | When |
|---|---|---|
| 401 | `AUTH-NO-SESSION` | no sign-in, or a Bearer token user-api does not accept |
| 401 | `AUTH-SSO-FAILED` | user-api refused the sign-in code: it was wrong, used or expired, or the client secret is missing or wrong. The log line `urban sso refused the sign-in code` gives user-api's status, its answer, and `secretSet` |
| 403 | `AUTH-NOT-REGISTERED` | signed in at urban.uz, but no active EDO employee with that PINFL |
| 403 | `AUTH-NO-ROLE` | an EDO employee, but the urban.uz account has no `EDO_*` role |
| 403 | `AUTH-FORBIDDEN` | signed in, but the role does not allow it |
| 503 | `AUTH-SSO-UNAVAILABLE` | user-api cannot be reached |

## 4. Examples

```bash
B=https://stg-operator.urban.uz/api/edo-api/api/v1

# with a token from another urban service
curl -H "Authorization: Bearer $TOKEN" $B/me

# frontend-run flow: after the SSO redirected back with ?code=…
curl -c jar -b jar $B/auth/ticket/$CODE
curl -b jar $B/me

# administrator
curl -c jar -H 'Content-Type: application/json' -d '{"login":"admin","password":"…"}' $B/auth/login
```

A frontend on the same host needs nothing special. It calls the API with `credentials: 'include'`, and the `urban_at` cookie set by any urban service goes along. To start a sign-in, send the browser to `/api/edo-api/api/v1/auth/login/urban?returnTo=<page>`.

## 5. Configuration

The `auth.urban-sso` block is in `configs/application.yml`; staging values are in `configs/application-Staging.yml`. An environment variable always wins.

| Key | Env | Staging |
|---|---|---|
| `enabled` | `AUTH_URBAN_SSO_ENABLED` | `true` (base: `false`) |
| `authorize-uri` | `AUTH_URBAN_SSO_AUTHORIZE_URI` | `https://stg-auth.urban.uz/api/user-api/v1/oauth/authorize` (opened by the browser) |
| `token-uri` | `AUTH_URBAN_SSO_TOKEN_URI` | `http://172.24.60.33:31091/user-api/v1/oauth/token` |
| `account-uri` | `AUTH_URBAN_SSO_ACCOUNT_URI` | `http://172.24.60.33:31091/user-api/oauth/account` |
| `logout-uri` | `AUTH_URBAN_SSO_LOGOUT_URI` | `http://172.24.60.33:31091/user-api/logout-application` |
| `client-id` | `AUTH_URBAN_SSO_CLIENT_ID` | `2865` (the urban services' client) |
| `client-secret` | `AUTH_URBAN_SSO_CLIENT_SECRET` | in `application-Staging.yml`, the same value as problem-buildings-api and urban-planning-api |
| `client-id-header-name` | — | `App-Client-Id` |
| `redirect-uri` | `AUTH_URBAN_SSO_REDIRECT_URI` | `https://stg-operator.urban.uz/api/edo-api/api/v1/auth/callback/urban` |
| `timeout` / `cache-ttl` | — | `10s` / `30s` |
| `cookie.name` / `cookie.expiration` | — | `urban_at` / `6h` |
| `cookie.secure` | `URBAN_AUTH_COOKIE_SECURE` | `true` (`false` only on a local http stand) |
| `allow-bearer-header` | `URBAN_AUTH_ALLOW_BEARER_HEADER` | `true` |

An empty environment variable still overrides a yml value. So the deploy passes no `AUTH_URBAN_SSO_CLIENT_SECRET`.

## 6. Before people can sign in through urban.uz

1. **PINFL.** Fill in each person's **JShShIR** in Boshqaruv → Xodimlar. Without it, they get `AUTH-NOT-REGISTERED`.
2. **Redirect address.** Make sure user-api allows `https://stg-operator.urban.uz/api/edo-api/api/v1/auth/callback/urban` as a redirect address for client 2865. This is needed only for the server-run redirect.

## 7. Code

| File | What it does |
|---|---|
| `internal/auth/urban.go` | user-api client (account, token exchange, logout), token cache, PINFL matching |
| `internal/auth/urban_roles.go` | EDO_* roles → `role_assignment`, `employee.role_source` (migration 00013) |
| `internal/auth/urban_http.go` | `urban_at` cookie, `/auth/ticket`, `/auth/login/urban`, `/auth/callback/urban` |
| `internal/auth/http.go` | middleware order (Bearer → `edo_session` → `urban_at`), logout |
| `internal/config/config.go` | the `UrbanSSO` settings |
| `internal/server/urban_test.go`, `urban_roles_test.go` | tests against a fake user-api |
