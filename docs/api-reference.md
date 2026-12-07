# EDO "Topshiriqlar" — Backend API reference

This is the HTTP API of `edo-backend`, the Go service behind the task-control module
(Topshiriqlar nazorati). The service handles the organisation structure, tasks and their
executors, recurring series, the dashboard and reports, notifications and administration.

Every endpoint in this document was taken from the router and the handlers in
`edo-backend/internal/*`. If the code and this document ever disagree, the code is right.

## Contents

- [1. General conventions](#1-general-conventions)
- [2. Authentication, settings and supporting endpoints](#2-authentication-settings-and-supporting-endpoints)
- [3. Organisation structure](#3-organisation-structure)
- [4. Tasks](#4-tasks)
- [5. Dashboard and reports](#5-dashboard-and-reports)
- [Endpoint index](#endpoint-index)

## 1. General conventions

### 1.1 Base URL and transport

| Item | Value |
|---|---|
| API prefix | `/api/v1` (all endpoints below, unless marked otherwise) |
| Health check | `GET /healthz`, outside the prefix and without a session |
| Request body | `application/json; charset=utf-8`, at most **1 MB** (uploads use `multipart/form-data`, see *Files*) |
| Response body | `application/json; charset=utf-8`, except file downloads and `.xlsx` reports |
| IDs | positive 64-bit integers. A non-numeric or non-positive id in the path returns `404 ERR-NOT-FOUND` |
| Dates | `yyyy-MM-dd` for calendar dates (due dates, document dates). Timestamps are RFC 3339 |
| Time zone | business dates use Tashkent time (GMT+5, no DST) |

### 1.2 Response envelope

Every JSON response, success or failure, has the same envelope. The frontend reads every
endpoint the same way:

```json
{
  "success": true,
  "timestamp": "09.11.2026 14:05:00",
  "data": { },
  "paging": { "page": 0, "size": 20, "total": 134 },
  "reason": "localized message",
  "code": "ERR-VALIDATION",
  "totalCount": 134
}
```

| Field | Type | When present |
|---|---|---|
| `success` | boolean | always |
| `timestamp` | string | always; server time as `dd.MM.yyyy HH:mm:ss`, GMT+5 |
| `data` | any | on success; left out when the handler returns nothing |
| `paging` | object | only on paged lists: `page` (0-based), `size`, `total` |
| `totalCount` | integer | always; equals `paging.total` on paged lists, otherwise `0` |
| `reason` | string | on failure: the message in the request language, with placeholders filled in |
| `code` | string | on failure: a stable message code (see 1.5). Clients should branch on `code`, not on `reason` |

**Each endpoint section below shows only the `data` payload.**

### 1.3 Paging

Paged lists accept:

| Parameter | Default | Rules |
|---|---|---|
| `page` | `0` | 0-based; a negative value becomes 0 |
| `size` | `20` | values ≤ 0 become 20; capped at **200** |

The response carries `paging` and `totalCount` as described above.

### 1.4 Language

Messages (`reason`), reference names, unit and organisation names, and Excel headers come
in one of three languages:

| Tag | Language |
|---|---|
| `uz` | Uzbek, Latin script (default) |
| `uz-Cyrl` | Uzbek, Cyrillic script (`kr` is also accepted) |
| `ru` | Russian |

The language is chosen in this order:
1. the `?lang=` query parameter (used for downloads, which are page navigations and send no language header);
2. the first supported tag in `Accept-Language`;
3. the signed-in person's saved language (`PATCH /me`);
4. `uz`.

### 1.5 Errors and message codes

| HTTP | Code | Meaning |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | body is not valid JSON or exceeds 1 MB |
| 400 | `ERR-VALIDATION` | a field is wrong; `reason` names the problem (placeholder `{detail}`) |
| 400 | `MSG-xx` | a business rule from section 6.4 of the requirements (see below) |
| 401 | `AUTH-NO-SESSION` | no valid session cookie |
| 401 | `AUTH-INVALID-CREDENTIALS` | wrong login or password |
| 403 | `AUTH-FORBIDDEN` | signed in, but the role or the task relation doesn't allow the action |
| 403 | `MSG-12` | the task exists but this person may not see it |
| 404 | `ERR-NOT-FOUND` | no such record (or the id is malformed) |
| 405 | `ERR-METHOD-NOT-ALLOWED` | the path exists but not with this method |
| 409 | `ERR-CONFLICT` | the request is well-formed, but the current state doesn't allow it (`{detail}` explains) |
| 423 | `AUTH-LOCKED` | too many failed logins; `{minutes}` until unlock (see *Authentication*) |
| 500 | `ERR-INTERNAL` | unexpected failure; details are logged server-side only |

Business message codes, kept under their requirement ids:

| Code | Meaning |
|---|---|
| `MSG-01` | choose at least one executor |
| `MSG-02` | 1-tur needs exactly one main executor and at least one co-executor |
| `MSG-03` | the due date can't be before today |
| `MSG-04` | enter the task text or upload an approved file |
| `MSG-05` | this number is already used by another task |
| `MSG-06` | the employee is inactive and can't be an executor |
| `MSG-07` | enter the result text or attach a file |
| `MSG-08` | file rejected: format or size not allowed |
| `MSG-09` | *confirmation question* before closing a task (see 1.6) |
| `MSG-10` | a comment (reason) is required |
| `MSG-12` | no right to view this task |
| `MSG-14` | the unit still has active people or sub-units |
| `MSG-15` | a unit can't move under its own sub-unit |
| `MSG-17` | this code or login is already taken |
| `MSG-18` | the last administrator keeps the role |
| `MSG-19` | *confirmation question* before asking to take a series off control (see 1.6) |
| `MSG-20` | a rejection reason is required; the series continues |
| `FILE-PENDING` | the file is still being virus-checked; retry shortly |
| `AUTH-*` | sign-in and SSO problems, listed under *Authentication* |
| `SET-*` | invalid system-setting values, listed under *Settings* |

### 1.6 Confirmation questions (`MSG-09`, `MSG-19`)

Some actions ask a question before they do anything. The server answers with
`success: false` and the question's code, and changes nothing. If the user agrees, the
client sends the same request again with the confirmation flag that the endpoint documents
(for example `"confirm": true` or `"confirmStop": true`). Treat these codes as prompts, not
as errors.

### 1.7 Authentication, sessions and CSRF

- Sign-in (`POST /auth/login`, SSO, or the development login) sets an **HttpOnly** session
  cookie named **`edo_session`** (configurable as `auth.session.cookie-name`). The cookie has
  `Path=/` and `SameSite=Strict`. It is `Secure` unless `AUTH_COOKIE_SECURE=false`, which is
  allowed only on a local http stand. The session lasts `AUTH_SESSION_TTL`, 12 hours by default.
- Every `/api/v1` request goes through the `Authenticate` middleware. It looks up the cookie
  and picks the language. It never rejects a request by itself: an expired or revoked cookie
  is cleared and the request continues anonymously. Each route decides for itself:
  - `RequireAuth`: any signed-in person, otherwise `401 AUTH-NO-SESSION`.
  - `RequireRole(...)`: one of the listed roles, otherwise `403 AUTH-FORBIDDEN`.
  - Task-level checks (giver, executor, controller, head of the unit) happen inside the
    services and return `403`/`MSG-12`.
- **CSRF:** `SameSite=Strict` stops other sites from sending the cookie, and that is the
  protection. No CSRF token is used. The frontend must be served from the same site as the API.

### 1.8 Roles

| Role | Uzbek | Can do |
|---|---|---|
| `GIVER` | topshiriq beruvchi | create tasks and series, manage their executors, due dates, closing |
| `EXECUTOR` | ijrochi | see assigned tasks, add comments and files, send results |
| `HEAD` | rahbar | see the tasks of their unit and the units below it (vertical scoping) |
| `ADMIN` | administrator | structure, employees, references, settings, audit log, SSO providers |

A person can hold several roles. Roles are granted with `POST /employees/{id}/roles`.

Executor roles **inside a task** are a separate thing: `MAIN` (asosiy ijrochi), `CO`
(hamijrochi) and `EQUAL` (teng huquqli ijrochi), depending on the task's distribution type.

### 1.9 Inline images in task text

The text of a task, comment or result can contain inline images as markers
`[[img:<fileId>]]`. Here `<fileId>` is a file uploaded with `POST /files`. The frontend
replaces each marker with the image. In places where images can't be shown (Excel reports,
Telegram, notifications) the server replaces markers with 🖼. When a recurring series
creates a new instance, the files are copied and the markers point to the copies.

---

## 2. Authentication, settings and supporting endpoints

This section covers sign-in and sessions (`internal/auth`), installation settings (`internal/settings`), reference lists (`internal/reference`), custom task fields (`internal/customfield`), files and the logo (`internal/file`), in-app notifications (`internal/notify`), Telegram linking (`internal/telegram`), the audit log (`internal/auditlog`) and the health check (`internal/server/router.go`).

Unless stated otherwise, every response is the standard envelope and only its `data` payload is shown. Exceptions: `GET /healthz` (plain JSON, no envelope), the SSO redirect endpoints (HTTP redirects), and the file and logo downloads (raw bytes).

### Sessions, authentication middleware and request language

#### Session cookie

| Property | Value | Source |
|---|---|---|
| Name | `edo_session` | `auth.session.cookie-name` in `configs/application.yml` (required; startup fails if empty) |
| Value | Opaque random token: 32 random bytes, base64url without padding. The server stores only its SHA-256 (`auth_session.token_hash`). | `auth.newToken` |
| `Path` | `/` | `Handler.setCookie` |
| `HttpOnly` | always set | |
| `Secure` | `auth.session.secure`, env `AUTH_COOKIE_SECURE`, default `true` (set `false` only on a local http stand) | |
| `SameSite` | `Strict` | |
| `Max-Age` | `auth.session.ttl` in seconds; env `AUTH_SESSION_TTL`, default `12h` (43200 s). TTL must be positive or startup fails. | |
| Server-side expiry | `auth_session.expires_at = now() + ttl`, fixed when the session opens. The lifetime is absolute, not sliding: `last_seen_at` is refreshed at most once a minute, but `expires_at` never moves. | `Service.openSession`, `Service.Resolve` |

The cookie is set by `POST /auth/login`, `POST /auth/dev/login` and a successful SSO callback. It is removed (empty value, `Max-Age` < 0, which Go sends as `Max-Age=0`) by `POST /auth/logout`, and by the `Authenticate` middleware when the cookie no longer resolves to a live session.

A session resolves only if it is not revoked, `expires_at > now()`, and the employee's `status = 'ACTIVE'`. Deactivating an employee therefore ends their sessions at once.

#### SSO flow cookie

During SSO sign-in a second cookie carries the flow state between the redirect to the provider and the callback.

| Property | Value |
|---|---|
| Name | `edo_sso` (constant) |
| Value | Encrypted (`secret.Box`) JSON: provider code, `state`, `nonce`, PKCE verifier, `returnTo` and expiry |
| `Path` | `/api/v1/auth/callback` |
| `HttpOnly` | yes |
| `Secure` | same as the session cookie (`auth.session.secure`) |
| `SameSite` | `Lax`. The callback arrives as a top-level navigation from the provider's site, so `Strict` would drop it. |
| Lifetime | 10 minutes (`flowTTL`), enforced both by `Max-Age` and by the expiry inside the encrypted value |

The callback clears this cookie on every attempt, so each flow can be used once.

#### `Authenticate` middleware

Applied to everything under `/api/v1`. `/healthz` does not use it.

1. Picks the request language: `?lang=` (only a supported value counts), then a supported `Accept-Language`, then the signed-in person's saved `locale`, then `uz`. Supported languages: `uz`, `uz-Cyrl`, `ru`. `Accept-Language` matching is lenient: `uz-cyrl*` and `kr` map to `uz-Cyrl`, `uz*` to `uz`, `ru*` to `ru`. Error `reason` texts are written in this language.
2. When the session cookie is present, it looks the session up:
   - Found: the principal (employee id, name, login, locale and the roles valid today) is put into the request context.
   - Not found, expired, revoked, or the person is inactive: the cookie is cleared and the request continues anonymously.
   - Database error: the request ends with **500 `ERR-INTERNAL`**.
3. It never rejects a request on its own. Public routes therefore keep working with a stale cookie.

#### `RequireAuth` and `RequireRole`

- `RequireAuth`: no principal returns **401 `AUTH-NO-SESSION`**.
- `RequireRole(roles...)`: no principal returns **401 `AUTH-NO-SESSION`**. A principal holding none of the roles returns **403 `AUTH-FORBIDDEN`**.
- System roles are `GIVER`, `EXECUTOR`, `HEAD` and `ADMIN`. A role counts only on days within its `valid_from`/`valid_to` range (installation date, `edo_today()`).

In the **Who** lines below, "Signed in" means `RequireAuth`, "Administrator" means `RequireRole(ADMIN)`, and "Public" means no check at all.

#### CSRF and CORS

- There is no CSRF token and no Origin/Referer check. Cross-site protection relies only on the session cookie's `SameSite=Strict`, as the comment in `auth/http.go` states.
- No CORS middleware is installed. The API is meant to be served from the same origin as the frontend.
- Note: `POST /auth/login`, `POST /auth/logout` and `POST /auth/dev/login` need no session, and JSON bodies are decoded without checking `Content-Type`.

#### Errors that can occur on any `/api/v1` route

| Status | Code | When |
|---|---|---|
| 404 | `ERR-NOT-FOUND` | No route matches the path |
| 405 | `ERR-METHOD-NOT-ALLOWED` | The path exists but not for this method |
| 500 | `ERR-INTERNAL` | Unhandled error or panic, or the session lookup failed |

Message codes `ERR-VALIDATION` and `ERR-CONFLICT` carry a `{detail}` parameter. The English detail text is quoted in the tables below and is substituted into the localized `reason`.

Common request-body rules: most handlers decode JSON with `httpx.Decode`, which caps the body at 1 MiB. A body that is malformed or too large returns **400 `ERR-BAD-REQUEST`**. The auth endpoints use their own caps, given for each endpoint.

Common path-ID rule: `{id}` is parsed by `httpx.ID`. A value that is not a positive integer returns **404 `ERR-NOT-FOUND`**. The `/admin/auth-providers/{id}` routes parse `{id}` themselves: a non-integer returns 404, but zero or a negative number passes parsing and then fails the lookup, which also returns 404.

---

### Authentication (`internal/auth`)

#### `GET /api/v1/auth/providers`
Lists the enabled sign-in methods for the login page.
- **Who:** Public.
- **Path / query parameters:** none. The language comes from the request (see above).
- **Request body:** none.
- **Response:** an array ordered by `sort_order`, then `id`. `name` is the provider's `display_name` in the request language, falling back to `uz`.
```json
[
  { "code": "local", "type": "LOCAL", "name": "Login va parol" },
  { "code": "keycloak", "type": "OIDC", "name": "Korporativ SSO" }
]
```
| Field | Type | Meaning |
|---|---|---|
| `code` | string | Provider code; used in `/auth/login/{provider}` |
| `type` | string | `LOCAL`, `OIDC`, `SAML2` or `CUSTOM` |
| `name` | string | Display name in the request language |
- **Errors:** 500 `ERR-INTERNAL` (database).
- **Side effects:** none.
- Note: the migrations seed one provider, `local` / `LOCAL`, with sort order 0.

#### `POST /api/v1/auth/login`
Signs in with login and password (the local provider) and opens a session.
- **Who:** Public.
- **Request body** (at most 4096 bytes):
```json
{ "login": "a.karimov", "password": "secret" }
```
| Field | Type | Required | Meaning |
|---|---|---|---|
| `login` | string | yes, non-empty | Compared case-insensitively after trimming spaces |
| `password` | string | yes, non-empty | |
- **Response:** the principal (same shape as `GET /me`). The response also sets the `edo_session` cookie.
```json
{
  "id": 17,
  "fullName": "Karimov Aziz",
  "login": "a.karimov",
  "locale": "uz",
  "roles": [ { "role": "GIVER", "scopeUnitId": null }, { "role": "HEAD", "scopeUnitId": 4 } ]
}
```
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Body is not JSON or exceeds 4096 bytes, or `login` or `password` is empty |
| 403 | `AUTH-LOCAL-DISABLED` | The `local` provider is disabled or missing |
| 401 | `AUTH-INVALID-CREDENTIALS` | Unknown login, employee not `ACTIVE`, no password set (SSO-only account), or wrong password. All cases give the same answer. For an unknown login a dummy hash is verified so the timing matches. |
| 423 | `AUTH-LOCKED` | The account is locked. Param `{minutes}` is the time left, rounded up. Checked before the password, so even a correct password gets 423 while locked. |
| 500 | `ERR-INTERNAL` | Database error, or the stored hash is malformed |

- **Side effects:**
  - Success: resets `failed_logins` and `locked_until`, inserts an `auth_session` row (with IP and user agent truncated to 500 characters), and writes audit `LOGIN` with `{"provider":"local"}`.
  - Wrong password: increments `failed_logins` and writes audit `LOGIN_FAILED` (`reason: "wrong password"`). On reaching `auth.local.max-failed-logins` (default 5) the account is locked for `auth.local.lock-duration` (default 15m), the counter resets to 0, and audit `ACCOUNT_LOCKED` is written. The attempt that triggers the lock still returns 401.
  - Unknown or inactive login: audit `LOGIN_FAILED` (`reason: "unknown or inactive"`) with no actor.
  - Note: the IP is `RemoteAddr`. Behind a reverse proxy it is the proxy's address (no trusted-proxy handling).

#### `POST /api/v1/auth/logout`
Ends the current session.
- **Who:** Public. No session is required; with no cookie, or an unknown one, it is a no-op.
- **Request body:** none.
- **Response:** `true`. The response always clears the `edo_session` cookie.
- **Errors:** 500 `ERR-INTERNAL` (database).
- **Side effects:**
  - Marks the session `revoked_at = now()` and erases its stored provider token.
  - Writes audit `LOGOUT`.
  - If the session came from an SSO provider that stored a token, the server also calls the provider's logout (best effort; failures are only logged). OIDC providers do nothing here; the `urbansso` custom driver calls its `logout_uri`.

#### `GET /api/v1/auth/login/{provider}`
Starts an SSO sign-in: redirects the browser to the outside provider. This is a page navigation, not an XHR call.
- **Who:** Public.
- **Path / query parameters:**

| Name | In | Type | Required | Meaning |
|---|---|---|---|---|
| `provider` | path | string | yes | Provider `code` (an enabled, non-`LOCAL` provider) |
| `returnTo` | query | string | no | Local path to open after sign-in, for example `/tasks/15`. Only paths that start with a single `/` and contain no `\`, CR or LF are kept; anything else becomes `/`. |
- **Request body:** none.
- **Response:** **302 Found** with `Location` set to the provider's authorize URL. The response sets the `edo_sso` flow cookie. OIDC uses `state`, `nonce` and PKCE S256. The callback URL sent to the provider is `<auth.public-url>/api/v1/auth/callback/<code>`.
- **Errors:** failures are not JSON. They are **302** redirects to `/login?error=<CODE>`:

| Code | When |
|---|---|
| `AUTH-SSO-NOT-CONFIGURED` | `auth.secret-key` is empty, `auth.public-url` is empty, or the stored configuration cannot be built or decrypted |
| `AUTH-PROVIDER-NOT-FOUND` | No provider with this code, the provider is disabled, or it is the `LOCAL` type |
| `AUTH-SSO-UNAVAILABLE` | The provider returns no authorize URL (for OIDC, discovery at the issuer failed) |

Only `ERR-INTERNAL` (unexpected errors) is answered as a JSON envelope with status 500.
- **Side effects:** none in the database.

#### `GET /api/v1/auth/callback/{provider}` and `POST /api/v1/auth/callback/{provider}`
Where the provider sends the browser back. Finishes the SSO sign-in and opens a session. Both methods behave the same: some providers POST the answer as a form.
- **Who:** Public. The `edo_sso` flow cookie from `GET /auth/login/{provider}` must come back with the request.
- **Path / query parameters** (read from the query string or, for POST, from an `application/x-www-form-urlencoded` body via `r.Form`):

| Name | Type | Required | Meaning |
|---|---|---|---|
| `provider` (path) | string | yes | Provider code; must match the one in the flow cookie |
| `code` | string | yes | Authorization code from the provider |
| `state` | string | when the provider checks state | Must equal the flow's `state` (constant-time compare). OIDC always checks it; `urbansso` checks it only when its config has `returns_state: true`. |
- **Request body:** none for GET. For POST, a form with the fields above.
- **Response:**
  - Success: **302** to the flow's `returnTo` (default `/`), and the response sets the `edo_session` cookie.
  - Every attempt, successful or not, clears the `edo_sso` cookie.
- **Errors:** **302** to `/login?error=<CODE>`. Unexpected errors return a 500 `ERR-INTERNAL` JSON envelope instead.

| Code | When |
|---|---|
| `ERR-BAD-REQUEST` | The form cannot be parsed |
| `AUTH-SSO-NOT-CONFIGURED` / `AUTH-PROVIDER-NOT-FOUND` | As for `GET /auth/login/{provider}` |
| `AUTH-SSO-FAILED` | The flow cookie is missing or unreadable, belongs to another provider, or expired (10 min); `state` mismatch; no `code`; or the provider rejected the code (for OIDC: id_token signature, issuer, audience, expiry or nonce, or an empty subject claim) |
| `AUTH-SSO-UNAVAILABLE` | The provider could not be reached or answered 5xx |
| `AUTH-NOT-REGISTERED` | The provider identity maps to no active employee (see below) |

- **Side effects:**
  - Finds the employee through `employee_identity(provider_id, external_subject)`. If not yet linked, the provider config `auto_link` (`pinfl` or `email`) may match one active employee by PINFL or by e-mail (case-insensitive) and insert the `employee_identity` link, writing audit `IDENTITY_LINKED`.
  - An OIDC e-mail with `email_verified: false` is ignored.
  - Employees are never created here.
  - A refusal writes audit `LOGIN_REFUSED` with provider, subject, name and reason. A failed check writes `LOGIN_FAILED` with provider and reason.
  - Success inserts an `auth_session` row (the provider's access token, if any, is kept encrypted for logout) and writes audit `LOGIN` with `{"provider":"<code>"}`.
  - Note: `/login` is a frontend route. The backend only builds the redirect address.

#### `GET /api/v1/me`
Returns the signed-in person.
- **Who:** Signed in.
- **Request body:** none.
- **Response:**
```json
{
  "id": 17,
  "fullName": "Karimov Aziz",
  "login": "a.karimov",
  "locale": "uz",
  "roles": [ { "role": "ADMIN", "scopeUnitId": null } ]
}
```
| Field | Type | Meaning |
|---|---|---|
| `id` | int64 | Employee id |
| `fullName` | string | |
| `login` | string | |
| `locale` | string | Saved interface language: `uz`, `uz-Cyrl` or `ru` |
| `roles` | array | Roles valid today, ordered by role then scope (null first). Always an array, possibly empty. |
| `roles[].role` | string | `GIVER`, `EXECUTOR`, `HEAD` or `ADMIN` |
| `roles[].scopeUnitId` | int64 or null | `null` means the whole organisation; otherwise the unit and everything below it |
- **Errors:** 401 `AUTH-NO-SESSION`.
- **Side effects:** none.

#### `PATCH /api/v1/me`
Saves the person's interface language. Telegram messages use it too.
- **Who:** Signed in.
- **Request body** (at most 4096 bytes):
```json
{ "locale": "ru" }
```
| Field | Type | Required | Meaning |
|---|---|---|---|
| `locale` | string | yes | Exactly `uz`, `uz-Cyrl` or `ru` |
- **Response:** the principal (as `GET /me`) with the new `locale`.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON, or `locale` missing or not one of the three |
| 401 | `AUTH-NO-SESSION` | No session |

- **Side effects:** updates `employee.locale` and `updated_at`. No audit entry.

#### Development sign-in: `/auth/dev/*`

> **Warning:** these two routes are mounted **only** when configuration `auth.dev-login` is `true` (env `EDO_DEV_LOGIN`, default `false`). Otherwise they do not exist and return 404 `ERR-NOT-FOUND`. With it on, **anyone who can open the site can sign in as any active person without a password.** It is for local or test stands only and **must stay off in production**. The server logs a warning at startup when it is on.

#### `GET /api/v1/auth/dev/users`
Lists the people offered for development sign-in.
- **Who:** Public (only when dev login is on).
- **Request body:** none.
- **Response:** active employees with a login who hold at least one role valid today, ordered by `fullName`.
```json
[
  { "login": "admin", "fullName": "Administrator", "roles": ["ADMIN"] },
  { "login": "a.karimov", "fullName": "Karimov Aziz", "roles": ["GIVER", "HEAD"], "position": "Bo'lim boshlig'i" }
]
```
| Field | Type | Meaning |
|---|---|---|
| `login` | string | |
| `fullName` | string | |
| `roles` | string[] | Distinct roles valid today, sorted |
| `position` | string | Name of the current primary position in the request language (falls back to `uz`). Omitted when there is none. |
- **Errors:** 500 `ERR-INTERNAL`.
- **Side effects:** none.

#### `POST /api/v1/auth/dev/login`
Signs in as the given person without a password.
- **Who:** Public (only when dev login is on).
- **Request body** (at most 4096 bytes):
```json
{ "login": "a.karimov" }
```
| Field | Type | Required | Meaning |
|---|---|---|---|
| `login` | string | yes, non-blank | Login of an active employee, case-insensitive, trimmed |
- **Response:** the principal (as `GET /me`). The response sets the `edo_session` cookie.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON or blank `login` |
| 401 | `AUTH-INVALID-CREDENTIALS` | No active employee with that login |
| 500 | `ERR-INTERNAL` | Database error, including the case where the `local` provider row is missing |

- **Side effects:**
  - If a session cookie came with the request, that session is revoked first (as in logout, with audit `LOGOUT`).
  - Opens a new session recorded under the `local` provider and writes audit `LOGIN` with `{"provider":"dev"}`.
  - Note: the person does not need to hold a role (the list endpoint shows only people with roles, but login accepts any active employee). The `local` provider's `enabled` flag is not checked.

#### `GET /api/v1/admin/auth-providers`
Lists all sign-in providers, enabled or not, for administration.
- **Who:** Administrator.
- **Request body:** none.
- **Response:** an array ordered by `sortOrder`, then `id`.
```json
[
  { "id": 1, "code": "local", "type": "LOCAL",
    "displayName": { "uz": "Login va parol", "uz-Cyrl": "Логин ва парол", "ru": "Логин и пароль" },
    "config": {}, "enabled": true, "sortOrder": 0 },
  { "id": 2, "code": "keycloak", "type": "OIDC",
    "displayName": { "uz": "Korporativ SSO" },
    "config": { "issuer": "https://sso.example.uz/realms/edo", "client_id": "edo", "client_secret": "********", "auto_link": "pinfl" },
    "enabled": true, "sortOrder": 10,
    "callbackUrl": "https://edo.example.uz/api/v1/auth/callback/keycloak" }
]
```
| Field | Type | Meaning |
|---|---|---|
| `id` | int64 | |
| `code` | string | |
| `type` | string | `LOCAL`, `OIDC`, `SAML2` or `CUSTOM` |
| `displayName` | object | `{"uz": ..., "uz-Cyrl": ..., "ru": ...}` |
| `config` | object | Stored configuration. Secret fields (`client_secret`) are replaced by `"********"`. |
| `enabled` | bool | |
| `sortOrder` | int | |
| `callbackUrl` | string | Redirect URL to register at the provider. Omitted for `LOCAL` and when `auth.public-url` is empty. |
- **Errors:** 401 `AUTH-NO-SESSION`, 403 `AUTH-FORBIDDEN`.
- **Side effects:** none.

#### `POST /api/v1/admin/auth-providers`
Adds an outside sign-in provider.
- **Who:** Administrator.
- **Request body** (at most 64 KiB):
```json
{
  "code": "keycloak",
  "type": "OIDC",
  "displayName": { "uz": "Korporativ SSO", "ru": "Корпоративный SSO" },
  "config": {
    "issuer": "https://sso.example.uz/realms/edo",
    "client_id": "edo",
    "client_secret": "s3cr3t",
    "auto_link": "pinfl"
  },
  "enabled": true,
  "sortOrder": 10
}
```
| Field | Type | Required | Meaning |
|---|---|---|---|
| `code` | string | yes | `^[a-z][a-z0-9-]{1,30}$`, unique |
| `type` | string | yes | `OIDC`, `CUSTOM` or `SAML2`. `LOCAL` cannot be created. `SAML2` is accepted by this check but then always fails config validation ("SAML2 is not supported in this version"). |
| `displayName` | object | yes | Must contain a non-empty `uz`. Keys only `uz`, `uz-Cyrl` or `ru`. |
| `config` | object | depends on type | See the config keys below |
| `enabled` | bool | no | Default `true` |
| `sortOrder` | int | no | Default `10` |

Config keys (snake_case, stored in `auth_provider.config`):

| Key | Type | For | Meaning |
|---|---|---|---|
| `auto_link` | string | all | `pinfl`, `email` or `""` / absent. How to link a provider account to an employee on first sign-in. Absent means only already-linked accounts may sign in. |
| `issuer` | string | OIDC | Required; an http(s) URL with a host. Discovery runs on first use, not on save. |
| `client_id` | string | OIDC, urbansso | Required |
| `client_secret` | string | OIDC, urbansso | Required. Stored encrypted and returned masked. |
| `scopes` | string[] | OIDC | Default `["openid","profile","email"]` |
| `subject_claim` / `pinfl_claim` / `username_claim` / `name_claim` / `email_claim` / `phone_claim` | string | OIDC | Claim names. Defaults: `sub`, `pinfl`, `preferred_username`, `name`, `email`, `phone_number`. |
| `driver` | string | CUSTOM | Registered driver name. Only `urbansso` exists in this build. |
| `authorize_uri`, `token_uri`, `account_uri` | string | urbansso | Required http(s) URLs |
| `logout_uri` | string | urbansso | Optional |
| `client_id_header` | string | urbansso | Default `App-Client-Id` |
| `authorize_params` | object (string to string) | urbansso | Extra query parameters for the authorize page |
| `returns_state` | bool | urbansso | `true` only if the SSO returns `state` on the callback |

- **Response:** the created provider (shape as in the list).
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON or body over 64 KiB |
| 400 | `ERR-VALIDATION` | `code` invalid ("code: lower-case letters, digits and '-', starting with a letter"); `type` invalid ("type must be OIDC, SAML2 or CUSTOM"); "displayName.uz is required"; "displayName: unknown language …"; `auto_link` not `pinfl`, `email` or empty; any provider config error (for example "issuer must be an http(s) URL", "client_id is required", "client_secret is required", "unknown driver …", "SAML2 is not supported in this version"); "code \"…\" is already used" |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | Not signed in / not an administrator |
| 503 | `AUTH-SSO-NOT-CONFIGURED` | `auth.secret-key` is not set, so secrets cannot be stored |

- **Side effects:** inserts `auth_provider` with `client_secret` encrypted, and writes audit `AUTH_PROVIDER_SAVED` with `{"code":…, "created":true}`.

#### `PATCH /api/v1/admin/auth-providers/{id}`
Changes a provider. Omitted fields stay as they are.
- **Who:** Administrator.
- **Path / query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `id` | int64 | yes | Provider id |
- **Request body** (at most 64 KiB; same field names as create, all optional):
```json
{ "displayName": { "uz": "SSO" }, "config": { "client_secret": "********", "auto_link": "email" }, "enabled": false, "sortOrder": 5 }
```
| Field | Type | Meaning |
|---|---|---|
| `code`, `type` | — | Must be absent. Sending either returns an error. |
| `displayName` | object | Replaces the whole display name; validated as on create |
| `config` | object | Replaces the whole configuration and is re-validated. A secret field that is omitted or sent as `"********"` keeps its stored value. Not allowed for the `LOCAL` provider. |
| `enabled` | bool | |
| `sortOrder` | int | |
- **Response:** the updated provider (shape as in the list).
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON |
| 400 | `ERR-VALIDATION` | "code and type cannot be changed"; display-name errors; "the local provider has no configuration"; config errors as on create |
| 404 | `ERR-NOT-FOUND` | `{id}` is not an integer, or there is no such provider |
| 409 | `AUTH-LAST-PROVIDER` | The change would leave no enabled provider |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |
| 503 | `AUTH-SSO-NOT-CONFIGURED` | `config` sent while `auth.secret-key` is not set |

- **Side effects:** updates the row in one transaction and always bumps `updated_at`, which makes the server rebuild the cached provider. Writes audit `AUTH_PROVIDER_SAVED` with `{"code":…}`. Existing sessions are not affected.

#### `DELETE /api/v1/admin/auth-providers/{id}`
Deletes a provider that nobody has used.
- **Who:** Administrator.
- **Path / query parameters:** `id` (int64, required).
- **Request body:** none.
- **Response:** `true`.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "the local provider cannot be deleted, only disabled" |
| 404 | `ERR-NOT-FOUND` | Bad id or no such provider |
| 409 | `ERR-CONFLICT` | "provider has been used; disable it instead": an `employee_identity` or `auth_session` row references it |
| 409 | `AUTH-LAST-PROVIDER` | Deleting it would leave no enabled provider |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** deletes the row (hard delete), drops the cached provider, and writes audit `AUTH_PROVIDER_DELETED` with `{"code":…}`.

---

### Settings (`internal/settings`)

#### Known setting keys

Only these keys can be read through `GET /settings` or written through `PUT /settings/{key}`. Values are JSON values of the stated type. Validation errors are **400** with the `SET-*` code shown.

| Key | Value type | Validation (code on failure) | Seeded default |
|---|---|---|---|
| `app.timezone` | string | Loadable IANA zone name, not `""` or `"Local"`, that PostgreSQL also knows (`pg_timezone_names`) (`SET-TEXT` if not a string, otherwise `SET-TIMEZONE`). Used for "today" in the database. | `"Asia/Tashkent"` |
| `task.number_template` | string | Valid number template, see the preview endpoint (`SET-TEXT` / `SET-TEMPLATE`) | `"{DOC}-{YYYY}-{NNNN}"` |
| `task.max_executors` | integer | 1–500 (`SET-NUMBER`, params `min`, `max`) | `50` |
| `reminder.time` | string | `HH:MM`, 24-hour, `^([01][0-9]|2[0-3]):[0-5][0-9]$` (`SET-TEXT` / `SET-TIME`) | `"09:00"` |
| `reminder.late_interval_days` | integer | 1–30 (`SET-NUMBER`) | `1` |
| `reminder.late_recipients` | string[] | Non-empty, no repeats, each one of `EXECUTORS`, `GIVER`, `HEADS` (`SET-RECIPIENTS`) | `["EXECUTORS","GIVER"]` |
| `file.max_size_mb` | integer | 1–1024 (`SET-NUMBER`). Interpreted as MiB. | `50` |
| `file.allowed_types` | string[] | 1–50 items (`SET-EXTS`); each `^[a-z0-9]{1,10}$`, lower-case with no dot (`SET-EXT`, param `ext`) | `["pdf","doc","docx","xls","xlsx","ppt","pptx","jpg","jpeg","png"]` |
| `branding.system_name` | object | `{"uz":…, "uz-Cyrl":…, "ru":…}`: `uz` required and non-empty, no other language keys, each value at most 500 bytes (`SET-NAME`) | `{"uz":"EDO Topshiriqlar","uz-Cyrl":"ЭДО Топшириқлар","ru":"ЭДО Поручения"}` |
| `telegram.enabled` | boolean | Must be a JSON boolean (`SET-BOOL`) | `false` |
| `telegram.detail_level` | string | `MINIMAL` or `FULL` (`SET-TEXT` / `SET-DETAIL`). `FULL` adds up to 300 characters of the task text to Telegram messages. | `"MINIMAL"` |
| `telegram.bot_token` | string (secret) | `""` (removes the token) or `^[0-9]{5,15}:[A-Za-z0-9_-]{20,100}$` (`SET-TEXT` / `SET-TOKEN`). Stored encrypted. | not seeded |

`branding.logo_file_id` also lives in `system_setting`, but it is managed only through the logo endpoints. It is not listed by `GET /settings` and cannot be set with `PUT`.

#### `GET /api/v1/public/branding`
What the login page shows before anyone signs in.
- **Who:** Public.
- **Request body:** none.
- **Response:**
```json
{
  "systemName": "EDO Topshiriqlar",
  "names": { "uz": "EDO Topshiriqlar", "uz-Cyrl": "ЭДО Топшириқлар", "ru": "ЭДО Поручения" },
  "logoUrl": "/api/v1/public/logo?v=42"
}
```
| Field | Type | Meaning |
|---|---|---|
| `systemName` | string | `branding.system_name` in the request language, falling back to `uz` |
| `names` | object | All translations. `{"uz":"EDO"}` if the setting is absent. |
| `logoUrl` | string | Logo address with the file id as a cache-buster. Omitted when no logo is set. |
- **Errors:** 500 `ERR-INTERNAL`.
- **Side effects:** none.

#### `GET /api/v1/settings`
Returns every known setting that is stored.
- **Who:** Administrator.
- **Request body:** none.
- **Response:** an object keyed by setting key. Values are the raw stored JSON. Keys absent from `system_setting` are absent here (`telegram.bot_token` until first set). The token is shown as `"********"` when set and `""` when cleared.
```json
{
  "app.timezone": "Asia/Tashkent",
  "task.number_template": "{DOC}-{YYYY}-{NNNN}",
  "task.max_executors": 50,
  "reminder.time": "09:00",
  "reminder.late_interval_days": 1,
  "reminder.late_recipients": ["EXECUTORS", "GIVER"],
  "file.max_size_mb": 50,
  "file.allowed_types": ["pdf", "docx", "png"],
  "branding.system_name": { "uz": "EDO Topshiriqlar", "uz-Cyrl": "ЭДО Топшириқлар", "ru": "ЭДО Поручения" },
  "telegram.enabled": false,
  "telegram.detail_level": "MINIMAL",
  "telegram.bot_token": "********"
}
```
- **Errors:** 401 `AUTH-NO-SESSION`, 403 `AUTH-FORBIDDEN`, 500.
- **Side effects:** none.

#### `PUT /api/v1/settings/{key}`
Validates and stores one setting.
- **Who:** Administrator.
- **Path / query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `key` | string | yes | One of the known keys above |
- **Request body:**
```json
{ "value": ["EXECUTORS", "HEADS"] }
```
| Field | Type | Required | Meaning |
|---|---|---|---|
| `value` | any JSON | yes | New value, of the key's type |
- **Response:** `true`.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Body is not JSON or exceeds 1 MiB |
| 400 | `ERR-VALIDATION` | `value` missing ("value is required") |
| 400 | `SET-NUMBER`, `SET-TEXT`, `SET-TIMEZONE`, `SET-TEMPLATE`, `SET-TIME`, `SET-EXTS`, `SET-EXT`, `SET-NAME`, `SET-BOOL`, `SET-TOKEN`, `SET-DETAIL`, `SET-RECIPIENTS` | Value refused (see the key table) |
| 404 | `ERR-NOT-FOUND` | Unknown key, including `branding.logo_file_id` |
| 503 | `AUTH-SSO-NOT-CONFIGURED` | Setting a non-empty `telegram.bot_token` while `auth.secret-key` is not set. Note: this reuses the SSO code. |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:**
  - Upserts `system_setting` with `updated_by` and `updated_at`.
  - Writes audit `SETTING_CHANGED` (object `system_setting` / key) with `{"old":…, "new":…}`. For `telegram.bot_token` the details are `{"secret":true}` and values are never logged.
  - Sending `telegram.bot_token` as `"********"` is a no-op: nothing is stored or audited, and the response is still `true`.
  - The file limits, `task.max_executors` and the Telegram settings are read from the database on every use, so changes to them take effect without a restart.

#### `POST /api/v1/settings/number-template/preview`
Shows the numbers a template would produce, without saving it.
- **Who:** Administrator.
- **Request body:**
```json
{ "template": "{DOC}/{YY}-{NNNNN}", "docCode": "IF" }
```
| Field | Type | Required | Meaning |
|---|---|---|---|
| `template` | string | yes | 1–60 characters. Tokens: `{DOC}`, `{YYYY}`, `{YY}`, `{MM}` and exactly one counter `{N…}` with 1–9 `N`s (zero-padded to that width). Literal text may contain only letters, digits, space and `- _ . /`. |
| `docCode` | string | no | Value for `{DOC}`; default `"RT"`. Not validated. |
- **Response:** examples for counter values 1 and 142 at the current date.
```json
{ "examples": ["IF/26-00001", "IF/26-00142"] }
```
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON |
| 400 | `ERR-VALIDATION` | Template invalid. The detail is the parser message, for example "template must contain exactly one counter, e.g. {NNNN}", "unknown token {X}; use {DOC}, {YYYY}, {YY}, {MM} or {NNNN}", or "template must be 1–60 characters". |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** none.
- Note: the date is the server process's `time.Now()`, not `app.timezone`, so around midnight or a year boundary the example year or month can differ from the installation's date. The counter does not reset in the preview. Note also that `PUT /settings/task.number_template` reports a bad template as `SET-TEMPLATE`, while this endpoint uses `ERR-VALIDATION` with the parser's detail.

---

### Reference lists (`internal/reference`)

Valid `{kind}` values (URL name to stored kind):

| `{kind}` | Stored kind | Meaning |
|---|---|---|
| `doc-types` | `DOC_TYPE` | Document types. Only this kind may have a `numberTemplate`. |
| `task-types` | `TASK_TYPE` | Task types |
| `task-forms` | `TASK_FORM` | Task forms |
| `org-types` | `ORG_TYPE` | Organisation types |
| `unit-types` | `UNIT_TYPE` | Unit types |

Any other `{kind}` returns **404 `ERR-NOT-FOUND`**.

Item shape (`data` of create and update, and elements of the list):
```json
{
  "id": 3,
  "kind": "DOC_TYPE",
  "code": "RT",
  "name": { "uz": "Rahbar topshirig'i", "ru": "Поручение руководителя" },
  "label": "Rahbar topshirig'i",
  "active": true,
  "sortOrder": 10,
  "numberTemplate": "{DOC}-{YYYY}-{NNNN}"
}
```
| Field | Type | Meaning |
|---|---|---|
| `id` | int64 | |
| `kind` | string | Stored kind (`DOC_TYPE`, …) |
| `code` | string | Unique within the kind; never changes |
| `name` | object | Translations `{"uz","uz-Cyrl","ru"}` |
| `label` | string | Name in the request language, falling back to `uz` |
| `active` | bool | Inactive values are hidden from pickers for new tasks |
| `sortOrder` | int | |
| `numberTemplate` | string | Document types only. Overrides `task.number_template`. Omitted when not set. |

#### `GET /api/v1/references/{kind}`
Lists the values of one list, ordered by `sortOrder`, then `id`.
- **Who:** Signed in.
- **Path / query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `kind` | string | yes | See the kinds table |
| `all` | `true` | no | Include inactive values. Honoured only for administrators; ignored for everyone else. |
- **Request body:** none.
- **Response:** an array of items (possibly empty).
- **Errors:** 401 `AUTH-NO-SESSION`; 404 `ERR-NOT-FOUND` (unknown kind).
- **Side effects:** none.

#### `POST /api/v1/references/{kind}`
Adds a value.
- **Who:** Administrator.
- **Request body:**
```json
{ "code": "IF", "name": { "uz": "Ijro farmoyishi" }, "active": true, "sortOrder": 20, "numberTemplate": "IF-{YY}-{NNNN}" }
```
| Field | Type | Required | Meaning |
|---|---|---|---|
| `code` | string | yes | `^[A-Za-z0-9][A-Za-z0-9_-]{0,29}$`, unique within the kind |
| `name` | object | yes | `uz` required; only `uz`, `uz-Cyrl` or `ru` keys; each value at most 500 bytes |
| `active` | bool | no | Default `true` |
| `sortOrder` | int | no | Default `0` |
| `numberTemplate` | string | no | Only for `doc-types`; must parse as a number template. `""` or absent means none. |
- **Response:** the created item.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON |
| 400 | `ERR-VALIDATION` | "code: 1–30 letters, digits, '-' or '_'"; name errors ("name.uz is required", "name: unknown language …", "name.xx is longer than 500 characters"); "numberTemplate applies to document types only"; "numberTemplate: …"; "code \"…\" already exists in this list" |
| 404 | `ERR-NOT-FOUND` | Unknown kind |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** inserts `reference_item` and writes audit `REFERENCE_CHANGED` with `{"op":"created","kind":…,"code":…}`.

#### `PATCH /api/v1/references/{kind}/{id}`
Changes the name, order, active flag or number template. Omitted fields stay as they are.
- **Who:** Administrator.
- **Path / query parameters:** `kind` (string, required); `id` (int64, required).
- **Request body:**
```json
{ "name": { "uz": "Yangi nom" }, "active": false, "sortOrder": 5, "numberTemplate": "" }
```
| Field | Type | Meaning |
|---|---|---|
| `code` | — | Must be absent ("code cannot be changed") |
| `name` | object | Replaces all translations; validated as on create |
| `active` | bool | |
| `sortOrder` | int | |
| `numberTemplate` | string | `doc-types` only. `""` clears the override; absent leaves it unchanged. |
- **Response:** the updated item.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON |
| 400 | `ERR-VALIDATION` | `code` present, name errors, template errors |
| 404 | `ERR-NOT-FOUND` | Unknown kind, bad id, or no item with this id in this kind |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** updates the row and `updated_at`, and writes audit `REFERENCE_CHANGED` with `{"op":"updated",…}`.

#### `DELETE /api/v1/references/{kind}/{id}`
Deletes a value that was never used.
- **Who:** Administrator.
- **Path / query parameters:** `kind`, `id`.
- **Request body:** none.
- **Response:** `true`.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 404 | `ERR-NOT-FOUND` | Unknown kind, bad id, or no such item in this kind |
| 409 | `ERR-CONFLICT` | "the value is in use; make it inactive instead" (a foreign key references it) |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** hard delete, and writes audit `REFERENCE_CHANGED` with `{"op":"deleted",…}`.

---

### Custom fields (`internal/customfield`)

Field types: `TEXT` (value at most 500 characters), `LONG_TEXT` (at most 10,000 characters), `NUMBER` (finite JSON number), `DATE` (`"YYYY-MM-DD"`), `BOOLEAN`, `SELECT` (one active option code), and `MULTI_SELECT` (list of active option codes; duplicates are dropped). The value limits apply when a task carries values; the endpoints below only manage the definitions.

Field shape (`data` of create and update, and elements of the list):
```json
{
  "id": 4,
  "code": "contract_no",
  "label": { "uz": "Shartnoma raqami" },
  "hint": { "uz": "Masalan, 12/2026" },
  "type": "SELECT",
  "options": [ { "code": "A", "label": { "uz": "Variant A" }, "active": true } ],
  "required": false,
  "sortOrder": 0,
  "active": true,
  "showInList": false,
  "showInExport": true,
  "filterable": false
}
```
| Field | Type | Meaning |
|---|---|---|
| `id` | int64 | |
| `code` | string | Key under which tasks store the value; never changes |
| `label` | object | Translations; `uz` required |
| `hint` | object | Translations. Omitted when not set. |
| `type` | string | One of the types above; never changes |
| `options` | array | For `SELECT` / `MULTI_SELECT`; otherwise `[]` |
| `options[].code` | string | `^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`, unique within the field |
| `options[].label` | object | Translations; `uz` required |
| `options[].active` | bool | Inactive options stay for old tasks but cannot be chosen |
| `required` | bool | A value is required on new tasks |
| `sortOrder` | int | Form order |
| `active` | bool | Inactive fields are hidden and reject values |
| `showInList` | bool | Shown as a column in task lists |
| `showInExport` | bool | Included in exports |
| `filterable` | bool | Offered as a list filter |

#### `GET /api/v1/custom-fields`
Lists the field definitions in form order (`sortOrder`, then `id`).
- **Who:** Signed in.
- **Path / query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `all` | `true` | no | Include inactive fields. Honoured only for administrators. |
- **Request body:** none.
- **Response:** an array of fields.
- **Errors:** 401 `AUTH-NO-SESSION`.
- **Side effects:** none.

#### `POST /api/v1/custom-fields`
Defines a new field.
- **Who:** Administrator.
- **Request body:**
```json
{
  "code": "priority_level",
  "label": { "uz": "Muhimlik darajasi" },
  "hint": { "uz": "Tanlang" },
  "type": "SELECT",
  "options": [ { "code": "HIGH", "label": { "uz": "Yuqori" }, "active": true },
               { "code": "LOW",  "label": { "uz": "Past" },   "active": true } ],
  "required": false, "sortOrder": 10, "active": true,
  "showInList": true, "showInExport": true, "filterable": true
}
```
| Field | Type | Required | Default | Meaning |
|---|---|---|---|---|
| `code` | string | yes | | `^[a-z][a-z0-9_]{0,39}$`, unique |
| `label` | object | yes | | `uz` required; known languages only; at most 500 bytes each |
| `hint` | object | no | none | Same rules as `label` when given |
| `type` | string | yes | | `TEXT`, `LONG_TEXT`, `NUMBER`, `DATE`, `BOOLEAN`, `SELECT` or `MULTI_SELECT` |
| `options` | array | for select types | `[]` | Select types: 1–200 options with valid unique codes and a `uz` label. Other types: must be empty or absent. |
| `required` | bool | no | `false` | |
| `sortOrder` | int | no | `0` | |
| `active` | bool | no | `true` | |
| `showInList` | bool | no | `false` | |
| `showInExport` | bool | no | `true` | |
| `filterable` | bool | no | `false` | |

Note: `options[].active` is a plain bool with no default handling. An option sent without `"active"` is stored as `active: false`.
- **Response:** the created field.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON |
| 400 | `ERR-VALIDATION` | "code: lower-case letters, digits and '_', starting with a letter"; "type must be TEXT, LONG_TEXT, NUMBER, DATE, BOOLEAN, SELECT or MULTI_SELECT"; label or hint errors; "options apply to SELECT and MULTI_SELECT fields only"; "a select field needs 1–200 options"; "option code … : letters, digits, '-' or '_'"; "option code … is repeated"; option label errors; "code \"…\" already exists" |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** inserts `custom_field` and writes audit `CUSTOM_FIELD_CHANGED` with `{"op":"created","code":…}`.

#### `PATCH /api/v1/custom-fields/{id}`
Changes a field definition, except its code and type. Omitted fields stay as they are.
- **Who:** Administrator.
- **Path / query parameters:** `id` (int64, required).
- **Request body:** the same fields as create, all optional. `code` and `type` must be absent. `options`, when sent, replaces the whole list, and every existing option code must still be present (deactivate instead of removing).
```json
{ "options": [ { "code": "HIGH", "label": { "uz": "Yuqori" }, "active": true },
               { "code": "LOW",  "label": { "uz": "Past" },   "active": false } ],
  "required": true }
```
- **Response:** the updated field.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-BAD-REQUEST` | Bad JSON |
| 400 | `ERR-VALIDATION` | "code and type cannot be changed"; label, hint or option errors as on create; "option \"…\" cannot be removed; make it inactive instead" |
| 404 | `ERR-NOT-FOUND` | Bad id or no such field |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** updates the row and `updated_at`, and writes audit `CUSTOM_FIELD_CHANGED` with `{"op":"updated",…}`.
- Note: `hint` cannot be cleared through PATCH. Omitting it or sending `null` keeps the stored hint, and `{}` fails validation.

#### `DELETE /api/v1/custom-fields/{id}`
Deletes a field that no task or task series has a value for.
- **Who:** Administrator.
- **Path / query parameters:** `id` (int64, required).
- **Request body:** none.
- **Response:** `true`.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 404 | `ERR-NOT-FOUND` | Bad id or no such field |
| 409 | `ERR-CONFLICT` | "tasks have values for this field; make it inactive instead" |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** hard delete, and writes audit `CUSTOM_FIELD_CHANGED` with `{"op":"deleted",…}`.

---

### Files and logo (`internal/file`)

File shape (`data` of an upload and of a logo upload):
```json
{
  "id": 128,
  "name": "buyruq.pdf",
  "contentType": "application/pdf",
  "size": 482113,
  "scanStatus": "CLEAN",
  "uploadedAt": "2026-12-07T10:15:02.123456+05:00"
}
```
| Field | Type | Meaning |
|---|---|---|
| `id` | int64 | File id. Pass it to task, result or comment endpoints to attach the file. |
| `name` | string | Cleaned file name: last path element, control characters and `"` removed, trimmed, at most 200 characters (the extension is kept) |
| `contentType` | string | From the extension (`mime.TypeByExtension`), otherwise sniffed from the first 512 bytes |
| `size` | int64 | Bytes |
| `scanStatus` | string | `CLEAN` (scanned, no virus), `SKIPPED` (no scanner configured, `files.clamav` empty), or `PENDING` (scanner unreachable; a job retries) |
| `uploadedAt` | RFC 3339 timestamp | |

#### `POST /api/v1/files`
Uploads a file that is not yet attached to anything.
- **Who:** Signed in.
- **Request body:** `multipart/form-data`. The first part named **`file`** that has a filename is used; other parts are skipped. The body is streamed, not buffered.
  - Allowed types: the file's extension (lower-cased, after the last dot) must be in setting `file.allowed_types`. If the setting is absent the list is empty and every upload is refused. A name without an extension is refused.
  - Size: 1 byte to setting `file.max_size_mb` MiB (default 50 when the setting is absent). Empty files are refused.
  - Virus scan: through ClamAV when `files.clamav` is configured.
- **Response:** the stored file (shape above).
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | Not multipart, or no `file` part with a filename ("send the file as multipart/form-data in the field \"file\""); "the upload was interrupted" |
| 400 | `MSG-08` | Extension not allowed, empty name, size 0 or over the limit, or a virus was found |
| 401 | `AUTH-NO-SESSION` | |
| 500 | `ERR-INTERNAL` | Storage or database failure |

- **Side effects:**
  - Stores the bytes (filesystem or S3) and inserts an `attachment` row with no owner.
  - An infected file is never stored, and audit `FILE_REJECTED` is written with the name and signature.
  - Uploads not attached within 24 hours are deleted by the maintenance job. The current logo is exempt.
  - No audit entry for a normal upload.

#### `GET /api/v1/files/{id}/download`
Downloads a file's contents.
- **Who:** Signed in, and allowed to read this file:
  - a task's own file: whoever may see the task;
  - a file on a result or comment entry: whoever may see the task and read that entry;
  - a withdrawn file: additionally only its uploader or a task giver (`GIVER` role);
  - an unattached file, or one belonging to a draft or a series template: only the uploader.
- **Path / query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `id` | int64 | yes | File id |
| `lang` | string | no | Language for error messages (a download is a navigation without `Accept-Language`) |
- **Request body:** none.
- **Response:** the raw bytes, status 200, no envelope. Headers:

| Header | Value |
|---|---|
| `Content-Type` | The stored `contentType` |
| `Content-Length` | The stored size |
| `Content-Disposition` | `attachment; filename="file"; filename*=UTF-8''<percent-encoded name>` |
| `X-Content-Type-Options` | `nosniff` |
| `Content-Security-Policy` | `default-src 'none'; sandbox` |
| `Cache-Control` | `private, no-store` |
- **Errors** (JSON envelope):

| Status | Code | When |
|---|---|---|
| 401 | `AUTH-NO-SESSION` | |
| 403 | `MSG-12` | Not allowed to read the file |
| 404 | `ERR-NOT-FOUND` | Bad id or no such file |
| 409 | `FILE-PENDING` | `scanStatus` is not `CLEAN` or `SKIPPED` (still `PENDING`, or later found `INFECTED`) |
| 500 | `ERR-INTERNAL` | The bytes are missing from storage, or a database error |

- **Side effects:** writes audit `FILE_DOWNLOADED` with `{"name":…}` on success, or `ACCESS_DENIED` (object `file`) on refusal.

#### `POST /api/v1/settings/branding/logo`
Uploads a new logo and makes it the installation's logo.
- **Who:** Administrator.
- **Request body:** `multipart/form-data` with the image in the part **`file`**. Allowed extensions are `png`, `jpg`, `jpeg` and `webp` (fixed, not the `file.allowed_types` setting). Maximum size is 2 MiB. Scanned like any upload.
- **Response:** the stored file (shape above).
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | No `file` part ("send the image as multipart/form-data in the field \"file\""); upload interrupted |
| 400 | `MSG-08` | Wrong extension, empty, over 2 MiB, or infected |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:**
  - Stores the file and upserts setting `branding.logo_file_id`. Writes audit `SETTING_CHANGED` (object `system_setting` / `branding.logo_file_id`, no details).
  - The previous logo file is no longer exempt from the 24-hour cleanup of unattached uploads, so it is removed later.
  - Note: if the scanner was unreachable (`PENDING`), the new logo is already the setting, but `GET /public/logo` answers 404 until a rescan marks it clean.

#### `DELETE /api/v1/settings/branding/logo`
Removes the logo.
- **Who:** Administrator.
- **Request body:** none.
- **Response:** `true`, even if there was no logo.
- **Errors:** 401 `AUTH-NO-SESSION`, 403 `AUTH-FORBIDDEN`, 500.
- **Side effects:** deletes setting `branding.logo_file_id` and writes audit `SETTING_CHANGED`. The file row remains and is later removed by the cleanup of unattached uploads.

#### `GET /api/v1/public/logo`
Serves the current logo image.
- **Who:** Public.
- **Path / query parameters:** `v` (optional). It is ignored by the server; `GET /public/branding` adds it only to refresh caches.
- **Request body:** none.
- **Response:** the raw image bytes, status 200. Headers as for download, except `Content-Disposition: inline; filename="file"; filename*=UTF-8''<name>` and `Cache-Control: public, max-age=300`.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 404 | `ERR-NOT-FOUND` | No logo set, its scan status is not `CLEAN` or `SKIPPED`, or its bytes are missing from storage |
| 500 | `ERR-INTERNAL` | Database or storage error |

- **Side effects:** none (not audited).

---

### Notifications (`internal/notify`)

Notification shape:
```json
{
  "id": 901,
  "type": "NTF-03",
  "taskId": 15,
  "text": "Sizga yangi topshiriq: RT-2026-0142",
  "payload": { "number": "RT-2026-0142" },
  "createdAt": "2026-12-07T09:00:00+05:00",
  "read": false
}
```
| Field | Type | Meaning |
|---|---|---|
| `id` | int64 | |
| `type` | string | Message code `NTF-01` … `NTF-17` |
| `taskId` | int64 or null | Related task |
| `text` | string | The type's template in the request language, with `{placeholders}` filled from string and number values in `payload` |
| `payload` | object | Raw stored payload; the keys depend on the type |
| `createdAt` | RFC 3339 timestamp | |
| `read` | bool | |

#### `GET /api/v1/notifications`
Lists the caller's own notifications, newest first (`id` descending).
- **Who:** Signed in.
- **Path / query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `unread` | `true` | no | Only unread notifications |
| `page` | int | no | 0-based; negative is treated as 0 |
| `size` | int | no | Default 20, maximum 200 (larger values are clamped; non-positive values mean 20) |
- **Request body:** none.
- **Response:** an array of notifications. The envelope also carries `paging` `{page, size, total}` and `totalCount`.
- **Errors:** 401 `AUTH-NO-SESSION`, 500.
- **Side effects:** none (listing does not mark anything as read).

#### `GET /api/v1/notifications/unread-count`
Number of the caller's unread notifications.
- **Who:** Signed in.
- **Response:**
```json
{ "count": 3 }
```
- **Errors:** 401 `AUTH-NO-SESSION`, 500.
- **Side effects:** none.

#### `POST /api/v1/notifications/read-all`
Marks all of the caller's unread notifications as read.
- **Who:** Signed in.
- **Request body:** none.
- **Response:** the number of notifications marked.
```json
{ "marked": 3 }
```
- **Errors:** 401 `AUTH-NO-SESSION`, 500.
- **Side effects:** sets `read_at = now()` on the caller's unread notifications.

#### `POST /api/v1/notifications/{id}/read`
Marks one of the caller's own notifications as read.
- **Who:** Signed in, and the notification's recipient.
- **Path / query parameters:** `id` (int64, required).
- **Request body:** none.
- **Response:** `true`.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 401 | `AUTH-NO-SESSION` | |
| 404 | `ERR-NOT-FOUND` | Bad id, no such notification, or it belongs to someone else |

- **Side effects:** sets `read_at` if not already set. Idempotent: an already-read notification keeps its original `read_at` and still returns `true`.

---

### Telegram linking (`internal/telegram`)

How it works: one bot per installation. Its token is setting `telegram.bot_token` and the feature switch is `telegram.enabled`. A person links a private chat by opening a one-time `t.me` link and pressing Start; the bot receives updates by long polling. Telegram is "available" only when `telegram.enabled` is `true`, a non-empty token is stored, and `auth.secret-key` is configured (the token is encrypted with it). The routes are mounted by the production server (`cmd/server` always passes the Telegram service).

#### `GET /api/v1/me/telegram`
Telegram status for the caller.
- **Who:** Signed in.
- **Request body:** none.
- **Response:**
```json
{ "available": true, "linked": false }
```
| Field | Type | Meaning |
|---|---|---|
| `available` | bool | The installation has Telegram switched on and configured |
| `linked` | bool | The caller has an enabled Telegram chat. It becomes `false` when the bot is blocked: delivery then disables the channel. |
- **Errors:** 401 `AUTH-NO-SESSION`. 500 when the stored token cannot be decrypted, or on a database error.
- **Side effects:** none.

#### `POST /api/v1/me/telegram/link`
Creates a one-time link that ties a Telegram chat to the caller.
- **Who:** Signed in.
- **Request body:** none.
- **Response:**
```json
{ "url": "https://t.me/edo_example_bot?start=Zx3...", "expiresInSeconds": 900 }
```
| Field | Type | Meaning |
|---|---|---|
| `url` | string | `https://t.me/<bot username>?start=<code>`. The code is 24 random bytes in base64url, valid for 15 minutes and usable once. |
| `expiresInSeconds` | int | Always `900` |
- **Errors:**

| Status | Code | When |
|---|---|---|
| 401 | `AUTH-NO-SESSION` | |
| 409 | `ERR-CONFLICT` | "Telegram notifications are not set up for this installation" (not available); "the Telegram bot is not reachable; check the token" (`getMe` failed) |
| 500 | `ERR-INTERNAL` | Token cannot be decrypted, or a database error |

- **Side effects:**
  - Inserts a `channel_link_code` row (only the SHA-256 of the code is stored) and may call Telegram `getMe` (the result is cached per token).
  - When the person presses Start with a valid code, the bot links the private chat to them. That chat is removed from any other person, and the person's previous chat is replaced.
  - Messages sent to the bot: `/stop` unlinks the chat; anything else gets a help reply.

#### `DELETE /api/v1/me/telegram`
Unlinks the caller's Telegram chat.
- **Who:** Signed in.
- **Request body:** none.
- **Response:** `true`, also when nothing was linked.
- **Errors:** 401 `AUTH-NO-SESSION`, 500.
- **Side effects:** deletes the caller's `employee_channel` row for `TELEGRAM`. Notifications are no longer queued for Telegram.

---

### Audit log (`internal/auditlog`)

Audit line shape:
```json
{
  "id": 5012,
  "at": "2026-12-07T09:12:44.51+05:00",
  "actorId": 17,
  "actor": "Karimov Aziz",
  "action": "SETTING_CHANGED",
  "objectType": "system_setting",
  "objectId": "reminder.time",
  "details": { "old": "09:00", "new": "08:30" },
  "ip": "10.0.0.5"
}
```
| Field | Type | Meaning |
|---|---|---|
| `id` | int64 | |
| `at` | RFC 3339 timestamp | |
| `actorId` | int64 or null | `null` for the system or an unknown person (for example a failed login with an unknown login) |
| `actor` | string or null | Actor's full name |
| `action` | string | For example `LOGIN`, `LOGIN_FAILED`, `LOGOUT`, `ACCOUNT_LOCKED`, `ADMIN_BOOTSTRAP`, `LOGIN_REFUSED`, `IDENTITY_LINKED`, `AUTH_PROVIDER_SAVED`, `AUTH_PROVIDER_DELETED`, `REFERENCE_CHANGED`, `SETTING_CHANGED`, `CUSTOM_FIELD_CHANGED`, `ORG_CHANGED`, `ACCESS_DENIED`, `FILE_DOWNLOADED`, `FILE_REJECTED` |
| `objectType` | string or null | |
| `objectId` | string or null | |
| `details` | object | Action-specific; `{}` when none |
| `ip` | string or null | |

#### `GET /api/v1/audit-log`
Reads the audit log, newest first (`id` descending), with filters.
- **Who:** Administrator.
- **Path / query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `action` | string | no | Exact action (see `GET /audit-log/actions`) |
| `actorId` | int64 | no | Only this actor. A missing or malformed value means no filter. |
| `from` | date `YYYY-MM-DD` | no | Inclusive; days are counted in the installation time zone (`app.timezone`, default `Asia/Tashkent`) |
| `to` | date `YYYY-MM-DD` | no | Inclusive (up to the end of that day in the installation time zone) |
| `page` | int | no | 0-based |
| `size` | int | no | Default 20, maximum 200 |
- **Request body:** none.
- **Response:** an array of audit lines. The envelope also carries `paging` `{page, size, total}` and `totalCount`.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "from and to must be dates like 2026-12-31" |
| 401 / 403 | `AUTH-NO-SESSION` / `AUTH-FORBIDDEN` | |

- **Side effects:** none (reading the log is not itself logged).

#### `GET /api/v1/audit-log/actions`
Lists the distinct actions present in the log, for the filter.
- **Who:** Administrator.
- **Request body:** none.
- **Response:** sorted strings.
```json
["ACCESS_DENIED", "FILE_DOWNLOADED", "LOGIN", "LOGIN_FAILED", "SETTING_CHANGED"]
```
- **Errors:** 401 `AUTH-NO-SESSION`, 403 `AUTH-FORBIDDEN`, 500.
- **Side effects:** none.

---

### Health check (`internal/server/router.go`)

#### `GET /healthz`
Liveness and readiness probe for Docker or Kubernetes. Mounted at the root, **not** under `/api/v1`.
- **Who:** Public. The `Authenticate` middleware does not run here and the path is left out of the access log.
- **Path / query parameters:** none.
- **Request body:** none.
- **Response:** **not** wrapped in the standard envelope. The server pings the database with a 2-second timeout.
  - 200 when the database answers:
```json
{ "status": "up", "version": "1.0.0" }
```
  - **503** when the ping fails:
```json
{ "status": "down" }
```
  `version` is `app.version` from configuration.
- **Errors:** only the 503 above.
- **Side effects:** none.

---

## 3. Organisation structure

The organisation module (`internal/org`) models who works where. There is exactly one **main organisation** (`parentId: null`); every other organisation is **subordinate** and has a parent organisation plus a **curator unit**, which is a unit of the main organisation. Each organisation has a **tree of units** (`org-units`). The tree is stored with a closure table, so a unit's `depth` and "this unit and everything below it" are cheap to compute. **Positions** are a global catalogue of job titles. An **employee** is a person (with a login and an optional local password). **Employments** ("workplaces") link an employee to a unit and position for a date range, and at most one open employment is *primary*. **Role assignments** give an employee a system role (`GIVER`, `EXECUTOR`, `HEAD`, `ADMIN`); `GIVER` and `HEAD` can be scoped to a unit subtree. **Identities** link an employee to an account at an outside sign-in provider (SSO). Organisations are never deleted, only made inactive. The initial structure can be loaded once from an Excel workbook (`/structure-import`).

### Conventions for this section

**Envelope.** Every JSON response uses the envelope from `internal/response`:

```json
{
  "success": true,
  "timestamp": "09.11.2026 14:05:00",
  "data": { },
  "paging": { "page": 0, "size": 20, "total": 57 },
  "reason": "localized message",
  "code": "ERR-VALIDATION",
  "totalCount": 0
}
```

- On success, `success` is `true` and the payload is in `data`. `paging` is present only on paged lists (`GET /employees`), and only those lists set `totalCount` (it equals `paging.total`; otherwise it is `0`). `timestamp` is `dd.MM.yyyy HH:mm:ss` in GMT+5.
- On error, `success` is `false`, `code` is the message code and `reason` is the message in the request language. For `ERR-VALIDATION` and `ERR-CONFLICT`, `reason` contains a `{detail}` text. The detail strings quoted in this section are the English literals from the code, inserted into a localized template. For example, in Uzbek: `"Ma'lumot noto'g'ri: <detail>"`.
- **Response** sections below show only `data`.

**Language.** The request language is taken from `?lang=`, then `Accept-Language`, then the caller's saved locale, then `uz`. It decides the `label`/`*Name` fields and the error `reason`. Supported values: `uz`, `uz-Cyrl`, `ru`.

**Multilingual text (`i18n.Text`).** This is a JSON object keyed by language, e.g. `{"uz": "...", "uz-Cyrl": "...", "ru": "..."}`. Where a field of this type is validated: `uz` is required and non-empty, the only allowed keys are `uz`, `uz-Cyrl` and `ru`, and each value can be at most 500 bytes. Detail texts: `"<field>.uz is required"`, `"<field>: unknown language \"xx\""`, `"<field>.<lang> is longer than 500 characters"`. A `label` field holds the text in the request language, falling back to `uz`.

**Dates** are `YYYY-MM-DD` strings. A malformed date gives `400 ERR-VALIDATION` with `"<field> must be a date like 2026-12-31"`. "Today" means the database function `edo_today()`, which is the current date in the `app.timezone` system setting.

**Codes** (organisation and position `code`) must match `^[A-Za-z0-9][A-Za-z0-9_-]{0,29}$`, meaning 1–30 letters, digits, `-` or `_`, not starting with `-` or `_`.

**Errors common to every endpoint in this section:**

| HTTP | code | When |
|---|---|---|
| 401 | `AUTH-NO-SESSION` | No valid session: the cookie is missing, expired or revoked, or the employee is no longer `ACTIVE`. |
| 403 | `AUTH-FORBIDDEN` | The caller has none of the roles the endpoint requires. |
| 404 | `ERR-NOT-FOUND` | A `{id}` path parameter is not a positive integer. This check runs before the body is read. |
| 400 | `ERR-BAD-REQUEST` | The JSON body is malformed or empty, a field has the wrong JSON type, or the body is over 1 MB. This applies only to endpoints that read a JSON body. Unknown fields are ignored. |
| 500 | `ERR-INTERNAL` | An unexpected database or server error. |

**Roles used for access.** Roles come from `role_assignment` rows that are valid today (`validFrom` ≤ today ≤ `validTo`, where null means unbounded). The scope of the role is **not** considered by this module, so a unit-scoped `HEAD` passes the same checks as an organisation-wide one.

- **Read access** means the caller holds `GIVER`, `HEAD` or `ADMIN`. Executors without another role are refused.
- **Admin** means the caller holds `ADMIN`.

**Audit.** Every successful change writes one `audit_log` row with `action = "ORG_CHANGED"`, `actor_id` = the caller, the `object_type` and `object_id` listed per endpoint, and `details` holding at least `{"op": "<operation>"}`. Audit rows are written after the transaction commits. A failed audit write is only logged and does not fail the request.

**`?all=true`** (on `GET /org-units` and `GET /positions`) includes inactive records only when the caller is an administrator. For anyone else it is silently ignored.

### Shared objects

#### Organization object

```json
{
  "id": 2,
  "code": "REG-TASH",
  "name": { "uz": "Toshkent hududiy boshqarmasi", "ru": "Ташкентское региональное управление" },
  "shortName": { "uz": "TXB" },
  "label": "Toshkent hududiy boshqarmasi",
  "shortLabel": "TXB",
  "typeId": 14,
  "parentId": 1,
  "curatorUnitId": 7,
  "inStaff": true,
  "active": true
}
```

| field | type | notes |
|---|---|---|
| `id` | int64 | |
| `code` | string | Fixed after creation. |
| `name` | i18n.Text | |
| `shortName` | i18n.Text | **Omitted** when the organisation has no short name. |
| `label` | string | `name` in the request language. |
| `shortLabel` | string | `shortName` in the request language. `""` when there is none. |
| `typeId` | int64 | `reference_item` of kind `ORG_TYPE`. |
| `parentId` | int64, nullable | `null` only for the main organisation. |
| `curatorUnitId` | int64, nullable | The unit of the main organisation that oversees this one. `null` for the main organisation. |
| `inStaff` | bool | Whether the organisation is part of the staff. |
| `active` | bool | |

#### Unit object

```json
{
  "id": 12,
  "organizationId": 1,
  "parentId": 3,
  "name": { "uz": "Moliya bo'limi" },
  "label": "Moliya bo'limi",
  "typeId": 21,
  "headPositionId": 5,
  "staffCount": 8,
  "actualCount": 6,
  "sortOrder": 10,
  "validFrom": "2026-01-01",
  "validTo": null,
  "active": true,
  "depth": 1
}
```

| field | type | notes |
|---|---|---|
| `id` | int64 | |
| `organizationId` | int64 | |
| `parentId` | int64, nullable | `null` for a top unit of the organisation. |
| `name` | i18n.Text | |
| `label` | string | `name` in the request language. |
| `typeId` | int64 | `reference_item` of kind `UNIT_TYPE`. |
| `headPositionId` | int64, nullable | The position of the unit head. |
| `staffCount` | int, nullable | The planned headcount, for information only. |
| `actualCount` | int | The number of current employments (start ≤ today ≤ end or open-ended) of `ACTIVE` employees in this unit only, not including sub-units. Being above `staffCount` is not an error. Note: this counts employment rows, not distinct people. |
| `sortOrder` | int | |
| `validFrom` | string (date), nullable | Informational. This module does not use it for filtering. |
| `validTo` | string (date), nullable | Informational. |
| `active` | bool | |
| `depth` | int | `0` for a top unit. |

#### Position object

```json
{
  "id": 5,
  "code": "HEAD-DEP",
  "name": { "uz": "Bo'lim boshlig'i" },
  "label": "Bo'lim boshlig'i",
  "category": "HEAD",
  "rank": 10,
  "defaultRole": "HEAD",
  "active": true
}
```

| field | type | notes |
|---|---|---|
| `id` | int64 | |
| `code` | string | Fixed after creation. |
| `name` | i18n.Text | |
| `label` | string | |
| `category` | string | `HEAD` \| `SPECIALIST` \| `ASSISTANT` |
| `rank` | int | Sort order. Lower values come first. |
| `defaultRole` | string, nullable | The role suggested when someone is appointed to this position (`GIVER` \| `EXECUTOR` \| `HEAD` \| `ADMIN`). |
| `active` | bool | |

#### Employee object (list item)

```json
{
  "id": 42,
  "fullName": "Karimov Aziz Botirovich",
  "login": "a.karimov",
  "email": "a.karimov@example.uz",
  "phone": "+998901234567",
  "pinfl": "12345678901234",
  "locale": "uz",
  "status": "ACTIVE",
  "hasPassword": true,
  "unitId": 12,
  "unitName": "Moliya bo'limi",
  "positionId": 5,
  "positionName": "Bo'lim boshlig'i",
  "organizationName": "Qo'mita"
}
```

| field | type | notes |
|---|---|---|
| `id` | int64 | |
| `fullName` | string | |
| `login` | string | Fixed after creation. |
| `email` | string, nullable | |
| `phone` | string, nullable | |
| `pinfl` | string, nullable | 14 digits. |
| `locale` | string | `uz` \| `uz-Cyrl` \| `ru` |
| `status` | string | `ACTIVE` \| `LEFT` |
| `hasPassword` | bool | `true` if the person can sign in with a login and password. `false` means SSO only. |
| `unitId` | int64, nullable | The unit of the **current primary** employment. `null` if there is none. |
| `unitName` | string, nullable | The unit name in the request language, falling back to `uz`. |
| `positionId` | int64, nullable | The position of the current primary employment. |
| `positionName` | string, nullable | |
| `organizationName` | string, nullable | The organisation of the primary unit. Uses the short name in the request language, then the `uz` short name, then the name in the request language, then the `uz` name. |

#### Employee detail object

This is the Employee object with three arrays added. The employee fields are inlined at the top level, not nested.

```json
{
  "id": 42,
  "fullName": "Karimov Aziz Botirovich",
  "login": "a.karimov",
  "email": null,
  "phone": null,
  "pinfl": null,
  "locale": "uz",
  "status": "ACTIVE",
  "hasPassword": false,
  "unitId": 12,
  "unitName": "Moliya bo'limi",
  "positionId": 5,
  "positionName": "Bo'lim boshlig'i",
  "organizationName": "Qo'mita",
  "employments": [
    { "id": 77, "unitId": 12, "unitName": "Moliya bo'limi", "positionId": 5, "positionName": "Bo'lim boshlig'i",
      "startDate": "2026-03-01", "endDate": null, "isPrimary": true }
  ],
  "roles": [
    { "id": 301, "role": "HEAD", "scopeUnitId": 12, "scopeName": "Moliya bo'limi", "validFrom": null, "validTo": null }
  ],
  "identities": [
    { "id": 9, "providerId": 2, "providerCode": "oneid", "externalSubject": "a1b2c3" }
  ]
}
```

`employments[]`: every employment, past, current and future. Open ones are listed first, then by `startDate` descending, then by `id` descending.

| field | type | notes |
|---|---|---|
| `id` | int64 | The employment id. Used by `PATCH /employments/{id}`. |
| `unitId`, `unitName` | int64, string | |
| `positionId`, `positionName` | int64, string | |
| `startDate` | string (date) | |
| `endDate` | string (date), nullable | `null` means open. Inclusive. |
| `isPrimary` | bool | |

`roles[]`: every role assignment, including expired and future ones, ordered by `role` then `id`.

| field | type | notes |
|---|---|---|
| `id` | int64 | The assignment id. Used by `DELETE /role-assignments/{id}`. |
| `role` | string | `GIVER` \| `EXECUTOR` \| `HEAD` \| `ADMIN` |
| `scopeUnitId` | int64, nullable | `null` means the whole organisation. |
| `scopeName` | string, nullable | The scope unit name in the request language. |
| `validFrom`, `validTo` | string (date), nullable | |

`identities[]`: linked SSO accounts, ordered by `id`.

| field | type | notes |
|---|---|---|
| `id` | int64 | Used by `DELETE /identities/{id}`. |
| `providerId` | int64 | |
| `providerCode` | string | `auth_provider.code` |
| `externalSubject` | string | The account id at the provider. |

The arrays are `[]` when empty, never `null`.

### Organisations

#### `GET /api/v1/organizations`
Lists all organisations, both active and inactive.
- **Who:** Read access (`GIVER`, `HEAD` or `ADMIN`).
- **Path / query parameters:** none. Note: there is no `all` parameter, and inactive organisations are always included.
- **Request body:** none.
- **Response:** an array of [Organization objects](#organization-object). The main organisation comes first (`parentId` nulls first), then the rest ordered by `parentId` and `id`.
  ```json
  [ { "id": 1, "code": "QOMITA", "name": { "uz": "Qo'mita" }, "label": "Qo'mita", "shortLabel": "", "typeId": 13,
      "parentId": null, "curatorUnitId": null, "inStaff": true, "active": true } ]
  ```
- **Errors:** only the common errors.
- **Side effects:** none.

#### `POST /api/v1/organizations`
Creates an organisation, either the main one or a subordinate one.
- **Who:** Admin.
- **Path / query parameters:** none.
- **Request body:**
  ```json
  {
    "code": "REG-TASH",
    "name": { "uz": "Toshkent hududiy boshqarmasi", "ru": "Ташкентское региональное управление" },
    "shortName": { "uz": "TXB" },
    "typeId": 14,
    "parentId": 1,
    "curatorUnitId": 7,
    "inStaff": true,
    "active": true
  }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `code` | string | yes | Must match the code pattern. Must be unique across organisations. |
  | `name` | i18n.Text | yes | i18n.Text rules. |
  | `shortName` | i18n.Text | no | If present (even `{}`), it is validated with the i18n.Text rules, so `uz` is required. |
  | `typeId` | int64 | yes | Must be an active `reference_item` of kind `ORG_TYPE`. |
  | `parentId` | int64 \| null | conditional | `null` or omitted creates the **main** organisation, which is allowed only if no main organisation exists yet. Otherwise it must be an active organisation. |
  | `curatorUnitId` | int64 \| null | conditional | Must be null or omitted for the main organisation. **Required** for a subordinate one, where it must be an active unit of the main organisation. |
  | `inStaff` | bool | no | Default `true`. |
  | `active` | bool | no | Default `true`. |
- **Response:** the created [Organization object](#organization-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"code: 1–30 letters, digits, '-' or '_'"`, which also covers a missing code |
  | 400 | `ERR-VALIDATION` | i18n.Text errors for `name` or `shortName` |
  | 400 | `ERR-VALIDATION` | `"typeId is required"` |
  | 400 | `ERR-VALIDATION` | `"typeId: no such active value"` |
  | 400 | `ERR-VALIDATION` | `"parentId is required: the main organisation already exists"` |
  | 400 | `ERR-VALIDATION` | `"the main organisation has no curator unit"`: a `curatorUnitId` was given while creating the main organisation |
  | 400 | `ERR-VALIDATION` | `"parentId: no such active organisation"` |
  | 400 | `ERR-VALIDATION` | `"curatorUnitId is required for a subordinate organisation"` |
  | 400 | `ERR-VALIDATION` | `"curatorUnitId must be an active unit of the main organisation"` |
  | 400 | `MSG-17` | The `code` is already used by another organisation. Note: this is 400, not 409. |
- **Side effects:** audit `object_type = "organization"`, `object_id` = the new id, `details = {"op": "created", "code": "<code>"}`. The change runs under the structure advisory lock.

#### `PATCH /api/v1/organizations/{id}`
Changes an organisation. Fields that are omitted or `null` are left unchanged.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The organisation id. |
- **Request body:**
  ```json
  { "name": { "uz": "Yangi nom" }, "shortName": { "uz": "YN" }, "typeId": 14, "curatorUnitId": 8, "inStaff": false, "active": false }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `code` | — | — | **Must not be sent.** Any non-null value gives a 400. |
  | `parentId` | — | — | **Must not be sent.** Any non-null value gives a 400. |
  | `name` | i18n.Text | no | Replaces the whole object. i18n.Text rules. |
  | `shortName` | i18n.Text | no | Replaces the whole object. i18n.Text rules. Note: a short name cannot be cleared, because `{}` fails validation and `null` means "unchanged". |
  | `typeId` | int64 | no | Must be an active `ORG_TYPE`. |
  | `curatorUnitId` | int64 | no | Not allowed for the main organisation. Otherwise it must be an active unit of the main organisation. Note: it cannot be cleared to `null`. |
  | `inStaff` | bool | no | |
  | `active` | bool | no | `false` is refused for the main organisation. Note: deactivating a subordinate organisation does not check for its units or staff. |
- **Response:** the updated [Organization object](#organization-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"code and parentId cannot be changed"` |
  | 400 | `ERR-VALIDATION` | i18n.Text errors for `name` or `shortName` |
  | 404 | `ERR-NOT-FOUND` | No organisation has this id. Checked after the body validation above. |
  | 400 | `ERR-VALIDATION` | `"typeId: no such active value"` |
  | 400 | `ERR-VALIDATION` | `"the main organisation has no curator unit"` |
  | 400 | `ERR-VALIDATION` | `"curatorUnitId must be an active unit of the main organisation"` |
  | 400 | `ERR-VALIDATION` | `"the main organisation cannot be made inactive"` |
- **Side effects:** audit `object_type = "organization"`, `details = {"op": "updated"}`. The change runs under the structure lock.

### Units

#### `GET /api/v1/org-units`
Lists the units of one organisation as a flat list. The client builds the tree from `parentId`.
- **Who:** Read access.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `organizationId` | int64 (query) | yes | The organisation whose units to list. A missing, malformed or `0` value gives a 400. |
  | `all` | `"true"` (query) | no | Include inactive units. Applies to administrators only and is ignored for others. |
- **Request body:** none.
- **Response:** an array of [Unit objects](#unit-object), ordered by `depth`, then `sortOrder`, then `id`, so parents come before children. An unknown organisation gives `[]`.
  ```json
  [ { "id": 3, "organizationId": 1, "parentId": null, "name": { "uz": "Rahbariyat" }, "label": "Rahbariyat", "typeId": 20,
      "headPositionId": null, "staffCount": null, "actualCount": 2, "sortOrder": 0, "validFrom": null, "validTo": null,
      "active": true, "depth": 0 } ]
  ```
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"organizationId is required"` |
- **Side effects:** none.

#### `POST /api/v1/org-units`
Creates a unit.
- **Who:** Admin.
- **Path / query parameters:** none.
- **Request body:**
  ```json
  {
    "organizationId": 1,
    "parentId": 3,
    "name": { "uz": "Moliya bo'limi", "ru": "Финансовый отдел" },
    "typeId": 21,
    "headPositionId": 5,
    "staffCount": 8,
    "sortOrder": 10,
    "validFrom": "2026-01-01",
    "validTo": "",
    "active": true
  }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `organizationId` | int64 | yes | Must be an active organisation. |
  | `parentId` | int64 \| null | no | `null` or omitted makes a top unit. Otherwise it must be an active unit of the **same** organisation. |
  | `name` | i18n.Text | yes | i18n.Text rules. |
  | `typeId` | int64 | yes | Must be an active `reference_item` of kind `UNIT_TYPE`. |
  | `headPositionId` | int64 | no | `0`, `null` or omitted means none. Otherwise it must be an active position. |
  | `staffCount` | int \| null | no | Must be ≥ 0. |
  | `sortOrder` | int | no | Default `0`. |
  | `validFrom` | string (date) | no | `""` or `null` means none. |
  | `validTo` | string (date) | no | `""` or `null` means none. Note: it is not checked against `validFrom`. |
  | `active` | bool | no | Default `true`. |
- **Response:** the created [Unit object](#unit-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"organizationId and typeId are required"` |
  | 400 | `ERR-VALIDATION` | i18n.Text errors for `name` |
  | 400 | `ERR-VALIDATION` | `"organizationId: no such active organisation"` |
  | 400 | `ERR-VALIDATION` | `"parentId must be an active unit of the same organisation"` |
  | 400 | `ERR-VALIDATION` | `"typeId: no such active value"` |
  | 400 | `ERR-VALIDATION` | `"headPositionId: no such active position"` |
  | 400 | `ERR-VALIDATION` | `"staffCount cannot be negative"` |
  | 400 | `ERR-VALIDATION` | A `validFrom` or `validTo` date error |
- **Side effects:** inserts the closure rows for the new unit. Audit `object_type = "org_unit"`, `details = {"op": "created"}`. Runs under the structure lock.

#### `PATCH /api/v1/org-units/{id}`
Changes a unit's own fields. Fields that are omitted or `null` are left unchanged. To change the parent, use `/move`.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The unit id. |
- **Request body:**
  ```json
  { "name": { "uz": "Moliya va hisob bo'limi" }, "headPositionId": 0, "staffCount": 10, "validTo": "", "active": false }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `organizationId` | — | — | **Must not be sent.** A non-null value gives a 400. |
  | `parentId` | — | — | **Must not be sent.** A non-null value gives a 400. |
  | `name` | i18n.Text | no | Replaces the whole object. |
  | `typeId` | int64 | no | Must be an active `UNIT_TYPE`. |
  | `headPositionId` | int64 | no | `0` clears it. Any other value must be an active position. |
  | `staffCount` | int | no | Must be ≥ 0. It cannot be cleared to null. |
  | `sortOrder` | int | no | |
  | `validFrom` | string (date) | no | `""` clears it. |
  | `validTo` | string (date) | no | `""` clears it. |
  | `active` | bool | no | `false` is refused while the unit has active sub-units or active staff (see Errors). Note: reactivating a unit under an inactive parent is not prevented. |
- **Response:** the updated [Unit object](#unit-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"organizationId and parentId cannot be changed here; use move"` |
  | 400 | `ERR-VALIDATION` | i18n.Text errors for `name`, `"typeId: no such active value"`, `"headPositionId: no such active position"`, `"staffCount cannot be negative"`, or a date error |
  | 409 | `MSG-14` | `active: false` was sent while the unit has employments that are not yet ended (open, or ending today or later, including future-dated ones) for `ACTIVE` employees, or has active child units. |
  | 404 | `ERR-NOT-FOUND` | No unit has this id. Checked after the checks above. |
- **Side effects:** audit `object_type = "org_unit"`, `details = {"op": "updated"}`. Runs under the structure lock.

#### `POST /api/v1/org-units/{id}/move`
Moves a unit, with its whole subtree, under another parent in the same organisation or to the top level. Role scopes follow at once, because they are evaluated through the closure table.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The unit to move. |
- **Request body:**
  ```json
  { "parentId": 4 }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `parentId` | int64 \| null | no | `null` or omitted means the top of the organisation. Otherwise it must be an active unit of the same organisation and not the unit itself or one of its descendants. Note: `{}` therefore moves the unit to the top. |
- **Response:** the moved [Unit object](#unit-object), with the new `parentId` and `depth`.
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 404 | `ERR-NOT-FOUND` | No unit has this id. |
  | 400 | `ERR-VALIDATION` | `"parentId must be an active unit of the same organisation"` |
  | 400 | `MSG-15` | The new parent is the unit itself or is inside its subtree. |
- **Side effects:** updates `parent_id` and rebuilds the closure rows for the subtree. Audit `object_type = "org_unit"`, `details = {"op": "moved", "from": <old parentId or null>, "to": <new parentId or null>}`. Runs under the structure lock. Note: inactive units can be moved.

#### `GET /api/v1/org-units/{id}/employees`
Lists the active people who currently work in a unit, optionally including its sub-units. This is used to pick task executors.
- **Who:** Read access.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The unit id. |
  | `recursive` | `"true"` (query) | no | Also include everyone in every unit below this one. |
- **Request body:** none.
- **Response:** an array of [Employee objects](#employee-object-list-item), ordered by `fullName` then `id`. Only employees with `status = ACTIVE` are included, and only if they have a **current** employment, primary or not, in the unit (or subtree). An unknown unit gives `[]`, not 404. Note: `unitId`, `unitName` and the other workplace fields show the person's *primary* workplace, which may be a different unit from the one queried.
  ```json
  [ { "id": 42, "fullName": "Karimov Aziz Botirovich", "login": "a.karimov", "email": null, "phone": null, "pinfl": null,
      "locale": "uz", "status": "ACTIVE", "hasPassword": true, "unitId": 12, "unitName": "Moliya bo'limi",
      "positionId": 5, "positionName": "Bo'lim boshlig'i", "organizationName": "Qo'mita" } ]
  ```
- **Errors:** only the common errors.
- **Side effects:** none.

### Positions

#### `GET /api/v1/positions`
Lists the job positions.
- **Who:** Read access.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `all` | `"true"` (query) | no | Include inactive positions. Applies to administrators only. |
- **Request body:** none.
- **Response:** an array of [Position objects](#position-object), ordered by `rank` then `id`.
  ```json
  [ { "id": 5, "code": "HEAD-DEP", "name": { "uz": "Bo'lim boshlig'i" }, "label": "Bo'lim boshlig'i",
      "category": "HEAD", "rank": 10, "defaultRole": "HEAD", "active": true } ]
  ```
- **Errors:** only the common errors.
- **Side effects:** none.

#### `POST /api/v1/positions`
Creates a position.
- **Who:** Admin.
- **Path / query parameters:** none.
- **Request body:**
  ```json
  { "code": "SPEC-1", "name": { "uz": "Bosh mutaxassis" }, "category": "SPECIALIST", "rank": 20, "defaultRole": "EXECUTOR", "active": true }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `code` | string | yes | Must match the code pattern. Must be unique across positions. |
  | `name` | i18n.Text | yes | i18n.Text rules. |
  | `category` | string | yes | `HEAD` \| `SPECIALIST` \| `ASSISTANT`, case-sensitive. |
  | `rank` | int | no | Default `0`. Any integer is accepted, including negative values. |
  | `defaultRole` | string | no | `GIVER` \| `EXECUTOR` \| `HEAD` \| `ADMIN`. `""` or `null` means none. |
  | `active` | bool | no | Default `true`. |
- **Response:** the created [Position object](#position-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"code: 1–30 letters, digits, '-' or '_'"` |
  | 400 | `ERR-VALIDATION` | i18n.Text errors for `name` |
  | 400 | `ERR-VALIDATION` | `"category must be HEAD, SPECIALIST or ASSISTANT"` |
  | 400 | `ERR-VALIDATION` | `"defaultRole must be GIVER, EXECUTOR, HEAD or ADMIN"` |
  | 400 | `MSG-17` | The `code` is already taken. |
- **Side effects:** audit `object_type = "job_position"`, `details = {"op": "created", "code": "<code>"}`.

#### `PATCH /api/v1/positions/{id}`
Changes a position. Fields that are omitted or `null` are left unchanged.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The position id. |
- **Request body:**
  ```json
  { "name": { "uz": "Yetakchi mutaxassis" }, "category": "SPECIALIST", "rank": 25, "defaultRole": "", "active": false }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `code` | — | — | **Must not be sent.** A non-null value gives a 400. |
  | `name` | i18n.Text | no | Replaces the whole object. |
  | `category` | string | no | `HEAD` \| `SPECIALIST` \| `ASSISTANT` |
  | `rank` | int | no | |
  | `defaultRole` | string | no | `""` clears it. Otherwise one of `GIVER` \| `EXECUTOR` \| `HEAD` \| `ADMIN`. |
  | `active` | bool | no | Deactivating is allowed even if the position is in use. |
- **Response:** the updated [Position object](#position-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"code cannot be changed"` |
  | 400 | `ERR-VALIDATION` | i18n.Text errors for `name` |
  | 400 | `ERR-VALIDATION` | `"category must be HEAD, SPECIALIST or ASSISTANT"` |
  | 400 | `ERR-VALIDATION` | `"defaultRole must be GIVER, EXECUTOR, HEAD or ADMIN"` |
  | 404 | `ERR-NOT-FOUND` | No position has this id. |
- **Side effects:** audit `object_type = "job_position"`, `details = {"op": "updated"}`.

#### `DELETE /api/v1/positions/{id}`
Hard-deletes a position that nothing references. A position that is in use should be made inactive instead.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The position id. |
- **Request body:** none.
- **Response:** `true`
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 409 | `ERR-CONFLICT` | `"the position is in use; make it inactive instead"`. Any foreign key references the position, for example an employment (past or present) or a unit's `headPositionId`. |
  | 404 | `ERR-NOT-FOUND` | No position has this id. |
- **Side effects:** audit `object_type = "job_position"`, `details = {"op": "deleted"}`.

### Employees

#### `GET /api/v1/employees`
Returns a paged, searchable list of employees.
- **Who:** Read access.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `q` | string (query) | no | A search text split on whitespace. Only the **first 5 words** are used, and **every** word must match. A word matches, case-insensitively and as a substring in any alphabet, if it appears in `fullName`, `login`, or the name (in any language) of the unit, organisation or position of a **current** employment. A word also matches if it equals `pinfl` exactly or equals the organisation `code` case-insensitively. `%` and `_` are treated literally. |
  | `unitId` | int64 (query) | no | Only people with a current employment, primary or not, in this unit **or any unit below it**. A malformed value or `0` is ignored. |
  | `status` | string (query) | no | `ACTIVE` or `LEFT`. If empty, both are included. |
  | `page` | int (query) | no | 0-based. Default `0`, and negative values are treated as `0`. |
  | `size` | int (query) | no | Default `20`. Values ≤ 0 become `20` and values > 200 become `200`. |
- **Request body:** none.
- **Response:** an array of [Employee objects](#employee-object-list-item), ordered by `fullName` then `id`. The envelope also has `paging: {"page", "size", "total"}` and `totalCount` = `total`.
  ```json
  [ { "id": 42, "fullName": "Karimov Aziz Botirovich", "login": "a.karimov", "email": null, "phone": null,
      "pinfl": "12345678901234", "locale": "uz", "status": "ACTIVE", "hasPassword": true, "unitId": 12,
      "unitName": "Moliya bo'limi", "positionId": 5, "positionName": "Bo'lim boshlig'i", "organizationName": "Qo'mita" } ]
  ```
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"status must be ACTIVE or LEFT"` |
- **Side effects:** none.

#### `POST /api/v1/employees`
Registers a person. If no password is given, the person can sign in only through SSO. Creating an employee does not create employments or roles; add those with the endpoints below.
- **Who:** Admin.
- **Path / query parameters:** none.
- **Request body:**
  ```json
  {
    "fullName": "Karimov Aziz Botirovich",
    "login": "a.karimov",
    "email": "a.karimov@example.uz",
    "phone": "+998901234567",
    "pinfl": "12345678901234",
    "locale": "uz",
    "password": "a-long-initial-password"
  }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `fullName` | string | yes | Trimmed. Must be 1–200 characters. |
  | `login` | string | yes | Must match `^[A-Za-z0-9][A-Za-z0-9._@-]{2,59}$` (3–60 characters). Must be unique, case-insensitively. Stored as sent, not lower-cased. |
  | `email` | string | no | `""` or `null` means none. Must match `^[^@\s]+@[^@\s]+\.[^@\s]+$`. Must be unique, case-insensitively. |
  | `phone` | string | no | `""` or `null` means none. At most 30 bytes. No format check. |
  | `pinfl` | string | no | `""` or `null` means none. Must be exactly 14 digits. Must be unique. |
  | `locale` | string | no | `uz` \| `uz-Cyrl` \| `ru`. Default `uz`. |
  | `password` | string | no | `""` or `null` means no local password. Otherwise at least 10 characters and at most 200 bytes. The password is stored hashed. |
- **Response:** the [Employee detail object](#employee-detail-object) of the new employee. `employments`, `roles` and `identities` are `[]`.
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"fullName and login are required"` |
  | 400 | `ERR-VALIDATION` | `"login: 3–60 letters, digits, '.', '_', '-' or '@'"` |
  | 400 | `ERR-VALIDATION` | `"fullName: 1–200 characters"` |
  | 400 | `ERR-VALIDATION` | `"email is not a valid address"` |
  | 400 | `ERR-VALIDATION` | `"pinfl must be 14 digits"` |
  | 400 | `ERR-VALIDATION` | `"locale must be uz, uz-Cyrl or ru"` |
  | 400 | `ERR-VALIDATION` | `"phone is too long"` |
  | 400 | `ERR-VALIDATION` | `"password must be at least 10 characters"`. This is also the message when the password is over 200 bytes. |
  | 400 | `MSG-17` | The login or email is already used by another employee. The same code is used for both. |
  | 400 | `ERR-VALIDATION` | `"pinfl is already used by another employee"` |
- **Side effects:** audit `object_type = "employee"`, `details = {"op": "created", "login": "<login>"}`.

#### `GET /api/v1/employees/{id}`
Returns one employee with all their employments, role assignments and linked SSO accounts.
- **Who:** Read access.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:** none.
- **Response:** an [Employee detail object](#employee-detail-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 404 | `ERR-NOT-FOUND` | No employee has this id. |
- **Side effects:** none.

#### `PATCH /api/v1/employees/{id}`
Changes personal data. Fields that are omitted or `null` are left unchanged. The login is fixed because the audit log uses it to name the person.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:**
  ```json
  { "fullName": "Karimov Aziz", "email": "", "phone": "+998901112233", "pinfl": "12345678901234", "locale": "ru" }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `login` | — | — | **Must not be sent.** A non-null value gives a 400. |
  | `password` | — | — | **Must not be sent, even as `""`.** Use `/password` instead. |
  | `fullName` | string | no | Trimmed. Must be 1–200 characters. |
  | `email` | string | no | `""` clears it. Otherwise the same rules as on create. |
  | `phone` | string | no | `""` clears it. At most 30 bytes. |
  | `pinfl` | string | no | `""` clears it. Otherwise exactly 14 digits. |
  | `locale` | string | no | `uz` \| `uz-Cyrl` \| `ru` |
- **Response:** the updated [Employee detail object](#employee-detail-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"login cannot be changed"` |
  | 400 | `ERR-VALIDATION` | `"use the password endpoint to set a password"` |
  | 400 | `ERR-VALIDATION` | A field rule error, with the same messages as on create |
  | 400 | `MSG-17` | The email is already used by another employee. |
  | 400 | `ERR-VALIDATION` | `"pinfl is already used by another employee"` |
  | 404 | `ERR-NOT-FOUND` | No employee has this id. |
- **Side effects:** audit `object_type = "employee"`, `details = {"op": "updated"}`. Note: employees with status `LEFT` can also be edited.

#### `POST /api/v1/employees/{id}/password`
Sets a new local password, clears any sign-in lock, and ends all of the person's sessions.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:**
  ```json
  { "password": "new-long-password" }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `password` | string | yes | At least 10 characters and at most 200 bytes. |
- **Response:** `true`
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"password must be at least 10 characters"`. This covers missing, too short and too long passwords. |
  | 404 | `ERR-NOT-FOUND` | No employee has this id. |
- **Side effects:** all in one transaction:
  - `password_hash` is replaced.
  - `failed_logins` is set to `0` and `locked_until` to `null`.
  - **Every open session of the employee is revoked** (`revoked_at = now()`, and the stored provider token is cleared).

  Audit `object_type = "employee"`, `details = {"op": "password set"}`. Note: if administrators set their own password, their current session is revoked as well. Note: there is no status check, so the password of a `LEFT` employee can be set, but that person still cannot sign in.

#### `POST /api/v1/employees/{id}/sessions/revoke`
Signs the person out everywhere.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:** none.
- **Response:**
  ```json
  { "sessionsEnded": 3 }
  ```

  | field | type | notes |
  |---|---|---|
  | `sessionsEnded` | int64 | The number of sessions revoked. |
- **Errors:** only the common errors. Note: an unknown employee id is **not** a 404. The request succeeds with `sessionsEnded: 0` and still writes an audit entry.
- **Side effects:** every open session of the employee gets `revoked_at = now()` and the provider token is cleared. Audit `object_type = "employee"`, `details = {"op": "sessions revoked", "count": <n>}`.

#### `POST /api/v1/employees/{id}/dismiss`
Marks the person as having left. They can no longer sign in by any method, and their history stays in the system.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:** none.
- **Response:**
  ```json
  { "tasksToReassign": 4, "sessionsEnded": 1 }
  ```

  | field | type | notes |
  |---|---|---|
  | `tasksToReassign` | int64 | The open tasks that were newly flagged `needs_reassign` because this person was an executor on them. |
  | `sessionsEnded` | int64 | The number of sessions revoked. |
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 404 | `ERR-NOT-FOUND` | No employee has this id. |
  | 409 | `ERR-CONFLICT` | `"the employee has already left"` |
  | 409 | `MSG-18` | The person holds an `ADMIN` assignment that has not expired (`validTo` null or ≥ today), and no other `ACTIVE` employee holds an `ADMIN` role that is valid today. |
- **Side effects:** all in one transaction, under the structure lock:
  - `status` is set to `LEFT`.
  - Every open employment is closed with `endDate = max(today, startDate)`.
  - Every open session is revoked (`revoked_at = now()`, provider token cleared).
  - All of the person's notification channels are disabled (`employee_channel.enabled = false`).
  - Every open task (`completed_at` null, not already flagged) where the person is a current executor (not removed, status not `RELEASED`) is flagged `needs_reassign = true`. For each such task, an `NTF-13` notification is created for the task giver, with payload `{"number": <task number>, "employee": "<full name>"}`.

  Audit `object_type = "employee"`, `details = {"op": "dismissed", "tasksToReassign": <n>}`. Note: role assignments and linked identities are **not** removed.

### Employments (workplaces)

#### `POST /api/v1/employees/{id}/employments`
Appoints a person to a unit and position. A new **primary** employment is a transfer: the previous open primary employment is closed on the day before the new start date and stays in the history.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:**
  ```json
  { "unitId": 12, "positionId": 5, "startDate": "2026-12-15", "isPrimary": true }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `unitId` | int64 | yes | Must be an active unit. A missing value is `0`, which fails this check. |
  | `positionId` | int64 | yes | Must be an active position. |
  | `startDate` | string (date) | no | `""` or omitted means today. Past and future dates are allowed. For a primary employment, it must be later than the `startDate` of the current open primary employment. |
  | `isPrimary` | bool | no | Default `true`. |
  | `endDate` | — | — | Ignored here. It is used only by `PATCH /employments/{id}`. |
- **Response:**
  ```json
  { "employee": { "id": 42, "fullName": "...", "employments": [ ], "roles": [ ], "identities": [ ] }, "suggestedRole": "HEAD" }
  ```

  | field | type | notes |
  |---|---|---|
  | `employee` | [Employee detail object](#employee-detail-object) | The employee after the change. |
  | `suggestedRole` | string, nullable | The position's `defaultRole`. It is **not** assigned automatically: the client may offer to call `POST /employees/{id}/roles`. |
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | A `startDate` date error |
  | 404 | `ERR-NOT-FOUND` | No employee has this id. |
  | 409 | `ERR-CONFLICT` | `"the employee has left"` |
  | 400 | `ERR-VALIDATION` | `"unitId: no such active unit"` |
  | 400 | `ERR-VALIDATION` | `"positionId: no such active position"` |
  | 400 | `ERR-VALIDATION` | `"startDate must be after the start of the current primary workplace"`. Applies to primary employments only. |
- **Side effects:** for a primary employment, the previous open primary employment gets `end_date = startDate - 1`. Because an employment counts as current from its start to its end date inclusive, a future-dated transfer changes nothing visible until that day. The new employment row is then inserted. Audit `object_type = "employee"`, `object_id` = the employee id, `details = {"op": "workplace added", "unitId": …, "positionId": …, "primary": true|false}`. Runs under the structure lock. Note: non-primary employments are not checked for overlap with existing ones.

#### `PATCH /api/v1/employments/{id}`
Closes an open employment on a given date.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employment id, as listed in `employments[].id`. |
- **Request body:** the request is decoded as the employment input, but only `endDate` is used. A body is required: send at least `{}`.
  ```json
  { "endDate": "2026-12-31" }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `endDate` | string (date) | no | `""`, `null` or omitted means today. Must not be before the employment's `startDate`. Future dates are allowed. |
  | `unitId`, `positionId`, `startDate`, `isPrimary` | — | — | Ignored. |
- **Response:** `true`
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | An `endDate` date error |
  | 409 | `ERR-CONFLICT` | `"no open workplace with this id, or endDate is before its start"`. Note: this is also the response for an employment id that does not exist (409, not 404) and for an employment that is already closed. |
- **Side effects:** sets `end_date`. Audit `object_type = "employee"`, `object_id` = the owning employee's id, `details = {"op": "workplace ended", "employmentId": <id>}`. Note: there is no check on the employee's status, and no structure lock is taken.

### Roles

#### `POST /api/v1/employees/{id}/roles`
Gives a person a role. A scope unit limits a `GIVER` or `HEAD` role to that unit and everything below it. Without a scope, the role covers the whole organisation. The change takes effect on the person's next request, because roles are re-read for every request.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:**
  ```json
  { "role": "HEAD", "scopeUnitId": 12, "validFrom": "2026-12-01", "validTo": null }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `role` | string | yes | `GIVER` \| `EXECUTOR` \| `HEAD` \| `ADMIN`, case-sensitive. |
  | `scopeUnitId` | int64 \| null | no | Must be an active unit. **Not allowed** for `EXECUTOR` or `ADMIN`. |
  | `validFrom` | string (date) | no | `""` or `null` means unbounded. |
  | `validTo` | string (date) | no | `""` or `null` means unbounded. Must not be before `validFrom`. |
- **Response:** the updated [Employee detail object](#employee-detail-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"role must be GIVER, EXECUTOR, HEAD or ADMIN"` |
  | 400 | `ERR-VALIDATION` | `"the EXECUTOR role has no scope unit"` or `"the ADMIN role has no scope unit"` |
  | 400 | `ERR-VALIDATION` | A `validFrom` or `validTo` date error |
  | 400 | `ERR-VALIDATION` | `"validTo is before validFrom"` |
  | 404 | `ERR-NOT-FOUND` | No employee has this id. |
  | 409 | `ERR-CONFLICT` | `"the employee has left"` |
  | 400 | `ERR-VALIDATION` | `"scopeUnitId: no such active unit"` |
  | 409 | `ERR-CONFLICT` | `"the employee already has this role with this scope"`: an assignment with the same role and scope already exists and has not expired (`validTo` null or ≥ today). Future-dated assignments count as well. |
- **Side effects:** inserts a `role_assignment` row with `created_by` = the caller. Audit `object_type = "employee"`, `object_id` = the employee id, `details = {"op": "role added", "role": "<role>", "scopeUnitId": <id or null>}`. Runs under the structure lock.

#### `DELETE /api/v1/role-assignments/{id}`
Takes a role away by hard-deleting the assignment row. The last active administrator keeps the role.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The role assignment id, as listed in `roles[].id`. |
- **Request body:** none.
- **Response:** `true`
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 404 | `ERR-NOT-FOUND` | No assignment has this id. |
  | 409 | `MSG-18` | The assignment is `ADMIN`, and once it is removed no `ACTIVE` employee would hold an `ADMIN` assignment that is valid today. Note: this applies even when the assignment being removed is itself expired or not yet valid. |
- **Side effects:** deletes the row. Audit `object_type = "employee"`, `object_id` = the employee who held the role, `details = {"op": "role removed", "role": "<role>"}`. Runs under the structure lock.

### Linked sign-in accounts (SSO identities)

#### `POST /api/v1/employees/{id}/identities`
Links an account at an outside sign-in provider to this employee.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:**
  ```json
  { "providerId": 2, "externalSubject": "a1b2c3d4" }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `providerId` | int64 | yes | Must be an `auth_provider` whose `type` is not `LOCAL`. Disabled providers are accepted. |
  | `externalSubject` | string | yes | Trimmed. Must be 1–200 bytes. This is the account id at the provider. The pair (`providerId`, `externalSubject`) must be unique across all employees. |
- **Response:** the updated [Employee detail object](#employee-detail-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"externalSubject: 1–200 characters"` |
  | 400 | `ERR-VALIDATION` | `"providerId: no such outside provider"` |
  | 409 | `ERR-CONFLICT` | `"this account is already linked to an employee"` |
  | 404 | `ERR-NOT-FOUND` | No employee has this id. This is detected from the foreign-key violation on insert. |
- **Side effects:** audit `object_type = "employee"`, `details = {"op": "identity linked", "providerId": <id>}`. Note: the employee's status is not checked, so an account can be linked to a `LEFT` employee.

#### `DELETE /api/v1/identities/{id}`
Removes a linked SSO account by hard-deleting it.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The identity id, as listed in `identities[].id`. |
- **Request body:** none.
- **Response:** `true`
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 404 | `ERR-NOT-FOUND` | No identity has this id. |
- **Side effects:** audit `object_type = "employee"`, `object_id` = the owning employee's id, `details = {"op": "identity unlinked"}`. Note: the employee's existing sessions are not revoked.

### Structure import (one-time Excel load)

The starting structure is loaded once from a workbook. The workbook can contain organisation and unit types, positions, organisations and the unit tree. The load is allowed only while **no organisation exists**; after that, the structure is changed through the endpoints above. The whole file is checked first, and every problem is reported with its sheet, row and column. Nothing is written unless the file has no problems, and then everything is written in one transaction.

#### `GET /api/v1/structure-import`
Reports whether the one-time import may still run.
- **Who:** Admin.
- **Path / query parameters:** none.
- **Request body:** none.
- **Response:**
  ```json
  { "allowed": true }
  ```

  | field | type | notes |
  |---|---|---|
  | `allowed` | bool | `true` while the `organization` table is empty, including inactive organisations. |
- **Errors:** only the common errors.
- **Side effects:** none.

#### `GET /api/v1/structure-import/template.xlsx`
Downloads an empty workbook to fill in.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `lang` | string (query) | no | The language of the instructions sheet. This is the general language parameter (`uz` \| `uz-Cyrl` \| `ru`) and is useful here because a download is a page navigation with no `Accept-Language` header. |
- **Request body:** none.
- **Response:** **not JSON.** The body is the `.xlsx` file itself.
  - `Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`
  - `Content-Disposition: attachment; filename="structure.xlsx"`
  - `Cache-Control: no-store`

  Workbook contents:
  1. An instructions sheet whose name is localized (`IMP-GUIDE-SHEET`, e.g. "Yo'riqnoma" in Uzbek), with the guide lines `IMP-GUIDE-1`, `IMP-GUIDE-2`, … in column A.
  2. The sheets `types`, `positions`, `organizations` and `units`, each with a bold header row and a frozen first row. The columns are listed under `POST /structure-import` below.
  3. `types` is pre-filled with every active `ORG_TYPE` and `UNIT_TYPE`. `positions` is pre-filled with every active position. The file may refer to these.
  4. Drop-down lists, for rows 2–5001: `types.kind` (`ORG_TYPE`, `UNIT_TYPE`), `positions.category` (`HEAD`, `SPECIALIST`, `ASSISTANT`), `positions.default_role` (`GIVER`, `EXECUTOR`, `HEAD`, `ADMIN`) and `organizations.in_staff` (`ha`, `yo'q`).
- **Errors:** only the common errors, sent as the JSON envelope. They include a 500 if reading the existing types or positions fails. Note: the template is served even when the import is no longer allowed.
- **Side effects:** none.

#### `POST /api/v1/structure-import`
Uploads the filled workbook. With `dryRun=true`, the file is only checked. Otherwise it is checked and, if there are no problems, loaded.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `dryRun` | `"true"` (query) | no | Only validate and preview. Nothing is written. |
- **Request body:** `multipart/form-data` with one file field:

  | field | type | required | rules |
  |---|---|---|---|
  | `file` | file (.xlsx) | yes | An Excel Open XML workbook. Must be at most **5 MiB**: the request body is capped at 5 MiB + 64 KiB. Sheet names must be exactly `types`, `positions`, `organizations` and `units`. |

  Example: `curl -b cookie.txt -F "file=@structure.xlsx" "https://host/api/v1/structure-import?dryRun=true"`

  **General sheet rules:**
  - Row 1 is the header. Headers are matched after trimming and lower-casing, columns may appear in any order, and extra columns are ignored.
  - A missing column is reported as a problem at row 1, with the column name.
  - Cells are trimmed. A row whose known columns are all empty is skipped.
  - A sheet with more than 5000 data rows is reported as one problem (row 0), and that sheet's rows are not read.
  - `types` and `positions` are optional sheets. `organizations` and `units` are required: if either is missing or empty, the problem is reported at row 0.
  - Name columns: `name_uz` is required. `name_uz_cyrl` and `name_ru` are optional. Each name can be at most 500 characters.
  - Codes follow the code pattern (1–30 characters, `[A-Za-z0-9][A-Za-z0-9_-]*`).
  - Integer cells must be non-negative integers. A trailing `.0` is accepted.

  **Sheet `types`**, optional:

  | column | required | rules |
  |---|---|---|
  | `kind` | yes | `ORG_TYPE` or `UNIT_TYPE`, case-insensitive. |
  | `code` | yes | Code pattern. Must be unique per kind within the file. If an active type with the same kind and code already exists, it is **reused** and its names are not updated. |
  | `name_uz` | yes | |
  | `name_uz_cyrl` | no | |
  | `name_ru` | no | |

  **Sheet `positions`**, optional:

  | column | required | rules |
  |---|---|---|
  | `code` | yes | Code pattern. Must be unique within the file. An existing active position with the same code is **reused** and not updated. |
  | `name_uz` | yes | |
  | `name_uz_cyrl` | no | |
  | `name_ru` | no | |
  | `category` | yes | `HEAD`, `SPECIALIST` or `ASSISTANT`, case-insensitive. |
  | `rank` | no | A non-negative integer. Default `0`. |
  | `default_role` | no | `GIVER`, `EXECUTOR`, `HEAD`, `ADMIN` or empty, case-insensitive. |

  **Sheet `organizations`**, required:

  | column | required | rules |
  |---|---|---|
  | `code` | yes | Code pattern. Must be unique within the file. |
  | `name_uz` | yes | |
  | `name_uz_cyrl` | no | |
  | `name_ru` | no | |
  | `type` | yes | An `ORG_TYPE` code, either from the `types` sheet or already active in the system. |
  | `parent` | conditional | The `code` of the parent organisation. **Exactly one** row must leave it empty, and that row is the main organisation. The parent must exist in this sheet and must not be the row itself. Parent chains must not form a cycle. |
  | `curator_unit` | conditional | A unit `key` from the `units` sheet. It must be empty for the main organisation and is required for every other row. The unit must belong to the main organisation. |
  | `in_staff` | no | Empty, `ha`, `yes`, `да`, `ҳа`, `1`, `true` or `+` mean true. `yo'q`, `yo‘q`, `yoq`, `no`, `нет`, `йўқ`, `0`, `false` or `-` mean false. Case-insensitive. Empty means true. |

  **Sheet `units`**, required:

  | column | required | rules |
  |---|---|---|
  | `key` | yes | A unique key within the file, at most 100 characters. It is stored as the unit's `external_id`. A row without a key is reported and skipped. |
  | `organization` | yes | An organisation `code` from the `organizations` sheet. |
  | `parent` | no | The `key` of the parent unit. Empty means a top unit. The parent must exist, must not be the row itself, must belong to the **same** organisation, and must not form a cycle. |
  | `name_uz` | yes | |
  | `name_uz_cyrl` | no | |
  | `name_ru` | no | |
  | `type` | yes | A `UNIT_TYPE` code, from the `types` sheet or already active in the system. |
  | `head_position` | no | A position `code`, from the `positions` sheet or already active in the system. |
  | `staff` | no | A non-negative integer: the planned headcount. |
  | `sort` | no | A non-negative integer. Default `0`. |

  Note: organisations are imported without a short name and are always active. Units are imported without `validFrom` or `validTo` and are always active.

- **Response:** this is a 200 both when problems were found and when the file was loaded. Check `applied`.
  ```json
  {
    "applied": false,
    "counts": { "types": 3, "typesExisting": 2, "positions": 10, "positionsExisting": 0, "organizations": 4, "units": 57 },
    "problems": [
      { "sheet": "units", "row": 14, "column": "parent", "message": "«DEP-9» birligi units varag'ida yo'q" }
    ],
    "preview": [
      { "organization": "Qo'mita", "name": "Rahbariyat", "type": "Boshqaruv", "depth": 0, "staff": null },
      { "organization": "Qo'mita", "name": "Moliya bo'limi", "type": "Bo'lim", "depth": 1, "staff": 8 }
    ]
  }
  ```

  | field | type | notes |
  |---|---|---|
  | `applied` | bool | `true` only when the structure was written: not a dry run and `problems` was empty. |
  | `counts.types` | int | The new types the file would create. |
  | `counts.typesExisting` | int | The types in the file that already exist and are reused. |
  | `counts.positions` | int | The new positions. |
  | `counts.positionsExisting` | int | The positions reused. |
  | `counts.organizations` | int | The rows read from `organizations`, not counting duplicates. |
  | `counts.units` | int | The units placed in the tree. Rows on a cycle or orphaned by a missing parent are not counted. |
  | `problems[]` | array | Always present, `[]` if there are none. |
  | `problems[].sheet` | string | The sheet name. |
  | `problems[].row` | int | The spreadsheet row number, where the header is row 1. `0` means the problem concerns the whole sheet or file. |
  | `problems[].column` | string | The column name. `""` when the problem is not about a column. |
  | `problems[].message` | string | **Localized text**, not a code. The underlying codes are `IMP-NO-SHEET`, `IMP-NO-COLUMN`, `IMP-TOO-MANY`, `IMP-REQUIRED`, `IMP-TOO-LONG`, `IMP-BAD-CODE`, `IMP-BAD-NUMBER`, `IMP-BAD-YESNO`, `IMP-BAD-KIND`, `IMP-BAD-CATEGORY`, `IMP-BAD-ROLE`, `IMP-DUPLICATE`, `IMP-UNKNOWN-TYPE`, `IMP-UNKNOWN-POSITION`, `IMP-UNKNOWN-ORG`, `IMP-UNKNOWN-UNIT`, `IMP-PARENT-OTHER-ORG`, `IMP-TWO-ROOTS`, `IMP-NO-ROOT`, `IMP-ROOT-CURATOR`, `IMP-CURATOR-NOT-MAIN` and `IMP-CYCLE`. |
  | `preview[]` | array | The units as a tree, organisation by organisation in file order, parents before children. |
  | `preview[].organization` | string | The organisation name in the request language. |
  | `preview[].name` | string | The unit name in the request language. |
  | `preview[].type` | string | The type's name from the `types` sheet in the request language. If the type is not in the sheet (an existing system type), this falls back to the type **code**. |
  | `preview[].depth` | int | `0` for a top unit. |
  | `preview[].staff` | int, nullable | The `staff` column. |
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | The detail is the localized `IMP-NOT-XLSX` text ("an Excel (.xlsx) file up to 5 MB is expected"). This happens when the body is not multipart, the body is too large, the `file` field is missing, or the file is not a readable xlsx. |
  | 409 | `ERR-CONFLICT` | The detail is the localized `IMP-ALREADY` text. At least one organisation already exists. This is checked before the file is parsed, so it also wins over a bad file, and it is checked again inside the write transaction in case of a concurrent load. Note: this means a `dryRun` is also refused once the structure exists. |
- **Side effects** (only when `applied` is `true`): in one transaction under the structure lock, the following rows are inserted:
  - new `reference_item` types, with `sort_order` = their position in the sheet;
  - new `job_position`s;
  - organisations, with the parent set and `curator_unit_id` filled in after the units exist;
  - `org_unit`s, with `external_id` = `key`, plus their closure rows.

  After commit, one audit entry is written per created object (`object_type` `reference_item`, `job_position`, `organization` or `org_unit`, with `details = {"op": "created", "source": "import"}`). One summary entry is also written: `object_type = "structure"`, `object_id = "0"`, `details = {"op": "imported", "types": n, "positions": n, "organizations": n, "units": n}`. The uploaded multipart temp files are removed after the request.

---

## 4. Tasks

A **task** (topshiriq) is sent by a task giver to one or more executors. Its `status` is computed on every read from the database view `task_v`: `DONE` once `completedAt` is set, otherwise `OVERDUE` when `dueDate` is before today (installation time zone, `edo_today()`), otherwise `IN_PROGRESS`. `daysLeft` is `dueDate - today` (negative when overdue, `null` without a deadline) and `deadlineGroup` is `OVERDUE`, `TODAY`, `NEAR` (1–3 days left) or `null` (completed, no deadline, or more than 3 days left).

**Distribution types** (`distribution`), fixed for the life of the task:

| Value | Name | Executors |
|---|---|---|
| `MAIN_WITH_CO` | 1-tur | exactly one `MAIN` executor and at least one `CO` (co-executor). When the main executor sends the result, the task is "closed by main" (`closedByMain: true`) and co-executors can no longer write. The giver takes the task off control as a whole (`POST /tasks/{id}/release`). |
| `EQUAL` | 2-tur | every executor has role `EQUAL`; each sends a result and is released separately. |

**Executor roles:** `MAIN`, `CO`, `EQUAL`. An executor row has a `status` — `IN_PROGRESS`, `RESULT_SUBMITTED`, `RETURNED`, `RELEASED`, `REMOVED` — except a co-executor, whose `status` is `null` (co-executors send no result and are never released). The task is completed automatically when every active `MAIN`/`EQUAL` executor is `RELEASED`.

**Recurrence** (`recurrence`): `ONCE` (needs `dueDate`), `PERMANENT` (no deadline), or periodic `DAILY`, `EVERY_N_DAYS` (`intervalDays`), `WEEKLY` (`weekday`, 1 = Monday … 7 = Sunday), `MONTHLY` (`monthDay` 1–31; a shorter month uses its last day). A periodic task creates a **series** (`seriesId`): a template holding the text, custom values, files and executors. Each instance is an ordinary task; when an instance is completed, the next instance is created in the same transaction (new number, next deadline moved forward by whole periods so it is not in the past, executors taken from the series template, not from the finished instance), unless the series is `STOPPED` or the next deadline would be after its `endDate` (then the series is stopped). An executor may ask, with their result, to take a series off control (`stopSeries`); the giver approves or rejects it (`series-decision`).

**Inline images:** an image pasted into a task text is stored in the text as the marker `[[img:<fileId>]]`, where `<fileId>` is the id of one of the task's own files (uploaded beforehand through `/files`). When sending a task, every marker must refer to a file listed in `fileIds`. When a series is created and when an instance is created, files are copied and the markers are rewritten to point at the copies. List summaries (`summary` in task and series lists) replace each marker with the picture sign `🖼`.

### Envelope, errors and conventions

All responses use the standard envelope from `internal/response`:

```json
{
  "success": true,
  "timestamp": "07.12.2026 14:05:00",
  "data": { },
  "paging": { "page": 0, "size": 20, "total": 134 },
  "reason": "localized message",
  "code": "ERR-VALIDATION",
  "totalCount": 134
}
```

- `timestamp` is `dd.MM.yyyy HH:mm:ss` in GMT+5.
- **The "Response" examples below are the `data` member.** `data` is omitted when null; `paging` is present only on paged lists (only `GET /tasks` here), where `totalCount` equals `paging.total`; otherwise `totalCount` is `0`.
- On failure `success` is `false`, `code` is the message code and `reason` is the message in the request language. For `ERR-VALIDATION` (400) and `ERR-CONFLICT` (409) the reason embeds an English detail string (shown in quotes in the error tables below), e.g. `"Неверные данные: dueDate is required"`.
- Request language: `?lang=`, else `Accept-Language`, else the user's saved language, else Uzbek Latin (`uz`, `uz-Cyrl`, `ru` supported). It affects `label` fields and `reason`.
- Errors common to every endpoint below (not repeated per endpoint):

| Status | Code | When |
|---|---|---|
| 401 | `AUTH-NO-SESSION` | no valid session cookie |
| 403 | `AUTH-FORBIDDEN` | the route requires the `GIVER` role and the caller lacks it (all `/series`, `POST /tasks`, `/task-numbers`, `/task-drafts` routes) |
| 404 | `ERR-NOT-FOUND` | a numeric path id (`{id}`) is not a positive integer; unknown route |
| 405 | `ERR-METHOD-NOT-ALLOWED` | wrong method on a known route |
| 400 | `ERR-BAD-REQUEST` | the body is not valid JSON for the expected struct (wrong field types) or exceeds 1 MB |
| 500 | `ERR-INTERNAL` | unexpected error (database, invalid number template, etc.) |

- Dates are strings `YYYY-MM-DD`; timestamps (`sentAt`, `completedAt`, `createdAt`, `at`, `uploadedAt`, `stoppedAt`) are RFC 3339 (`2026-12-07T09:15:22.48+05:00`).
- Unknown JSON fields in request bodies are ignored.

**Visibility** (`internal/access.TaskCondition`), used by every task read and every action:

- any employee named as an executor on the task (also after being removed/replaced);
- `GIVER` or `HEAD` role without a scope unit — all tasks;
- `HEAD` with a scope unit — tasks with at least one active executor whose unit (the unit at release for a closed task, otherwise the current unit) is in the scope;
- `GIVER` with a scope unit — the same, plus tasks they gave;
- `ADMIN` — nothing through that role.

A task that exists but is outside the caller's visibility is refused with **403 `MSG-12`** and an `ACCESS_DENIED` record (object type `task`) is written to the audit log.

**"Manage"** (`access.CanManage`) means the caller has the `GIVER` role (any scope). Giver actions require the task to be visible **and** the caller to be a giver; they do **not** require the caller to be the task's own giver. Note: the code comment says this is pending a decision ("any giver who can see a task may manage it").

**Task actions** (`POST/PATCH/DELETE /tasks/{id}/...`) share one wrapper:

- The body is the union struct `actionBody`; each action reads only its fields. The body is decoded only when `Content-Length` is not `0`; an absent body is fine for actions that need no fields. Note: a body-less request sent with chunked encoding (unknown length) is decoded and fails with `400 ERR-BAD-REQUEST`.
- The task row is locked (`select … for update`); the action runs in one transaction with its history, entries and notifications; `version` is incremented by 1.
- **Response of every task action is the updated task card** (same shape as `GET /tasks/{id}`), so the client can redraw without another request.
- Errors common to all task actions: `404 ERR-NOT-FOUND` (task does not exist), `403 MSG-12` (task not visible; audit-logged), and for giver actions `403 AUTH-FORBIDDEN` (visible but caller is not a giver).
- Sub-ids in the path (`{executorId}`, `{fileId}`, `{entryId}`) are parsed leniently: a non-numeric value becomes `0` and ends as `404 ERR-NOT-FOUND` from the lookup.

**Notifications** are rows in `notification` (`recipient_id`, `type`, `task_id`, `payload` JSON). Every task-action payload contains `"number"` (the task number) plus the extra keys listed per endpoint. Types used here: `NTF-01` new task, `NTF-02` next instance of a series, `NTF-03` result sent, `NTF-04` result returned, `NTF-05` released, `NTF-06` task completed, `NTF-07` deadline changed, `NTF-12` reassigned, `NTF-14` reopened, `NTF-15` stop of series requested, `NTF-16` series decision.

**History** lines are rows in `task_history` (`action`, `actor`, `executor`, `old`, `new`, `comment`). Actions written by these endpoints: `SENT`, `RESULT_SUBMITTED`, `ENTRY_ADDED`, `ENTRY_WITHDRAWN`, `FILE_WITHDRAWN`, `RELEASED`, `RETURNED`, `EXECUTOR_REPLACED`, `EXECUTOR_ADDED`, `MAIN_CHANGED`, `DUE_DATE_CHANGED`, `NUMBER_CHANGED`, `REOPENED`, `COMPLETED`, `SERIES_STOPPED`, `SERIES_STOP_REJECTED`. The background job also writes `OVERDUE` lines (actor = system).

---

### List & read

#### `GET /api/v1/tasks`
Paged list of the tasks the caller may see, with filters and sorting.

- **Who:** any signed-in user (`RequireAuth`); rows are limited by visibility (see above).
- **Query parameters:** all optional. The same parser (`FilterFromQuery`) is used by the dashboard and reports.

| Name | Type | Meaning / allowed values |
|---|---|---|
| `page` | int | 0-based page; negative or unparsable → `0` |
| `size` | int | page size; default `20`, `<= 0` or unparsable → `20`, maximum `200` (larger values are capped) |
| `status` | string | `IN_PROGRESS`, `OVERDUE` or `DONE`; anything else → 400 |
| `deadlineGroup` | string | `NEAR`, `TODAY`, `OVERDUE`, or `REST` (= `IN_PROGRESS` with `deadlineGroup` null: more than 3 days left or no deadline); anything else → 400 |
| `docType` | int64 | document type id (note: the name is `docType`, not `docTypeId`) |
| `taskType` | int64 | task type id |
| `form` | int64 | task form id |
| `unitId` | int64 | tasks with an active executor whose unit (unit at release for closed tasks, else current) is this unit or below it |
| `executorId` | int64 | tasks where this employee is an active (not removed) executor |
| `giverId` | int64 | tasks given by this employee |
| `responsible` | bool | `true`: `unitId` and `executorId` count only `MAIN`/`EQUAL` executors (co-executors excluded) |
| `mine` | bool | `true`: only tasks where the caller is an active executor (any role, incl. `CO`) |
| `needsReassign` | bool | `true`: only tasks flagged "needs reassignment" (an unreleased executor has left) |
| `awaitingReview` | bool | `true`: only open tasks with at least one active executor in `RESULT_SUBMITTED` |
| `from` | date | deadline on or after (`dueDate >= from`) |
| `to` | date | deadline on or before |
| `sentFrom` | date | sent on or after this day (in the `app.timezone` setting, default `Asia/Tashkent`) |
| `sentTo` | date | sent on or before this day (same time zone) |
| `q` | string | case-insensitive substring of the number or the text (`%`, `_`, `\` are literal). Note: matched against the raw text, including `[[img:…]]` markers |
| `sort` | string | `dueDate` (default; nulls last, then id desc), `-dueDate`, `sentAt`, `-sentAt`, `number`; anything else → 400 |
| `cf.<code>` | string | custom-field filter, e.g. `cf.priority=HIGH`. The field must be marked filterable (inactive fields included). `MULTI_SELECT`: the stored list contains the value; other types: text equality with the stored value (`BOOLEAN` → `true`/`false`). Only the first value of a repeated parameter is used |

Integer ids that are missing or malformed are ignored (treated as no filter). Booleans are on only for the literal `true`.

- **Request body:** none.
- **Response:** `data` is an array; the envelope carries `paging` and `totalCount`.

```json
[
  {
    "id": 1042,
    "number": "RT-2026-0142",
    "docType": "Rezolyutsiya",
    "taskType": "Nazorat",
    "form": "Yozma",
    "summary": "Hududlar bo'yicha choraklik hisobotni tayyorlang 🖼",
    "giver": "Karimov Aziz",
    "executors": "Tursunov Bekzod, Rahimova Dilnoza",
    "dueDate": "2026-12-10",
    "status": "IN_PROGRESS",
    "daysLeft": 3,
    "deadlineGroup": "NEAR",
    "completedLate": false,
    "needsReassign": false,
    "recurrence": "ONCE",
    "myRole": "CO",
    "awaitingReview": 0,
    "custom": { "priority": "HIGH" }
  }
]
```

| Field | Notes |
|---|---|
| `docType`, `taskType`, `form` | labels in the request language (fallback Uzbek) |
| `summary` | first 200 characters of the text, image markers replaced by `🖼` |
| `executors` | names of active executors, `MAIN` first, then `EQUAL`, then `CO` |
| `dueDate`, `daysLeft`, `deadlineGroup` | `null` when not applicable |
| `myRole` | caller's role if an active executor, else `null` |
| `awaitingReview` | number of active executors in `RESULT_SUBMITTED`; always `0` for a caller without the `GIVER` role |
| `custom` | only values of fields that are active and marked "show in list"; `{}` when none |

- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "sort must be dueDate, -dueDate, sentAt, -sentAt or number" |
| 400 | `ERR-VALIDATION` | "status must be IN_PROGRESS, OVERDUE or DONE" |
| 400 | `ERR-VALIDATION` | "deadlineGroup must be NEAR, TODAY, OVERDUE or REST" |
| 400 | `ERR-VALIDATION` | "`<from|to|sentFrom|sentTo>` must be a date like 2026-12-31" |
| 400 | `ERR-VALIDATION` | "cf.`<code>`: not a filterable field" |

- **Side effects:** none.

#### `GET /api/v1/tasks/{id}`
The full task card.

- **Who:** any signed-in user who may see the task.
- **Path parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `id` | int64 | yes | task id |

- **Request body:** none.
- **Response:**

```json
{
  "id": 1042,
  "number": "RT-2026-0142",
  "docType": { "id": 3, "code": "RT", "label": "Rezolyutsiya" },
  "taskType": { "id": 11, "code": "CONTROL", "label": "Nazorat" },
  "form": { "id": 21, "code": "WRITTEN", "label": "Yozma" },
  "text": "Hududlar bo'yicha choraklik hisobotni tayyorlang.\n[[img:5531]]",
  "basisDocNo": "01-12/345",
  "basisDocDate": "2026-12-01",
  "custom": { "priority": "HIGH" },
  "giver": { "id": 7, "name": "Karimov Aziz" },
  "distribution": "MAIN_WITH_CO",
  "recurrence": "ONCE",
  "dueDate": "2026-12-10",
  "status": "IN_PROGRESS",
  "daysLeft": 3,
  "deadlineGroup": "NEAR",
  "completedAt": null,
  "completedLate": false,
  "needsReassign": false,
  "closedByMain": false,
  "seriesId": null,
  "sentAt": "2026-12-02T10:31:07.512+05:00",
  "version": 4,
  "executors": [
    {
      "id": 2210,
      "employeeId": 45,
      "fullName": "Tursunov Bekzod",
      "unitName": "Moliya bo'limi",
      "role": "MAIN",
      "status": "RESULT_SUBMITTED",
      "removed": false,
      "stopRequested": false,
      "actions": ["return", "replace"]
    },
    {
      "id": 2211,
      "employeeId": 52,
      "fullName": "Rahimova Dilnoza",
      "unitName": "Moliya bo'limi",
      "role": "CO",
      "status": null,
      "removed": false,
      "stopRequested": false,
      "actions": ["replace", "makeMain"]
    }
  ],
  "my": null,
  "canManage": true,
  "actions": ["changeNumber", "changeDueDate", "addExecutor", "release"],
  "files": [
    {
      "id": 5531,
      "name": "hisobot-shakli.png",
      "size": 48213,
      "contentType": "image/png",
      "scanStatus": "CLEAN",
      "uploadedAt": "2026-12-02T10:29:44.1+05:00",
      "uploadedBy": 7,
      "withdrawn": false
    }
  ]
}
```

| Field | Notes |
|---|---|
| `docType`, `taskType`, `form` | `{id, code, label}`; `label` in the request language, fallback Uzbek |
| `text` | `""` when the task has only files; may contain `[[img:<fileId>]]` markers |
| `basisDocNo`, `basisDocDate` | nullable |
| `custom` | custom field values by code; `{}` when none |
| `dueDate`, `daysLeft`, `deadlineGroup` | nullable (`PERMANENT` tasks have no deadline). Note: `daysLeft` is computed from `dueDate` even for a completed task |
| `completedAt` | nullable timestamp |
| `completedLate` | completed after the deadline |
| `needsReassign` | an unreleased executor has left the organisation |
| `closedByMain` | 1-tur: the main executor's result is in; co-executor entries are read-only |
| `seriesId` | nullable; set for instances of a recurring task |
| `version` | incremented by every action |
| `executors` | all executor rows including removed ones; order: active first, then `MAIN`, `EQUAL`, `CO`, then row id. Visible to everyone who sees the task |
| `executors[].id` | the **executor row id** — this is the `{executorId}` used in executor action paths (not the employee id) |
| `executors[].unitName` | unit at release (closed task) or current unit; nullable |
| `executors[].status` | `null` for `CO`; `REMOVED` for a replaced/removed main/equal executor |
| `executors[].stopRequested` | the executor's latest result asks to stop the series and the giver has not decided yet |
| `executors[].actions` | what the caller may do on this executor now; empty unless `canManage`. Values: `release`, `return`, `replace`, `seriesDecision`, `makeMain` |
| `my` | the caller's own active executor place `{executorId, role, status}`, or `null` |
| `canManage` | caller has the `GIVER` role |
| `actions` | task-level actions available now: `submitResult`, `addEntry` (executor); `reopen`, `changeNumber`, `changeDueDate`, `addExecutor`, `release` (giver) |
| `files` | the task's own (basis) files, not withdrawn, by id; download via `/files/{id}/download`. `scanStatus`: `PENDING`, `CLEAN`, `SKIPPED`, `INFECTED` |

How `actions` are computed (the server re-checks every action when it is taken):

- `submitResult`: caller is an active `MAIN`/`EQUAL` executor with status `IN_PROGRESS` or `RETURNED`.
- `addEntry`: task not `DONE` and either caller is `CO` and `closedByMain` is false, or caller is `MAIN`/`EQUAL` and not `RELEASED`.
- Giver only: `reopen` when `DONE`; otherwise `changeNumber`, `changeDueDate` (not for `PERMANENT`), `addExecutor` (not for 1-tur when `closedByMain`).
- Per active executor: in `RESULT_SUBMITTED` with `stopRequested` → `seriesDecision`, `return`; in `RESULT_SUBMITTED` as `MAIN` → task-level `release` plus executor `return`; other `RESULT_SUBMITTED` → `release`, `return`. If the task is not `DONE` and the executor not `RELEASED` → `replace`. If not `DONE` and role `CO` → `makeMain`.

- **Errors:**

| Status | Code | When |
|---|---|---|
| 404 | `ERR-NOT-FOUND` | no such task |
| 403 | `MSG-12` | task outside the caller's visibility (written to the audit log as `ACCESS_DENIED`) |

- **Side effects:** only the audit record on a refused attempt.

#### `GET /api/v1/tasks/{id}/history`
The task's history, oldest first.

- **Who:** any signed-in user who may see the task (same check as the card, including the `MSG-12` audit record). Everyone who sees the task sees the whole history, including comments.
- **Path parameters:** `id` (int64, required) — task id.
- **Request body:** none.
- **Response:**

```json
[
  {
    "at": "2026-12-02T10:31:07.512+05:00",
    "action": "SENT",
    "actor": "Karimov Aziz",
    "executor": null,
    "new": {
      "number": "RT-2026-0142",
      "executors": [ { "employeeId": 45, "role": "MAIN" }, { "employeeId": 52, "role": "CO" } ],
      "dueDate": "2026-12-10",
      "manualNumber": false
    },
    "comment": null
  },
  {
    "at": "2026-12-06T16:02:41.07+05:00",
    "action": "RESULT_SUBMITTED",
    "actor": "Tursunov Bekzod",
    "executor": "Tursunov Bekzod",
    "old": "IN_PROGRESS",
    "new": "RESULT_SUBMITTED",
    "comment": null
  }
]
```

| Field | Notes |
|---|---|
| `actor` | full name; `null` = the system (e.g. next series instance, overdue job) |
| `executor` | full name of the executor the line concerns; nullable |
| `old`, `new` | arbitrary JSON (string, object, …) as written by the action; **omitted** when not recorded |
| `comment` | the reason/comment; nullable |

The `old`/`new` shapes per action are listed under each endpoint's side effects.

- **Errors:** `404 ERR-NOT-FOUND` (no task), `403 MSG-12` (not visible).
- **Side effects:** audit record on refusal only.

#### `GET /api/v1/tasks/{id}/entries`
What the caller may read of the work on the task: results, additions, co-executor comments, return comments, series decisions.

- **Who:** any signed-in user who may see the task; then filtered per entry (`EntryCondition`):

| Caller | Entries returned |
|---|---|
| `GIVER` (any scope) | all |
| `HEAD` without scope | all |
| `HEAD` with scope | own entries, return comments addressed to them, co-comments if they are the active main executor, and entries of executors whose unit is in the scope |
| active `MAIN` executor | own entries, `RETURN` entries on their work, all `CO_COMMENT` entries of the task |
| `CO` executor | own entries, `RETURN` entries addressed to them (not the main executor's result) |
| `EQUAL` executor | own entries and `RETURN` entries on their work (not the others' results) |

Note: `SERIES_DECISION` entries are authored by the giver and are not in the "addressed to me" rule, so executors without a head scope do not receive them through this endpoint.

Withdrawn entries are listed with `withdrawn: true`; their `text` is `""` unless the caller is the author or has the `GIVER` role. Files of an entry follow the entry; a withdrawn file is listed only to its uploader and to givers.

- **Path parameters:** `id` (int64, required) — task id.
- **Request body:** none.
- **Response:** ordered by entry id.

```json
[
  {
    "id": 880,
    "kind": "CO_COMMENT",
    "executorId": 2211,
    "executor": "Rahimova Dilnoza",
    "author": { "id": 52, "name": "Rahimova Dilnoza" },
    "text": "Toshkent viloyati ma'lumotlari ilova qilindi.",
    "stopSeries": false,
    "createdAt": "2026-12-05T11:20:03.9+05:00",
    "withdrawn": false,
    "files": [
      {
        "id": 5560,
        "name": "toshkent.xlsx",
        "size": 20480,
        "contentType": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
        "scanStatus": "CLEAN",
        "uploadedAt": "2026-12-05T11:19:40+05:00",
        "uploadedBy": 52,
        "withdrawn": false
      }
    ]
  }
]
```

| Field | Notes |
|---|---|
| `kind` | `RESULT`, `ADDITION`, `CO_COMMENT`, `RETURN`, `SERIES_DECISION` |
| `executorId` | executor row whose work the entry belongs to; nullable |
| `executor` | that executor's name; nullable |
| `author` | `{id, name}` of the writer (the giver for `RETURN` / `SERIES_DECISION`) |
| `stopSeries` | a `RESULT` that asks to stop the series |
| `files` | `[]` when none |

- **Errors:** `404 ERR-NOT-FOUND`, `403 MSG-12` (as for the card).
- **Side effects:** audit record on refusal only.

#### `GET /api/v1/task-form`
Everything the task form and list filters need in one call. Defined inline in `internal/server/router.go`.

- **Who:** any signed-in user (`RequireAuth`).
- **Parameters:** none.
- **Request body:** none.
- **Response:**

```json
{
  "docTypes": [
    { "id": 3, "kind": "DOC_TYPE", "code": "RT", "name": { "uz": "Rezolyutsiya", "ru": "Резолюция" }, "label": "Rezolyutsiya", "active": true, "sortOrder": 1, "numberTemplate": "{DOC}-{YYYY}-{NNNN}" }
  ],
  "taskTypes": [
    { "id": 11, "kind": "TASK_TYPE", "code": "CONTROL", "name": { "uz": "Nazorat" }, "label": "Nazorat", "active": true, "sortOrder": 1 }
  ],
  "taskForms": [
    { "id": 21, "kind": "TASK_FORM", "code": "WRITTEN", "name": { "uz": "Yozma" }, "label": "Yozma", "active": true, "sortOrder": 1 }
  ],
  "customFields": [
    {
      "id": 4,
      "code": "priority",
      "label": { "uz": "Muhimlik", "ru": "Важность" },
      "type": "SELECT",
      "options": [ { "code": "HIGH", "label": { "uz": "Yuqori" }, "active": true } ],
      "required": false,
      "sortOrder": 1,
      "active": true,
      "showInList": true,
      "showInExport": true,
      "filterable": true
    }
  ],
  "maxExecutors": 50
}
```

| Field | Notes |
|---|---|
| `docTypes`, `taskTypes`, `taskForms` | **active** reference values only, ordered by `sortOrder`, id. `name` is the translations map; `label` is the request-language name. `numberTemplate` is omitted unless the document type has its own template |
| `customFields` | **active** custom field definitions in form order. `hint` (translations map) is omitted when empty. `type`: `TEXT`, `LONG_TEXT`, `NUMBER`, `DATE`, `BOOLEAN`, `SELECT`, `MULTI_SELECT`; `options` is `[]` for non-select types |
| `maxExecutors` | the `task.max_executors` setting, default `50` (BR-010) |

- **Errors:** only the common ones (500 on a database error).
- **Side effects:** none.

---

### Create & drafts

#### `POST /api/v1/tasks`
Sends a new task: validates, issues the number, creates the task (and its series when periodic), attaches files, notifies executors — all in one transaction.

- **Who:** `GIVER` role (`RequireRole(GIVER)`), any scope. Note: `Send` does not check the executors against a scoped giver's unit.
- **Request body** (`task.Input`):

```json
{
  "docTypeId": 3,
  "taskTypeId": 11,
  "formId": 21,
  "text": "Hududlar bo'yicha choraklik hisobotni tayyorlang.\n[[img:5531]]",
  "basisDocNo": "01-12/345",
  "basisDocDate": "2026-12-01",
  "custom": { "priority": "HIGH" },
  "distribution": "MAIN_WITH_CO",
  "executors": [
    { "employeeId": 45, "role": "MAIN" },
    { "employeeId": 52, "role": "CO" }
  ],
  "recurrence": "ONCE",
  "dueDate": "2026-12-10",
  "number": null,
  "fileIds": [5531, 5532]
}
```

Periodic example (only the differing fields):

```json
{
  "recurrence": "MONTHLY",
  "startDate": "2026-12-07",
  "monthDay": 31,
  "endDate": "2027-06-30"
}
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `docTypeId` | int64 | yes | non-zero; must be an active `DOC_TYPE` reference value |
| `taskTypeId` | int64 | yes | non-zero; active `TASK_TYPE` |
| `formId` | int64 | yes | non-zero; active `TASK_FORM` |
| `text` | string | text or files | trimmed; up to 20 000 characters. Text, or at least one file in `fileIds`, or both (MSG-04). Every `[[img:<id>]]` marker must refer to an id in `fileIds` |
| `basisDocNo` | string | no | up to 100 bytes; `""` stored as null. Not trimmed |
| `basisDocDate` | date/null | no | `YYYY-MM-DD` |
| `custom` | object | depends | values by custom field code, validated against **active** definitions: required fields must have a value (`""`, `null`, `[]` count as missing); unknown or inactive codes rejected. `TEXT`/`LONG_TEXT` string (length limited per type), `NUMBER` JSON number, `DATE` `YYYY-MM-DD` string, `BOOLEAN` true/false, `SELECT` an active option code, `MULTI_SELECT` array of active option codes (duplicates removed) |
| `distribution` | string | yes | `MAIN_WITH_CO` or `EQUAL` |
| `executors` | array | yes | at least one (MSG-01); `employeeId` > 0, no duplicates; every employee `ACTIVE` (MSG-06); count ≤ `task.max_executors` (default 50) |
| `executors[].employeeId` | int64 | yes | employee id |
| `executors[].role` | string | yes | `MAIN_WITH_CO`: exactly one `MAIN`, at least one `CO`, no other role (MSG-02). `EQUAL`: every role `EQUAL` |
| `recurrence` | string | yes | `ONCE`, `DAILY`, `EVERY_N_DAYS`, `WEEKLY`, `MONTHLY`, `PERMANENT` |
| `dueDate` | date/null | `ONCE`: yes | `PERMANENT`: must be absent. Periodic: optional — when omitted it is computed from `startDate` and the rule (DAILY: the start day; EVERY_N_DAYS: start + N − 1 days; WEEKLY: first matching weekday from start; MONTHLY: the chosen day this month, or next month if already past; short months use their last day). Not before today (MSG-03). Periodic: not before `startDate` |
| `startDate` | date/null | no | periodic only; default today; not in the past |
| `intervalDays` | int/null | `EVERY_N_DAYS`: yes | 1–3650; only for `EVERY_N_DAYS` |
| `weekday` | int/null | `WEEKLY`: yes unless `dueDate` given | 1 (Monday) – 7 (Sunday); default: weekday of `dueDate`; `dueDate` must fall on it; only for `WEEKLY` |
| `monthDay` | int/null | `MONTHLY`: yes unless `dueDate` given | 1–31; default: day of `dueDate`; `dueDate` must be that day (or the month's last day when shorter); only for `MONTHLY` |
| `endDate` | date/null | no | periodic only; no instance after it; not before `dueDate` / the first deadline |
| `number` | string/null | no | manual number replacing the automatic one (BR-007): trimmed; `""` → automatic; must match `^[A-Za-z0-9][A-Za-z0-9 _./-]{0,49}$`; must not be used by another task (MSG-05) |
| `fileIds` | int64[] | no | files uploaded beforehand via `/files` by the caller, not withdrawn, not attached to a task/entry/series, and either unattached to a draft or attached to the draft being sent. Non-positive ids and duplicates are dropped |

Automatic number: the document type's own template, else the `task.number_template` setting, else `{DOC}-{YYYY}-{NNNN}` (e.g. `RT-2026-0142`); numbers already used manually are skipped.

- **Response:** the new task's card (same shape as `GET /tasks/{id}`), HTTP 200.
- **Errors** (in check order):

| Status | Code | When |
|---|---|---|
| 400 | `MSG-04` | no text and no file |
| 400 | `ERR-VALIDATION` | "text is longer than 20000 characters" |
| 400 | `ERR-VALIDATION` | "text shows image `<id>`, which is not among fileIds" |
| 400 | `ERR-VALIDATION` | "basisDocNo is too long" |
| 400 | `ERR-VALIDATION` | "docTypeId, taskTypeId and formId are required" |
| 400 | `MSG-01` | `executors` empty |
| 400 | `ERR-VALIDATION` | "executors: employeeId is required" / "executors: employee `<id>` is listed twice" |
| 400 | `MSG-02` | `MAIN_WITH_CO` without exactly one `MAIN` and at least one `CO`, or another role present |
| 400 | `ERR-VALIDATION` | "with equal distribution every executor has the role EQUAL" |
| 400 | `ERR-VALIDATION` | "distribution must be MAIN_WITH_CO or EQUAL" |
| 400 | `ERR-VALIDATION` | "`<dueDate|endDate|basisDocDate|startDate>` must be a date like 2026-12-31" |
| 400 | `ERR-VALIDATION` | "a permanent task has no dueDate" / "dueDate is required" (ONCE) |
| 400 | `ERR-VALIDATION` | "recurrence must be ONCE, DAILY, EVERY_N_DAYS, WEEKLY, MONTHLY or PERMANENT" |
| 400 | `ERR-VALIDATION` | "startDate, intervalDays, weekday, monthDay and endDate apply to recurring tasks only" |
| 400 | `ERR-VALIDATION` | "intervalDays applies to EVERY_N_DAYS only" / "weekday applies to WEEKLY only" / "monthDay applies to MONTHLY only" |
| 400 | `ERR-VALIDATION` | "intervalDays must be a whole number from 1 to 3650" |
| 400 | `ERR-VALIDATION` | "weekday is required" / "weekday must be from 1 (Monday) to 7 (Sunday)" / "dueDate does not fall on weekday `<n>`" |
| 400 | `ERR-VALIDATION` | "monthDay is required" / "monthDay must be from 1 to 31" / "dueDate does not fall on monthDay `<n>`" |
| 400 | `ERR-VALIDATION` | "endDate is before dueDate" |
| 400 | `ERR-VALIDATION` | "number: up to 50 letters, digits, space and - _ . /" |
| 400 | `ERR-VALIDATION` | custom fields: "`<code>`: a value is required", "`<code>`: no such field", "`<code>`: must be text / must be a number / must be a date like 2026-12-31 / must be true or false / must be one of the field's active options / must be a list of option codes / every item must be one of the field's active options / longer than N characters" |
| 400 | `ERR-VALIDATION` | "document type, task type and form must be active values of their lists" |
| 400 | `ERR-VALIDATION` | "startDate cannot be in the past" / "dueDate is before startDate" / "endDate is before the first deadline" |
| 400 | `MSG-03` | deadline before today |
| 400 | `ERR-VALIDATION` | "a task can have at most `<n>` executors" |
| 400 | `MSG-06` | an executor is not an `ACTIVE` employee (or does not exist) |
| 400 | `MSG-05` | manual number already used (also on a concurrent insert) |
| 400 | `ERR-VALIDATION` | "fileIds: a file does not exist, was uploaded by someone else, or is already attached" |

- **Side effects:**
  - Periodic recurrence: `task_series` row (status `ACTIVE`, rule, start/end dates, text, custom) and `task_series_executor` rows; the task is instance #1 (`seriesId` set).
  - Task row created; files in `fileIds` attached to the task (and detached from the draft, if any). For a series, the task's files are copied to the series template and the template's text markers are rewritten to the copies.
  - One `task_executor` row per executor: status `IN_PROGRESS`, `null` for `CO`.
  - Notification `NTF-01` to every executor, payload `{number, role}`.
  - History `SENT` (actor = caller), `new`: `{number, executors: [{employeeId, role}], dueDate, manualNumber}`. Note: `dueDate` is the value as sent, so it is `null` when a periodic task's first deadline was computed.

#### `GET /api/v1/task-numbers/preview`
Shows the number a task of a document type would most likely get if sent now (not reserved).

- **Who:** `GIVER` role.
- **Query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `docTypeId` | int64 | yes | document type id (missing/malformed → 0 → error) |

- **Request body:** none.
- **Response:**

```json
{ "number": "RT-2026-0143" }
```

- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "docTypeId: no such document type" (id missing or not a `DOC_TYPE`) |
| 500 | `ERR-INTERNAL` | the template in force cannot be parsed |

Note: an inactive document type is not rejected here. The preview does not skip numbers already taken manually, so the issued number can differ.

- **Side effects:** none.

#### `GET /api/v1/task-drafts`
The caller's own drafts, most recently updated first.

- **Who:** `GIVER` role; only drafts authored by the caller.
- **Request body:** none.
- **Response:**

```json
[
  {
    "id": 77,
    "payload": { "docTypeId": 3, "text": "Choraklik hisobot", "executors": [], "fileIds": [5540] },
    "createdAt": "2026-12-06T09:00:12+05:00",
    "updatedAt": "2026-12-07T08:41:55+05:00"
  }
]
```

`payload` is returned exactly as stored (same shape as the `POST /tasks` body, possibly incomplete). Not paged; `[]` when none.

- **Errors:** common only.
- **Side effects:** none.

#### `POST /api/v1/task-drafts`
Saves a half-filled task form as a draft. A draft has no number or status, is seen only by its author and counts nowhere.

- **Who:** `GIVER` role.
- **Request body:**

```json
{
  "payload": {
    "docTypeId": 3,
    "text": "Choraklik hisobot",
    "distribution": "EQUAL",
    "executors": [ { "employeeId": 45, "role": "EQUAL" } ],
    "fileIds": [5540]
  }
}
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `payload` | object | yes | any JSON object up to 256 KB. Must have a non-blank string `text` or a non-empty `fileIds` array (MSG-04). Nothing else is validated; wrongly typed `text`/`fileIds` count as empty |

- **Response:** the draft (`{id, payload, createdAt, updatedAt}`, as in the list).
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "payload is required and limited to 256 KB" |
| 400 | `ERR-VALIDATION` | "payload must be a JSON object" |
| 400 | `MSG-04` | no text and no file ids |

- **Side effects:** the files in `payload.fileIds` that the caller uploaded and that are not attached anywhere get tied to the draft (protects them from the cleanup job). Files that cannot be tied are silently skipped. Note: if `fileIds` contains non-integers it is treated as no files for this step.

#### `GET /api/v1/task-drafts/{id}`
One of the caller's drafts.

- **Who:** `GIVER` role; author only.
- **Path parameters:** `id` (int64, required) — draft id.
- **Response:** the draft.
- **Errors:** `404 ERR-NOT-FOUND` when it does not exist **or belongs to someone else**.
- **Side effects:** none.

#### `PUT /api/v1/task-drafts/{id}`
Replaces a draft's payload.

- **Who:** `GIVER` role; author only.
- **Path parameters:** `id` (int64, required).
- **Request body:** `{ "payload": { … } }` — same rules as `POST /task-drafts`.
- **Response:** the updated draft (`updatedAt` set to now).
- **Errors:** the `POST` validation errors; `404 ERR-NOT-FOUND` when not found / not the author.
- **Side effects:** draft file ties re-synchronised: files no longer in `payload.fileIds` are released from the draft; newly listed eligible files are tied to it.

#### `DELETE /api/v1/task-drafts/{id}`
Deletes one of the caller's drafts (the only thing a giver can delete, BR-018).

- **Who:** `GIVER` role; author only.
- **Path parameters:** `id` (int64, required).
- **Request body:** none.
- **Response:** `true`.
- **Errors:** `404 ERR-NOT-FOUND` when not found / not the author.
- **Side effects:** the draft row is hard-deleted; its files become unattached again (`attachment.draft_id` is `on delete set null`), so the cleanup job may remove them later.

#### `POST /api/v1/task-drafts/{id}/send`
Sends a draft as a task and deletes the draft, in one transaction.

- **Who:** `GIVER` role; author only.
- **Path parameters:** `id` (int64, required).
- **Request body:** none (ignored).
- **Response:** the new task's card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 404 | `ERR-NOT-FOUND` | draft not found / not the author (also if it disappears during sending) |
| 400 | `ERR-VALIDATION` | "the draft cannot be read as a task: `<json error>`" (payload fields of the wrong type) |
| … | … | every error of `POST /tasks` |

- **Side effects:** as `POST /tasks`; files tied to this draft may be claimed by the task; the draft is deleted.

---

### Executor actions

All return the updated task card. See "Task actions" above for the shared wrapper and errors.

#### `POST /api/v1/tasks/{id}/result`
An executor sends the result of their work for review.

- **Who:** an active `MAIN` or `EQUAL` executor of the task (co-executors send no result → 403), whose status is `IN_PROGRESS` or `RETURNED`. A late result is accepted.
- **Path parameters:** `id` (int64, required) — task id.
- **Request body:**

```json
{
  "text": "Hisobot tayyorlandi, ilovada.",
  "fileIds": [5570],
  "confirmClose": true,
  "stopSeries": false,
  "confirmStop": false
}
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `text` | string | text or files | trimmed, ≤ 20 000 characters; text or at least one file (MSG-07) |
| `fileIds` | int64[] | text or files | caller's own unattached uploads (same rule as for tasks) |
| `confirmClose` | bool | `MAIN`: yes | the main executor confirms that the task closes for co-executors. Without it → 409 `MSG-09` (a question; repeat with `true`) |
| `stopSeries` | bool | no | ask the giver to take the recurring task off control for good; recurring tasks only |
| `confirmStop` | bool | with `stopSeries` | confirms the stop request goes to the giver for approval. Without it → 409 `MSG-19` (a question; repeat with `true`) |

Note: unlike task texts, `[[img:…]]` markers in a result text are not checked against `fileIds`.

- **Response:** updated card.
- **Errors** (in order):

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "text is longer than 20000 characters" |
| 400 | `MSG-07` | no text and no file |
| 404 / 403 | `ERR-NOT-FOUND` / `MSG-12` | task missing / not visible |
| 403 | `AUTH-FORBIDDEN` | caller is not an active executor, or is `CO` |
| 409 | `ERR-CONFLICT` | "the result is already sent" (status not `IN_PROGRESS`/`RETURNED`) |
| 400 | `ERR-VALIDATION` | "stopSeries applies to recurring tasks only" |
| 409 | `MSG-19` | `stopSeries` without `confirmStop` (checked before `MSG-09`) |
| 409 | `MSG-09` | `MAIN` without `confirmClose` |
| 400 | `ERR-VALIDATION` | "fileIds: a file does not exist, was uploaded by someone else, or is already attached" |

- **Side effects:**
  - Entry `RESULT` (with `stopSeries` flag) on the caller's executor row; files attached to the entry.
  - Executor status → `RESULT_SUBMITTED`. If `MAIN`: task `closedByMain` set (co-executor entries become read-only).
  - History `RESULT_SUBMITTED`, `executor` = caller, `old` = previous status (`"IN_PROGRESS"`/`"RETURNED"`), `new` = `"RESULT_SUBMITTED"`.
  - Notification `NTF-03` to the task's giver, payload `{number, executor: <caller name>}`; plus `NTF-15` (same payload) when `stopSeries`.
  - The task is **not** completed; the giver must release.

#### `POST /api/v1/tasks/{id}/entries`
Adds a note: an addition to one's work (main/equal) or a co-executor comment.

- **Who:** an active executor of the task. `MAIN`/`EQUAL`: until released (also after sending the result). `CO`: until the main executor has closed the task. Nobody once the task is completed.
- **Path parameters:** `id` (int64, required).
- **Request body:**

```json
{ "text": "Qo'shimcha: Samarqand ma'lumotlari.", "fileIds": [5581] }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `text` | string | text or files | trimmed, ≤ 20 000 characters; text or a file (MSG-07) |
| `fileIds` | int64[] | text or files | caller's own unattached uploads |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | text too long |
| 400 | `MSG-07` | no text and no file |
| 403 | `AUTH-FORBIDDEN` | caller is not an active executor |
| 409 | `ERR-CONFLICT` | "the task is completed" |
| 409 | `ERR-CONFLICT` | "the main executor has closed the task; entries are read-only" (`CO`) |
| 409 | `ERR-CONFLICT` | "you are released from this task" (`MAIN`/`EQUAL`) |
| 400 | `ERR-VALIDATION` | fileIds not claimable |

- **Side effects:** entry `ADDITION` (main/equal) or `CO_COMMENT` (co); files attached to it; history `ENTRY_ADDED`, `executor` = caller, `new` = `{entryId, kind}`. No notification.

#### `DELETE /api/v1/tasks/{id}/files/{fileId}`
A co-executor takes back a file of their own comment. The file is marked withdrawn, not deleted.

- **Who:** a user who can see the task and uploaded the file, and the file is on a `CO_COMMENT` entry of this task. Note: the code does not re-check that the caller is still an active executor.
- **Path parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `id` | int64 | yes | task id |
| `fileId` | int64 | yes | attachment id |

- **Request body:** none.
- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 409 | `ERR-CONFLICT` | "the task is closed; entries are read-only" (completed or closed by main) |
| 404 | `ERR-NOT-FOUND` | file not found, not on a `CO_COMMENT` of this task, not uploaded by the caller, or already withdrawn |

- **Side effects:** attachment `withdrawn_at`/`withdrawn_by` set; history `FILE_WITHDRAWN`, `executor` = the entry's executor, `new` = `{fileId, entryId}`.

#### `DELETE /api/v1/tasks/{id}/entries/{entryId}`
A co-executor takes back their own comment (marked, not deleted), with its files.

- **Who:** the comment's author; the entry must be a `CO_COMMENT` of this task.
- **Path parameters:** `id` (int64, task id), `entryId` (int64, entry id) — both required.
- **Request body:** none.
- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 409 | `ERR-CONFLICT` | "the task is closed; entries are read-only" |
| 404 | `ERR-NOT-FOUND` | entry not found, not a `CO_COMMENT` of this task, not the caller's, or already withdrawn |

- **Side effects:** entry withdrawn (text then hidden from others than author and givers); all its not-yet-withdrawn files withdrawn; history `ENTRY_WITHDRAWN`, `executor` = the entry's executor, `new` = `{entryId}`.

---

### Giver actions

All require **manage** (task visible + `GIVER` role) and return the updated task card. `{executorId}` is the executor **row** id (`executors[].id` on the card); it must be an active (not removed) executor of this task, else `404 ERR-NOT-FOUND`.

"Reason" fields are trimmed, required (`400 MSG-10` when blank) and limited to 20 000 characters (`400 ERR-VALIDATION` "text is longer than 20000 characters"). These checks run before the task is looked up.

**Release and completion** (used by `release`, `executors/{executorId}/release` and an approving `series-decision`): the executor's status becomes `RELEASED` (`released_at` set); history `RELEASED` (`old` `"RESULT_SUBMITTED"`, `new` `"RELEASED"`); notification `NTF-05` to the executor (`{number}`). If no active `MAIN`/`EQUAL` executor remains unreleased, the task is completed: `completedAt` = now, `completedLate` = today is after `dueDate`, `needsReassign` cleared, each active executor's unit is frozen; history `COMPLETED` (`new` `{late}`); `NTF-06` (`{number, late}`) to the giver and all active co-executors; for a recurring instance the next instance is created (see the model above: new number, files and text copied from the series, executors from the series template, `needs_reassign` set if a template executor is no longer active, history `SENT` with actor `null` and `new` `{number, dueDate, seriesId, after: <previous number>}`, `NTF-02` `{number, dueDate}` to the giver and every executor). Only the latest instance continues the series; if the next deadline is after the series `endDate`, the series is set to `STOPPED` instead.

#### `POST /api/v1/tasks/{id}/release`
Takes a 1-tur task off control as a whole by releasing its main executor (co-executors are never released, so the task completes).

- **Who:** manage.
- **Path parameters:** `id` (int64, required).
- **Request body:** none.
- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 409 | `ERR-CONFLICT` | "only a task with a main executor is taken off control as a whole; release each executor" (`EQUAL` task) |
| 409 | `ERR-CONFLICT` | "the task has no main executor" |
| 409 | `ERR-CONFLICT` | "only an executor whose result is sent can be released" |
| 409 | `ERR-CONFLICT` | "the executor asked to stop the series; approve or reject that first" |

- **Side effects:** release and completion (above).

#### `POST /api/v1/tasks/{id}/executors/{executorId}/release`
Releases one executor whose result is in (2-tur, or any executor by id).

- **Who:** manage.
- **Path parameters:** `id` (int64, task), `executorId` (int64, executor row) — required.
- **Request body:** none.
- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 404 | `ERR-NOT-FOUND` | executor not on this task or removed |
| 409 | `ERR-CONFLICT` | "only an executor whose result is sent can be released" (includes `CO`, whose status is null) |
| 409 | `ERR-CONFLICT` | "the executor asked to stop the series; approve or reject that first" |

- **Side effects:** release and completion (above).

#### `POST /api/v1/tasks/{id}/executors/{executorId}/return`
Sends a result back with a comment; the executor works on and submits again. In 1-tur, returning the main executor reopens the task for co-executors.

- **Who:** manage.
- **Path parameters:** `id`, `executorId` (int64, required).
- **Request body:**

```json
{ "comment": "Samarqand viloyati ma'lumotlari yetishmayapti." }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `comment` | string | yes | reason rules (MSG-10, ≤ 20 000) |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | comment blank / too long |
| 404 | `ERR-NOT-FOUND` | executor not found / removed |
| 409 | `ERR-CONFLICT` | "only a sent result can be returned" |

- **Side effects:** executor status → `RETURNED`; if `MAIN`, `closedByMain` cleared; entry `RETURN` (author = caller, on that executor) with the comment; history `RETURNED` (`old` `"RESULT_SUBMITTED"`, `new` `"RETURNED"`, `comment`); `NTF-04` to the executor, `{number, comment}`. A pending stop-series request is not answered by a return.

#### `POST /api/v1/tasks/{id}/executors/{executorId}/replace`
Takes an executor off the task and puts another employee in the same role. What the old executor wrote stays.

- **Who:** manage.
- **Path parameters:** `id`, `executorId` (int64, required).
- **Request body:**

```json
{ "employeeId": 61, "reason": "Xodim boshqa bo'limga o'tdi", "updateSeries": true }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `employeeId` | int64 | yes | new executor; must be `ACTIVE` (missing/0 → MSG-06) and not already an active executor of the task |
| `reason` | string | yes | reason rules |
| `updateSeries` | bool | no | recurring task: future instances get the new person too (ignored for non-series tasks) |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 409 | `ERR-CONFLICT` | "the task is completed" |
| 404 | `ERR-NOT-FOUND` | executor not found / removed |
| 409 | `ERR-CONFLICT` | "a released executor cannot be replaced" |
| 400 | `MSG-06` | new employee not active / not found |
| 400 | `ERR-VALIDATION` | "this employee is already an executor of the task" |

- **Side effects:** old row removed (`removed_at`, status `REMOVED`, or null for `CO`) and linked to the new row; new row with the same role (status `IN_PROGRESS`, null for `CO`); if the role was `MAIN`, `closedByMain` cleared; `needsReassign` recomputed; with `updateSeries`, the series template's executor is swapped (skipped if the new employee is already in the template); history `EXECUTOR_REPLACED`, `executor` = old row, `old` `{employeeId}`, `new` `{employeeId, executorId}`, `comment` = reason; `NTF-12` to the old employee `{number, removed: true}` and to the new one `{number, role}`. No executor-limit check (the count is unchanged).

#### `POST /api/v1/tasks/{id}/executors/{executorId}/make-main`
Makes a co-executor of a 1-tur task its main executor (typically after the main executor has left).

- **Who:** manage.
- **Path parameters:** `id`, `executorId` (int64, required) — `executorId` is the co-executor's row.
- **Request body:**

```json
{ "reason": "Asosiy ijrochi ishdan bo'shadi", "updateSeries": false }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `reason` | string | yes | reason rules |
| `updateSeries` | bool | no | recurring task: future instances get the same roles |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 409 | `ERR-CONFLICT` | "the task is completed; reopen it first" |
| 400 | `ERR-VALIDATION` | "only a 1-tur task has a main executor" |
| 404 | `ERR-NOT-FOUND` | executor not found / removed |
| 409 | `ERR-CONFLICT` | "only a co-executor can be made the main executor" |
| 400 | `MSG-06` | the co-executor is not an active employee |

- **Side effects:** the current main executor (if any) becomes `CO` with status null when still `ACTIVE`, otherwise is removed (status `REMOVED`); the target becomes `MAIN` with status `IN_PROGRESS`; `closedByMain` cleared; `needsReassign` recomputed. Note: the previous main executor's status (e.g. `RESULT_SUBMITTED`) is discarded. With `updateSeries`: the old main is removed from the template (re-added as `CO` if active), the target is set as template `MAIN`. History `MAIN_CHANGED`, `executor` = target row, `old` `{employeeId, kept}` (or `{}` when there was no main), `new` `{employeeId}`, `comment` = reason. `NTF-12` to the previous main `{number, removed: <not active>}` and to the target `{number, role: "MAIN"}`.

#### `POST /api/v1/tasks/{id}/executors/{executorId}/series-decision`
Answers an executor's request to take a recurring task off control for good.

- **Who:** manage.
- **Path parameters:** `id`, `executorId` (int64, required).
- **Request body:**

```json
{ "approve": false, "comment": "Seriya davom etadi, hisobot har oy kerak." }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `approve` | bool | no (default `false`) | `true` approve, `false` reject |
| `comment` | string | when rejecting | trimmed, ≤ 20 000; required when `approve` is false (`MSG-20`) |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | comment too long |
| 400 | `MSG-20` | rejecting without a comment |
| 404 | `ERR-NOT-FOUND` | executor not found / removed |
| 409 | `ERR-CONFLICT` | "there is no request to decide on" (no pending stop request on the executor's latest result, executor not `RESULT_SUBMITTED`, or task not in a series) |

- **Side effects:**
  - Always: entry `SERIES_DECISION` on that executor, text `"APPROVED: <comment>"` or `"REJECTED: <comment>"` (this answers the request); `NTF-16` to every active executor `{number, approved, comment}`.
  - Reject: history `SERIES_STOP_REJECTED` (`executor`, `comment`). The executor stays `RESULT_SUBMITTED`; the giver then releases or returns as usual.
  - Approve: series → `STOPPED` (`stopped_at`, `stopped_by`); history `SERIES_STOPPED`, `new` `{"by": "executor request"}`, `comment`; then the executor is released (release and completion above; no next instance since the series is stopped).

#### `POST /api/v1/tasks/{id}/executors`
Adds a person to an open task: a co-executor in 1-tur, an equal executor in 2-tur.

- **Who:** manage.
- **Path parameters:** `id` (int64, required).
- **Request body:**

```json
{ "employeeId": 64, "reason": "Qo'shimcha ma'lumot kerak", "updateSeries": false }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `employeeId` | int64 | yes | `ACTIVE` employee not already an active executor |
| `reason` | string | yes | reason rules |
| `updateSeries` | bool | no | recurring task: add to the series template too |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 409 | `ERR-CONFLICT` | "the task is completed; reopen it first" |
| 400 | `MSG-06` | employee not active / not found |
| 400 | `ERR-VALIDATION` | "this employee is already an executor of the task" |
| 400 | `ERR-VALIDATION` | "a task can have at most `<n>` executors" (active executors ≥ `task.max_executors`) |
| 409 | `ERR-CONFLICT` | "the main executor has closed the task; return the result first" (1-tur, closed by main) |

- **Side effects:** new executor row (`CO` with null status, or `EQUAL` with `IN_PROGRESS`); with `updateSeries`, template row added (no-op if present); history `EXECUTOR_ADDED`, `executor` = new row, `new` `{employeeId, role}`, `comment` = reason; `NTF-12` to the employee `{number, role}`.

#### `PATCH /api/v1/tasks/{id}/due-date`
Moves the deadline of an open task. An overdue task with a new future deadline is simply in progress again.

- **Who:** manage.
- **Path parameters:** `id` (int64, required).
- **Request body:**

```json
{ "dueDate": "2026-12-20", "reason": "Qo'shimcha ma'lumot kutilmoqda" }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `dueDate` | date | yes | `YYYY-MM-DD`; not before today; different from the current deadline |
| `reason` | string | yes | reason rules |

- **Response:** updated card.
- **Errors** (in order):

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 400 | `ERR-VALIDATION` | "dueDate must be a date like 2026-12-31" / "dueDate is required" |
| 409 | `ERR-CONFLICT` | "the task is completed" |
| 409 | `ERR-CONFLICT` | "a permanent task has no deadline" |
| 400 | `MSG-03` | date before today |
| 400 | `ERR-VALIDATION` | "this is already the deadline" |

- **Side effects:** `due_date` updated; the task's `reminder_log` rows deleted (reminders restart for the new deadline); history `DUE_DATE_CHANGED`, `old` = previous date string, `new` = new date string, `comment` = reason; `NTF-07` to every active (non-removed) executor, released ones included, `{number, old, new, reason}`. Only this instance changes (the series rule is untouched).

#### `PATCH /api/v1/tasks/{id}/number`
Replaces the number of an open task.

- **Who:** manage.
- **Path parameters:** `id` (int64, required).
- **Request body:**

```json
{ "number": "RT-2026-0142/A", "reason": "Raqam xato kiritilgan" }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `number` | string | yes | trimmed; `^[A-Za-z0-9][A-Za-z0-9 _./-]{0,49}$`; different from the current number; unique |
| `reason` | string | yes | reason rules |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 400 | `ERR-VALIDATION` | "number: up to 50 letters, digits, space and - _ . /" |
| 409 | `ERR-CONFLICT` | "a completed task keeps its number" |
| 400 | `ERR-VALIDATION` | "this is already the number" |
| 400 | `MSG-05` | number used by another task |

- **Side effects:** history `NUMBER_CHANGED`, `old` = old number, `new` = new number, `comment` = reason. No notification.

#### `POST /api/v1/tasks/{id}/reopen`
Puts a completed task back under control.

- **Who:** manage.
- **Path parameters:** `id` (int64, required).
- **Request body:**

```json
{ "reason": "Hisobotda xatolik aniqlandi" }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `reason` | string | yes | reason rules |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 409 | `ERR-CONFLICT` | "only a completed task can be reopened" |

- **Side effects:** `completedAt` cleared, `completedLate` false; every active `RELEASED` executor back to `RESULT_SUBMITTED` (`released_at` and frozen unit cleared), so the giver can return or release again; `needsReassign` recomputed; history `REOPENED` with `comment`; `NTF-14` to every active executor `{number, reason}`. Note: if completing this instance already created the next series instance, that instance stays; completing the reopened (older) instance again does not create another.

---

### Series

All series routes require the `GIVER` role (`RequireRole(GIVER)`); `401 AUTH-NO-SESSION` / `403 AUTH-FORBIDDEN` otherwise. A series is visible when the caller gave it or may see at least one of its instances (task visibility rules). An invisible series is reported as `404 ERR-NOT-FOUND` (no audit record).

Series object (`task.Series`):

```json
{
  "id": 15,
  "status": "ACTIVE",
  "recurrence": "MONTHLY",
  "intervalDays": null,
  "weekday": null,
  "monthDay": 31,
  "endDate": "2027-06-30",
  "summary": "Oylik moliyaviy hisobot 🖼",
  "giver": "Karimov Aziz",
  "executors": "Tursunov Bekzod, Rahimova Dilnoza",
  "instances": 3,
  "lastTaskId": 1188,
  "lastNumber": "RT-2027-0009",
  "stoppedAt": null
}
```

| Field | Notes |
|---|---|
| `status` | `ACTIVE` or `STOPPED` |
| `intervalDays`, `weekday` (1 = Monday), `monthDay`, `endDate` | nullable; set per recurrence |
| `summary` | first 200 characters of the template text, image markers → `🖼` |
| `executors` | template executors' names, `MAIN` first, then `EQUAL`, then `CO` |
| `instances` | number of tasks created in the series |
| `lastTaskId`, `lastNumber` | latest instance; nullable |
| `stoppedAt` | nullable timestamp |

#### `GET /api/v1/series`
Recurring tasks the caller may see, newest first.

- **Who:** `GIVER` role; visibility as above.
- **Query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `status` | string | no | `ACTIVE` or `STOPPED`; empty = all |

- **Request body:** none.
- **Response:** array of Series objects (not paged).
- **Errors:** `400 ERR-VALIDATION` "status must be ACTIVE or STOPPED".
- **Side effects:** none.

#### `GET /api/v1/series/{id}`
One series.

- **Who:** `GIVER` role; series visible.
- **Path parameters:** `id` (int64, required).
- **Response:** Series object.
- **Errors:** `404 ERR-NOT-FOUND` (missing or not visible).
- **Side effects:** none.

#### `PATCH /api/v1/series/{id}`
Changes or clears the date after which no instance is created (future instances only).

- **Who:** `GIVER` role; series visible.
- **Path parameters:** `id` (int64, required).
- **Request body** (a JSON body is required; an empty body → `400 ERR-BAD-REQUEST`):

```json
{ "endDate": "2027-03-31" }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `endDate` | date/null | no | `YYYY-MM-DD`; `null`, `""` or absent **clears** the end date |

Note: no check that the new end date is after today or after the current instance's deadline; the next instance is simply not created if its deadline is after `endDate` (and the series then stops).

- **Response:** the updated Series object.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "endDate must be a date like 2026-12-31" |
| 404 | `ERR-NOT-FOUND` | not found / not visible |
| 409 | `ERR-CONFLICT` | "the series is stopped" |

- **Side effects:** `task_series.end_date` updated. No history line, no notification.

#### `POST /api/v1/series/{id}/stop`
Ends a recurring task on the giver's decision: the current instance stays as it is; no further instance is created.

- **Who:** `GIVER` role; series visible.
- **Path parameters:** `id` (int64, required).
- **Request body** (required JSON; an empty body → `400 ERR-BAD-REQUEST`):

```json
{ "reason": "Hisobot endi talab qilinmaydi" }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `reason` | string | yes | trimmed, non-blank (`MSG-10`), ≤ 20 000 characters |

- **Response:** the updated Series object (`status: "STOPPED"`, `stoppedAt` set).
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 404 | `ERR-NOT-FOUND` | not found / not visible |
| 409 | `ERR-CONFLICT` | "the series is already stopped" |

- **Side effects:** series `status` → `STOPPED`, `stopped_at`, `stopped_by` = caller; history `SERIES_STOPPED` on the latest instance (`actor` = caller, `new` `{"by": "giver"}`, `comment` = reason). No notification. Note: the update and the history insert are separate statements, not one transaction, and the task `version` is not incremented.

---

## 5. Dashboard and reports

Every figure and every file in this section is computed over the **same filter and the same visibility rule as the task list** (`GET /api/v1/tasks`): the handler reads the filter with `task.FilterFromQuery`, and the SQL condition comes from `task.Service.Where`, which always starts with `access.TaskCondition`. A number on the dashboard is therefore the number of rows the list shows for the same query string. Breakdowns by **person or unit** (`by-executor`, `by-unit`, `overview`, and svod grouped by `executor`/`unit`/`organization`) are narrowed a second time by `access.ExecutorInView`, so a reader sees a shared task only under the people and units of their own vertical. Source: `internal/dashboard/dashboard.go`, `internal/report/report.go`, `internal/access/access.go`, `internal/task/read.go` (`Filter`, `Where`), `internal/task/http.go` (`FilterFromQuery`).

### Visibility rule

**Which tasks (`access.TaskCondition`)** — a task is visible when any of these holds:

| Reader | Sees |
|---|---|
| `GIVER` or `HEAD` role **without** a scope unit (Rais / organisation-wide) | every task (condition is `true`) |
| Anyone | tasks on which they are named as an executor in any role (`MAIN`, `EQUAL`, `CO`), **including** after they were removed/replaced (no `removed_at` check) |
| `HEAD` with a scope unit | tasks with at least one active (not removed) executor whose unit is inside the scope |
| `GIVER` with a scope unit | tasks with at least one active executor inside the scope, **plus** tasks they gave (`giver_id` = reader) |
| `ADMIN` | nothing through this role (only what the person sees as executor/giver/head) |

"Inside the scope" is `edo_unit_in_scope(unit, scope)`: the scope unit itself, any unit below it (closure table), or any unit of a subordinate organisation whose curator unit is the scope or below it. An executor's unit is `coalesce(unit_id_at_close, edo_employee_unit(employee_id))`: the unit stored when the task was closed, otherwise the person's current primary workplace (BR-064). Roles come from `role_assignment` rows valid today.

**Which executors in breakdowns (`access.ExecutorInView`)** — applied per task–executor pair:

| Reader | Executors shown |
|---|---|
| Unscoped `GIVER` or `HEAD` | every executor |
| Scoped `HEAD` / `GIVER` | executors whose unit (as above) is inside the scope; a scoped `GIVER` additionally sees every executor of tasks they gave |
| Anyone | themselves |

Example: a shared task with Karimov (vertical A) and Saidov (vertical B) is visible to both deputies, but deputy A's breakdowns show only Karimov and deputy B's only Saidov.

### Common definitions

Task status is derived in the view `task_v` (never stored); "today" is `edo_today()` = current date in the `app.timezone` system setting (default `Asia/Tashkent`):

| Term | Definition |
|---|---|
| `DONE` | `completed_at` is set (all main/equal executors released) |
| `OVERDUE` | not done and `due_date < today` |
| `IN_PROGRESS` | otherwise (includes permanent tasks, which have no due date) |
| deadline group `TODAY` | not done, `due_date = today` |
| deadline group `NEAR` | not done, `due_date - today` is 1–3 days |
| deadline group `OVERDUE` | not done, `due_date < today` |
| `doneLate` | tasks whose stored `completed_late` flag is true: set when the task was completed on a day after its due date |
| `percent` | `done / total × 100`, rounded to one decimal; `0` when `total = 0` |

Executor roles: `MAIN`, `EQUAL`, `CO`. Co-executors (`CO`) are **excluded** from every per-person and per-unit figure (BR-027); removed executors (`removed_at` set) are excluded from all pair-based figures.

### Shared filter parameters

Parsed by `task.FilterFromQuery` for every endpoint in this section and validated in `task.Service.Where`. All optional.

| Name | Type | Meaning | Allowed values / notes |
|---|---|---|---|
| `status` | string | task status | `IN_PROGRESS`, `OVERDUE`, `DONE`; anything else → 400 |
| `deadlineGroup` | string | deadline group | `NEAR`, `TODAY`, `OVERDUE`, or `REST` (= `IN_PROGRESS` with no deadline group: more than 3 days left or no due date); anything else → 400 |
| `docType` | int64 | document type (reference item id) | malformed or `0` = ignored |
| `taskType` | int64 | task type (reference item id) | malformed or `0` = ignored |
| `form` | int64 | task form (reference item id) | malformed or `0` = ignored |
| `unitId` | int64 | tasks with an active executor whose unit is inside this unit's scope (`edo_unit_in_scope`, so subordinate curated organisations count) | malformed or `0` = ignored |
| `executorId` | int64 | tasks where this employee is an active executor | malformed or `0` = ignored |
| `giverId` | int64 | tasks given by this employee | malformed or `0` = ignored |
| `responsible` | bool | with `true`, `unitId` and `executorId` match only `MAIN`/`EQUAL` executors | only the literal `true` enables |
| `from` | date | due date ≥ | `YYYY-MM-DD`; else 400 |
| `to` | date | due date ≤ | `YYYY-MM-DD`; else 400 |
| `sentFrom` | date | period start: sent on or after this day (00:00 in `app.timezone`) | `YYYY-MM-DD`; else 400 |
| `sentTo` | date | period end: sent on or before this day (inclusive, `< day+1` in `app.timezone`) | `YYYY-MM-DD`; else 400 |
| `q` | string | case-insensitive substring of the task number or text (`%`, `_`, `\` taken literally) | trimmed; empty = ignored |
| `mine` | bool | only tasks where the reader is an active executor (any role, `CO` included) | only `true` enables |
| `needsReassign` | bool | only tasks flagged `needs_reassign` | only `true` enables |
| `awaitingReview` | bool | only open tasks with at least one active executor in status `RESULT_SUBMITTED` | only `true` enables |
| `cf.<code>` | string | custom-field filter; the field (active or inactive) must be marked filterable. `MULTI_SELECT`: the stored array contains the value; other types (`BOOLEAN` as `true`/`false`, select, text…): the stored value as text equals the value. Only the first value of a repeated key is used | unknown or non-filterable code → 400 |
| `sort` | string | parsed but **not used** by any endpoint in this section (not validated either) | — |
| `lang` | string | response language for labels and file contents (read by the auth middleware): `?lang=` wins, then `Accept-Language`, then the person's saved locale, then `uz` | `uz`, `uz-Cyrl` (also `kr`), `ru` |

Note: numeric id parameters are read with `httpx.QueryID`; a non-numeric value is silently treated as "no filter", not as an error.

### Common errors

| HTTP | Code | When |
|---|---|---|
| 401 | `AUTH-NO-SESSION` | no valid session (all endpoints use `auth.RequireAuth`) |
| 400 | `ERR-VALIDATION` | a shared filter parameter is invalid. `reason` carries the detail, e.g. `status must be IN_PROGRESS, OVERDUE or DONE`, `deadlineGroup must be NEAR, TODAY, OVERDUE or REST`, `sentFrom must be a date like 2026-12-31` (same text for `from`, `to`, `sentTo`), `cf.<code>: not a filterable field` |
| 500 | `ERR-INTERNAL` | unexpected database or server error (also when the session lookup itself fails) |

---

#### `GET /api/v1/dashboard/summary`
The row of cards on the main screen: tasks by state (FR-037).

- **Who:** any signed-in user; figures limited to the tasks they may see (`TaskCondition`). No `ExecutorInView` narrowing — this counts tasks, not pairs.
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| all [shared filter parameters](#shared-filter-parameters) | — | no | narrow the counted tasks | see table above |

- **Response:** each task counted once.

```json
{
  "total": 120,
  "done": 70,
  "doneLate": 12,
  "inProgress": 38,
  "overdue": 12,
  "percent": 58.3,
  "near": 5,
  "today": 2
}
```

| Field | Counts |
|---|---|
| `total` | visible tasks matching the filter |
| `done` | of those, status `DONE` |
| `doneLate` | of those, `completed_late = true` (subset of `done`) |
| `inProgress` | status `IN_PROGRESS` (includes `near`, `today` and permanent tasks) |
| `overdue` | status `OVERDUE` (not done, due date before today) |
| `percent` | `done / total × 100`, one decimal (`math.Round`) |
| `near` | deadline group `NEAR` (not done, 1–3 days left) |
| `today` | deadline group `TODAY` (not done, due today) |

`total = done + inProgress + overdue`. The "in progress (the rest)" card is `inProgress − near − today`, which equals the list with `deadlineGroup=REST`.

- **Errors:** [common errors](#common-errors).

#### `GET /api/v1/dashboard/overdue-by-form`
Overdue tasks broken down by task form (BR-071).

- **Who:** any signed-in user; tasks limited by `TaskCondition`.
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| all [shared filter parameters](#shared-filter-parameters) | — | no | narrow the counted tasks (combined with the fixed `status = OVERDUE`) | see table above |

- **Response:** array; one item per form that has at least one overdue task, ordered by `count` descending, then `formId` ascending. Empty array when none (e.g. with `status=DONE`).

```json
[
  { "formId": 31, "label": "Axborot", "count": 7 },
  { "formId": 30, "label": "Taqdimot", "count": 2 }
]
```

| Field | Meaning |
|---|---|
| `formId` | reference item id of the task form |
| `label` | form name in the request language, falling back to `uz` when empty |
| `count` | visible tasks with status `OVERDUE` and this form, matching the filter |

- **Errors:** [common errors](#common-errors).

#### `GET /api/v1/dashboard/by-executor`
Executors ranked by number of tasks, with their tasks by state (FR-039).

- **Who:** any signed-in user; tasks limited by `TaskCondition`, executors by `ExecutorInView`.
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| `size` | int | no | how many executors to return (top N) | absent → `10`; `≤ 0` or non-numeric → `20`; capped at `200` |
| `page` | int | no | parsed by `httpx.Page` but **ignored** (no offset) | — |
| all [shared filter parameters](#shared-filter-parameters) | — | no | narrow the tasks | see table above |

- **Response:** array of executors, ordered by task count (`total`) descending, then `fullName`. Only `MAIN`/`EQUAL`, non-removed executors that the reader may see.

```json
[
  {
    "employeeId": 42,
    "fullName": "Karimov Anvar",
    "unitName": "Moliya bo'limi",
    "total": 9,
    "done": 5,
    "doneLate": 1,
    "inProgress": 3,
    "overdue": 1,
    "percent": 55.6
  }
]
```

| Field | Meaning |
|---|---|
| `employeeId`, `fullName` | the executor |
| `unitName` | name of the executor's **current** primary unit (`edo_employee_unit`), request language with `uz` fallback; `null` when they have no current workplace |
| `total` | distinct tasks on which this person is an active main/equal executor |
| `done`, `doneLate`, `inProgress`, `overdue`, `percent` | those tasks by **task** status (see [Common definitions](#common-definitions)) |

Note: states here are task-level. An executor already released from a task that is still open is counted under the task's `inProgress`/`overdue`, unlike `/dashboard/overview`, which counts that pair as done.

Note: the service comment says "limit 0 means all" (internally 1000), but over HTTP the limit can never be 0: it is always between 1 and 200.

- **Errors:** [common errors](#common-errors).

#### `GET /api/v1/dashboard/overview`
The main table of the home page («Общие показатели»): task–executor pairs by vertical and unit (`view=units`) or by executor, paged (`view=executors`).

- **Who:** any signed-in user; tasks limited by `TaskCondition`, pairs by `ExecutorInView` (a deputy sees only his own vertical's people and units; e.g. in the test, head A's total is 4 and head B's is 3 out of 7).
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| `view` | string | no | layout | `units` (default when empty), `executors`; anything else → 400 |
| `page` | int | no | 0-based page of executors; used only with `view=executors` | negative/non-numeric → `0` |
| `size` | int | no | page size; used only with `view=executors` | absent → `10`; `≤ 0` or non-numeric → `20`; capped at `200` |
| all [shared filter parameters](#shared-filter-parameters) | — | no | narrow the tasks | see table above |

- **Counting (both views):** the unit of counting is a **pair** = one visible task × one active (not removed) `MAIN` or `EQUAL` executor visible to the reader. A pair's state is:
  - `DONE` when the executor's status is `RELEASED` **or** the task is `DONE`;
  - else `OVERDUE` when the task is `OVERDUE`;
  - else in progress (this includes executors in `RESULT_SUBMITTED`/`RETURNED`). `today` / `near` are in-progress pairs whose task has deadline group `TODAY` / `NEAR`.

  So `total = done + inProgress + overdue`, and `today + near ≤ inProgress`. A pair's unit is the executor's unit at close, else their current unit.

- **`Cells` object** (used by `total`, groups, rows and executors):

| Field | Meaning |
|---|---|
| `total` | pairs |
| `done` | pairs in state `DONE` |
| `inProgress` | pairs in progress |
| `today` | in-progress pairs, task due today |
| `near` | in-progress pairs, task due in 1–3 days |
| `overdue` | pairs in state `OVERDUE` |
| `byDocType` | object: key = document-type reference id **as a string**, value = pairs (all states) of tasks with that type; only non-zero keys present |
| `byForm` | object: key = task-form reference id as a string, value = pairs (all states); only non-zero keys present |

There is no `percent` and no `doneLate` in `Cells`.

- **Response, `view=units`** (`executors` is `null`):

```json
{
  "columns": {
    "docTypes": [ { "id": 10, "code": "PQ", "label": "Prezident qarori" } ],
    "forms": [
      { "id": 30, "code": "TAQDIMOT", "label": "Taqdimot" },
      { "id": 31, "code": "AXBOROT",  "label": "Axborot" }
    ]
  },
  "total": {
    "total": 7, "done": 3, "inProgress": 3, "today": 1, "near": 1, "overdue": 1,
    "byDocType": { "10": 7 }, "byForm": { "31": 7 }
  },
  "groups": [
    {
      "unitId": 2,
      "label": "Deputy A vertical",
      "headName": "Heada",
      "cells": { "total": 4, "done": 3, "inProgress": 1, "today": 0, "near": 1, "overdue": 0, "byDocType": { "10": 4 }, "byForm": { "31": 4 } },
      "rows": [
        {
          "kind": "unit",
          "unitId": 5,
          "label": "Department A",
          "external": false,
          "people": [ { "id": 42, "fullName": "Karimov" } ],
          "cells": { "total": 4, "done": 3, "inProgress": 1, "today": 0, "near": 1, "overdue": 0, "byDocType": { "10": 4 }, "byForm": { "31": 4 } }
        }
      ]
    },
    {
      "unitId": 3,
      "label": "Deputy B vertical",
      "headName": null,
      "cells": { "total": 3, "done": 0, "inProgress": 2, "today": 1, "near": 0, "overdue": 1, "byDocType": { "10": 3 }, "byForm": { "31": 3 } },
      "rows": [
        { "kind": "unit", "unitId": 6, "label": "Department B", "external": false, "people": [ { "id": 43, "fullName": "Saidov" } ],
          "cells": { "total": 2, "done": 0, "inProgress": 2, "today": 1, "near": 0, "overdue": 0, "byDocType": { "10": 2 }, "byForm": { "31": 2 } } },
        { "kind": "unit", "unitId": 90, "label": "Kadastr agentligi", "external": true, "people": [ { "id": 44, "fullName": "Qodirov" } ],
          "cells": { "total": 1, "done": 0, "inProgress": 0, "today": 0, "near": 0, "overdue": 1, "byDocType": { "10": 1 }, "byForm": { "31": 1 } } }
      ]
    }
  ],
  "executors": null
}
```

(Figures follow `internal/server/dashboard_overview_test.go`: one executor released from a shared task, a co-executor left out, 7 pairs in all.)

| Field | Meaning |
|---|---|
| `columns.docTypes` | **all active** `DOC_TYPE` reference items (whether or not they have counts), ordered by `sort_order`, `id`; `label` in request language with `uz` fallback |
| `columns.forms` | all active `TASK_FORM` items; codes `TAQDIMOT`, `AXBOROT`, `HISOBOT`, `AMALIY` first in that order, then the rest by `sort_order`, `id` |
| `total` | `Cells` over all pairs |
| `groups[]` | one group per unit directly under a root unit of the main organisation (a "vertical"), ordered by root `sort_order`/id then unit `sort_order`/id; then one group per root unit of the main organisation (holding only its own people). Groups with no rows are omitted |
| `groups[].unitId`, `label` | the group's unit and its name |
| `groups[].headName` | an active employee whose current unit is the group's unit and who has a `HEAD` role assignment valid today (preferring one whose scope is exactly this unit, then by name, id); `null` when none |
| `groups[].cells` | sum of the group's rows |
| `rows[].kind` | `direct` = people whose pair unit is exactly the group's unit (always first; `label` omitted); `unit` = a sub-unit of the group's unit, or a root unit of a subordinate organisation curated by the group's unit, with everything in its scope (`edo_unit_in_scope`) |
| `rows[].unitId` | the row's unit (for `direct`, the group's own unit) |
| `rows[].label` | unit name; omitted (`omitempty`) for `direct` rows |
| `rows[].external` | `true` for a subordinate organisation's row |
| `rows[].people` | distinct executors counted in the row, by their pair count descending, then name, then id |
| `rows[].cells` | `Cells` over the row's pairs. Rows with `total = 0` are omitted. Sub-unit rows come before curated-organisation rows, each by `sort_order`, id |

Note: `total` counts every pair, but a pair appears in a group only if its unit is the group unit, inside a sub-unit row, or inside a curated-organisation row of a vertical. Pairs whose executor has no unit, or whose unit lies outside that layout (e.g. a subordinate organisation curated directly by a root unit, or a unit nested in a root unit other than via a vertical), count in `total` but in no group. The test asserts that groups add up to `total` only for its fixture.

- **Response, `view=executors`** (`groups` is `[]`, `executors` is set; `columns` and `total` as above):

```json
{
  "columns": { "docTypes": [], "forms": [] },
  "total": { "total": 7, "done": 3, "inProgress": 3, "today": 1, "near": 1, "overdue": 1, "byDocType": {}, "byForm": {} },
  "groups": [],
  "executors": {
    "items": [
      {
        "employeeId": 42,
        "fullName": "Karimov",
        "unitName": "Department A",
        "external": false,
        "cells": { "total": 4, "done": 3, "inProgress": 1, "today": 0, "near": 1, "overdue": 0, "byDocType": { "10": 4 }, "byForm": { "31": 4 } }
      }
    ],
    "total": 3
  }
}
```

(`columns`/`byDocType`/`byForm` abbreviated above.)

| Field | Meaning |
|---|---|
| `executors.items` | one item per executor with at least one visible pair, ordered by `cells.total` descending, then `fullName`, then `employeeId`; the slice `[page × size, page × size + size)` |
| `items[].unitName` | name of the executor's **current** primary unit; `null` when none |
| `items[].external` | `true` when that current unit belongs to an organisation other than the main one (the one with no parent); `false` when there is no current unit |
| `items[].cells` | `Cells` over the executor's pairs |
| `executors.total` | number of executors (all pages) |

Paging is inside `data.executors`; the envelope's `paging`/`totalCount` are not filled. A page past the end returns `items: []` with the real `total`.

- **Errors:**

| HTTP | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | `view` is not `units`/`executors` (detail `view must be units or executors`); invalid shared filter |
| 401 | `AUTH-NO-SESSION` | not signed in |
| 500 | `ERR-INTERNAL` | unexpected error |

#### `GET /api/v1/dashboard/by-unit`
Opens one level of the organisation structure with each unit's tasks by state, plus the people working directly in the opened unit (FR-038, BR-090).

- **Who:** any signed-in user; tasks limited by `TaskCondition`, executors/units by `ExecutorInView`.
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| `parentId` | int64 | no | unit to open | absent, `0` or non-numeric → top level: root unit(s) of the main organisation. Otherwise: units whose parent is `parentId`, plus the root unit of every subordinate organisation whose curator unit is `parentId`. A non-existent id gives empty arrays, not 404 |
| all [shared filter parameters](#shared-filter-parameters) | — | no | narrow the tasks | see table above |

- **Response:**

```json
{
  "units": [
    {
      "unitId": 5,
      "label": "Department A",
      "hasChildren": true,
      "total": 14,
      "done": 8,
      "doneLate": 2,
      "inProgress": 4,
      "overdue": 2,
      "percent": 57.1
    }
  ],
  "people": [
    {
      "employeeId": 42,
      "fullName": "Karimov Anvar",
      "unitName": "Deputy A vertical",
      "total": 3,
      "done": 2,
      "doneLate": 0,
      "inProgress": 1,
      "overdue": 0,
      "percent": 66.7
    }
  ]
}
```

| Field | Meaning |
|---|---|
| `units[]` | child units (see `parentId`) that have at least one counted pair; units with no tasks are omitted. Ordered by organisation id, `sort_order`, id |
| `units[].label` | unit name, request language with `uz` fallback |
| `units[].hasChildren` | the unit has sub-units **or** curates a subordinate organisation |
| `units[].total` … `percent` | **distinct tasks** having at least one visible main/equal executor whose unit is inside this unit's scope (sub-units and curated organisations included); a task counts once per unit however many of its people work there. States are task-level |
| `people[]` | only when `parentId ≠ 0` (always `[]` at top level): visible main/equal executors whose pair unit is **exactly** `parentId`, ordered by task count descending, then name |
| `people[].unitName` | the name of the opened unit `parentId` (not the person's current unit) |
| `people[].total` … `percent` | distinct tasks of that person (in that unit), by task status |

- **Errors:** [common errors](#common-errors).

---

#### `GET /api/v1/reports/tasks.xlsx`
Excel export of the filtered task list, one row per executor (section 7.2, FR-034/035).

- **Who:** any signed-in user; tasks limited by `TaskCondition` (an executor gets their own tasks). The executor comment column is further limited (see below).
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| all [shared filter parameters](#shared-filter-parameters) | — | no | narrow the tasks (`sort` is ignored; order is fixed) | see table above |
| `lang` | string | no | language of the sheet name, headers, statuses and file name; downloads carry no `Accept-Language`, so pass it here | `uz`, `uz-Cyrl`, `ru` |

- **Response:** a binary file, not the JSON envelope.
  - `Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`
  - `Content-Disposition: attachment; filename="report.xlsx"; filename*=UTF-8''<url-escaped "<XLS-TASKS-TITLE> YYYY-MM-DD.xlsx">` — date in GMT+5, e.g. `Topshiriqlar ro'yxati 2026-12-07.xlsx` (`uz`), `Список поручений 2026-12-07.xlsx` (`ru`)
  - `Cache-Control: no-store`
  - One sheet named `XLS-TASKS-TITLE` in the request language (cut to 31 characters). Row 1 is a frozen header with an autofilter over the data; A4 landscape, fit to one page wide, footer `page / pages`.
  - One row per **active (not removed) executor of every role, co-executors included**, ordered by task due date (nulls last), task id, role (`MAIN`, `EQUAL`, `CO`), executor row id. Cap: 50 000 data rows.

| # | Header code | Content |
|---|---|---|
| 1 | `XLS-NUMBER` | task number |
| 2 | `XLS-DOC-TYPE` | document type name |
| 3 | `XLS-TASK-TYPE` | task type name |
| 4 | `XLS-FORM` | task form name |
| 5 | `XLS-SUMMARY` | task text as plain text (full, not truncated) |
| 6 | `XLS-GIVER` | giver's full name |
| 7 | `XLS-EXECUTOR` | executor's full name |
| 8 | `XLS-ROLE` | `ROLE-MAIN` / `ROLE-EQUAL` / `ROLE-CO`, translated |
| 9 | `XLS-UNIT` | executor's unit at close, else current unit (empty if none) |
| 10 | `XLS-DUE` | due date `DD.MM.YYYY` (empty for permanent tasks) |
| 11 | `XLS-STATUS` | task status `ST-*`, translated |
| 12 | `XLS-EX-STATUS` | executor status `EX-*` (`IN_PROGRESS`, `RESULT_SUBMITTED`, `RETURNED`, `RELEASED`, `REMOVED`), translated; `—` for a co-executor |
| 13 | `XLS-COMMENT` | the executor's latest non-withdrawn `RESULT` entry text, only if the reader may see it: any `GIVER` and any unscoped `HEAD` see all; a scoped `HEAD` sees executors in their scope; everyone sees their own; otherwise empty |
| 14 | `XLS-DONE-DATE` | task completion date (in `app.timezone`), `DD.MM.YYYY` |
| 15 | `XLS-LATE` | for `DONE` tasks `YES`/`NO` (translated) from `completed_late`; empty otherwise |
| 16+ | custom field label | one column per custom field with "show in export" set (**inactive fields included**), in field order; value shown as a person reads it (option labels, `YES`/`NO`, dates `DD.MM.YYYY`, numbers without decimals, multi-select joined with `, `) |

Header texts (e.g. `ru`): Номер, Вид документа, Тип поручения, Форма поручения, Содержание, Постановщик, Исполнитель (Ф.И.О.), Роль, Подразделение, Срок, Статус, Статус исполнителя, Комментарий исполнителя, Дата исполнения, Исполнено с опозданием.

- **Errors:** returned as the JSON envelope (the workbook is built before anything is written).

| HTTP | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | more than 50 000 rows (detail `more than 50000 rows; narrow the filter`); invalid shared filter |
| 401 | `AUTH-NO-SESSION` | not signed in |
| 500 | `ERR-INTERNAL` | unexpected error |

#### `GET /api/v1/reports/svod`
The svod (summary) report for the Chairman: tasks grouped by one or two fields, as JSON (section 7.3, BR-062, FR-036).

- **Who:** signed-in users with a `GIVER` or `HEAD` role (scoped or not; `auth.RequireRole`). Tasks limited by `TaskCondition`; when grouping by `executor`, `unit` or `organization`, executors also by `ExecutorInView`.
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| `groupBy` | string, comma-separated | **yes** | one or two different grouping fields (blank items ignored, spaces trimmed) | `executor`, `unit`, `organization`, `docType`, `taskType`, `form`, `status`, `month` |
| all [shared filter parameters](#shared-filter-parameters) | — | no | narrow the tasks | see table above |

  Grouping keys:

| Field | Key value |
|---|---|
| `executor` | executor's full name |
| `unit` | name of the executor's unit (at close, else current) |
| `organization` | name of the organisation of that unit |
| `docType` / `taskType` / `form` | reference item name |
| `status` | task status translated (`ST-*`) |
| `month` | month of the task's **due date**, `MM.YYYY` |

  Missing values (no unit, no due date…) appear as `NONE-VALUE` (`uz` «ko'rsatilmagan», `ru` «не указано»). Names use the request language with `uz` fallback.

- **Counting:** each row counts **distinct tasks** in its group. With `executor`, `unit` or `organization` in `groupBy`, rows are built from task–executor pairs (active `MAIN`/`EQUAL` executors visible via `ExecutorInView`), so one task can count in several rows; otherwise from tasks. `total` always counts each visible task matching the filter **once** over tasks only (no `ExecutorInView`) and equals `/dashboard/summary` — so rows need not add up to it. States are task-level (see [Common definitions](#common-definitions)).

- **Response:**

```json
{
  "groupBy": ["unit", "status"],
  "groupNames": ["Bo'lim", "Holat"],
  "rows": [
    { "keys": ["Department A", ""], "subtotal": true,  "total": 9, "done": 5, "doneLate": 1, "inProgress": 3, "overdue": 1, "percent": 55.6 },
    { "keys": ["Department A", "Bajarilgan"], "subtotal": false, "total": 5, "done": 5, "doneLate": 1, "inProgress": 0, "overdue": 0, "percent": 100 },
    { "keys": ["Department A", "Bajarilmoqda"], "subtotal": false, "total": 3, "done": 0, "doneLate": 0, "inProgress": 3, "overdue": 0, "percent": 0 },
    { "keys": ["Department A", "Bajarilmagan"], "subtotal": false, "total": 1, "done": 0, "doneLate": 0, "inProgress": 0, "overdue": 1, "percent": 0 }
  ],
  "total": { "total": 120, "done": 70, "doneLate": 12, "inProgress": 38, "overdue": 12, "percent": 58.3 },
  "filters": "Yuborilgan: 01.11.2026 – 30.11.2026",
  "generatedAt": "2026-12-07T14:05:00.123456+05:00"
}
```

(Texts as in the `uz` locale; unit names illustrative.)

| Field | Meaning |
|---|---|
| `groupBy` | the fields as given |
| `groupNames` | translated column titles `GRP-<field>` (e.g. `ru`: Исполнитель, Подразделение, Организация, Вид документа, Тип поручения, Форма поручения, Статус, Месяц срока) |
| `rows[].keys` | one string per grouping field |
| `rows[].subtotal` | only with two fields: `true` for the first field's subtotal row, whose second key is `""`; it comes right before that group's detail rows |
| `rows[]` counts | `total`, `done`, `doneLate`, `inProgress`, `overdue`, `percent` (one decimal, rounded half up) |
| `total` | grand total, each task once |
| `filters` | the filter in words, `; `-separated, in this order: sent period, status, deadline group, due period, doc type, task type, form, unit, executor, giver, `q` (in «»), mine, needsReassign, awaitingReview, custom fields (by code, as `label: value`). `SVOD-NO-FILTERS` («все поручения») when none |
| `generatedAt` | server time when the report was built (RFC 3339, server's local zone) |

Row order: by first key text (nulls last), then second key (nulls first). Ordering uses the raw value before translation/formatting: `status` sorts by code (`DONE`, `IN_PROGRESS`, `OVERDUE`), `month` by `YYYY-MM`.

Note: with two fields, a detail row whose second key is genuinely null also sorts first and shows `NONE-VALUE`; it is told apart from the subtotal only by `subtotal`.

Note: `filters` ignores `responsible`. `deadlineGroup=REST` is described with the code `DG-REST`, which no locale file defines, so the raw code `DG-REST` appears in the text.

- **Errors:**

| HTTP | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | `groupBy` missing or more than two fields (detail `groupBy: one or two of executor, unit, organization, docType, taskType, form, status, month`); the same field twice (`groupBy: two different fields`); unknown field (`groupBy: unknown field "<name>"`); invalid shared filter |
| 401 | `AUTH-NO-SESSION` | not signed in |
| 403 | `AUTH-FORBIDDEN` | signed in without a `GIVER` or `HEAD` role (e.g. a plain executor or an administrator only) |
| 500 | `ERR-INTERNAL` | unexpected error |

#### `GET /api/v1/reports/svod.xlsx`
The same svod as `GET /reports/svod`, laid out for printing on A4.

- **Who:** same as `/reports/svod` (`GIVER` or `HEAD`).
- **Query parameters:** identical to `/reports/svod` (`groupBy` required, all [shared filter parameters](#shared-filter-parameters)), plus `lang` for the file language (downloads carry no `Accept-Language`).
- **Response:** a binary file.
  - `Content-Type: application/vnd.openxmlformats-officedocument.spreadsheetml.sheet`
  - `Content-Disposition: attachment; filename="report.xlsx"; filename*=UTF-8''<url-escaped "<SVOD-TITLE> YYYY-MM-DD.xlsx">` (date in GMT+5), e.g. `Topshiriqlar ijrosi bo'yicha svod hisobot 2026-12-07.xlsx`
  - `Cache-Control: no-store`
  - One sheet named `Svod`:

| Row | Content |
|---|---|
| 1 | title `SVOD-TITLE`, merged across all columns |
| 2 | `SVOD-DATE` with the generation time `DD.MM.YYYY HH:mm` (GMT+5) |
| 3 | `SVOD-FILTERS` with the `filters` text |
| 4 | empty |
| 5 | header: the group names, then `SVOD-TOTAL`, `SVOD-DONE`, `SVOD-LATE`, `SVOD-IN-PROGRESS`, `SVOD-OVERDUE`, `SVOD-PERCENT` (`ru`: Всего, Исполнено, в т.ч. с опозданием, Исполняется, Не исполнено, Исполнение, %) |
| 6… | one row per svod row: key cells, then `total`, `done`, `doneLate`, `inProgress`, `overdue` as integers and `percent` as a number with format `0.0`. Subtotal rows (bold, grey) show `<key> — SVOD-SUBTOTAL` in the first cell and an empty second cell |
| last | grand total (bold, highlighted): `SVOD-GRAND` («ИТОГО») in the first cell, then the `total` counts |

  Header row 5 is frozen and repeated on every printed page; key columns are 34 wide, number columns 13. One grouping field → portrait, two → landscape; fit to one page wide; footer `page / pages`.

- **Errors:** same as `/reports/svod`, returned as the JSON envelope.

---

## Endpoint index

108 endpoints.

| Method | Path | Section |
|---|---|---|
| GET | `/api/v1/auth/providers` | [Authentication, settings and supporting endpoints](#get-apiv1authproviders) |
| POST | `/api/v1/auth/login` | [Authentication, settings and supporting endpoints](#post-apiv1authlogin) |
| POST | `/api/v1/auth/logout` | [Authentication, settings and supporting endpoints](#post-apiv1authlogout) |
| GET | `/api/v1/auth/login/{provider}` | [Authentication, settings and supporting endpoints](#get-apiv1authloginprovider) |
| GET | `/api/v1/auth/callback/{provider}` | [Authentication, settings and supporting endpoints](#get-apiv1authcallbackprovider-and-post-apiv1authcallbackprovider) |
| POST | `/api/v1/auth/callback/{provider}` | [Authentication, settings and supporting endpoints](#get-apiv1authcallbackprovider-and-post-apiv1authcallbackprovider) |
| GET | `/api/v1/me` | [Authentication, settings and supporting endpoints](#get-apiv1me) |
| PATCH | `/api/v1/me` | [Authentication, settings and supporting endpoints](#patch-apiv1me) |
| GET | `/api/v1/auth/dev/users` | [Authentication, settings and supporting endpoints](#get-apiv1authdevusers) |
| POST | `/api/v1/auth/dev/login` | [Authentication, settings and supporting endpoints](#post-apiv1authdevlogin) |
| GET | `/api/v1/admin/auth-providers` | [Authentication, settings and supporting endpoints](#get-apiv1adminauth-providers) |
| POST | `/api/v1/admin/auth-providers` | [Authentication, settings and supporting endpoints](#post-apiv1adminauth-providers) |
| PATCH | `/api/v1/admin/auth-providers/{id}` | [Authentication, settings and supporting endpoints](#patch-apiv1adminauth-providersid) |
| DELETE | `/api/v1/admin/auth-providers/{id}` | [Authentication, settings and supporting endpoints](#delete-apiv1adminauth-providersid) |
| GET | `/api/v1/public/branding` | [Authentication, settings and supporting endpoints](#get-apiv1publicbranding) |
| GET | `/api/v1/settings` | [Authentication, settings and supporting endpoints](#get-apiv1settings) |
| PUT | `/api/v1/settings/{key}` | [Authentication, settings and supporting endpoints](#put-apiv1settingskey) |
| POST | `/api/v1/settings/number-template/preview` | [Authentication, settings and supporting endpoints](#post-apiv1settingsnumber-templatepreview) |
| GET | `/api/v1/references/{kind}` | [Authentication, settings and supporting endpoints](#get-apiv1referenceskind) |
| POST | `/api/v1/references/{kind}` | [Authentication, settings and supporting endpoints](#post-apiv1referenceskind) |
| PATCH | `/api/v1/references/{kind}/{id}` | [Authentication, settings and supporting endpoints](#patch-apiv1referenceskindid) |
| DELETE | `/api/v1/references/{kind}/{id}` | [Authentication, settings and supporting endpoints](#delete-apiv1referenceskindid) |
| GET | `/api/v1/custom-fields` | [Authentication, settings and supporting endpoints](#get-apiv1custom-fields) |
| POST | `/api/v1/custom-fields` | [Authentication, settings and supporting endpoints](#post-apiv1custom-fields) |
| PATCH | `/api/v1/custom-fields/{id}` | [Authentication, settings and supporting endpoints](#patch-apiv1custom-fieldsid) |
| DELETE | `/api/v1/custom-fields/{id}` | [Authentication, settings and supporting endpoints](#delete-apiv1custom-fieldsid) |
| POST | `/api/v1/files` | [Authentication, settings and supporting endpoints](#post-apiv1files) |
| GET | `/api/v1/files/{id}/download` | [Authentication, settings and supporting endpoints](#get-apiv1filesiddownload) |
| POST | `/api/v1/settings/branding/logo` | [Authentication, settings and supporting endpoints](#post-apiv1settingsbrandinglogo) |
| DELETE | `/api/v1/settings/branding/logo` | [Authentication, settings and supporting endpoints](#delete-apiv1settingsbrandinglogo) |
| GET | `/api/v1/public/logo` | [Authentication, settings and supporting endpoints](#get-apiv1publiclogo) |
| GET | `/api/v1/notifications` | [Authentication, settings and supporting endpoints](#get-apiv1notifications) |
| GET | `/api/v1/notifications/unread-count` | [Authentication, settings and supporting endpoints](#get-apiv1notificationsunread-count) |
| POST | `/api/v1/notifications/read-all` | [Authentication, settings and supporting endpoints](#post-apiv1notificationsread-all) |
| POST | `/api/v1/notifications/{id}/read` | [Authentication, settings and supporting endpoints](#post-apiv1notificationsidread) |
| GET | `/api/v1/me/telegram` | [Authentication, settings and supporting endpoints](#get-apiv1metelegram) |
| POST | `/api/v1/me/telegram/link` | [Authentication, settings and supporting endpoints](#post-apiv1metelegramlink) |
| DELETE | `/api/v1/me/telegram` | [Authentication, settings and supporting endpoints](#delete-apiv1metelegram) |
| GET | `/api/v1/audit-log` | [Authentication, settings and supporting endpoints](#get-apiv1audit-log) |
| GET | `/api/v1/audit-log/actions` | [Authentication, settings and supporting endpoints](#get-apiv1audit-logactions) |
| GET | `/healthz` | [Authentication, settings and supporting endpoints](#get-healthz) |
| GET | `/api/v1/organizations` | [Organisation structure](#get-apiv1organizations) |
| POST | `/api/v1/organizations` | [Organisation structure](#post-apiv1organizations) |
| PATCH | `/api/v1/organizations/{id}` | [Organisation structure](#patch-apiv1organizationsid) |
| GET | `/api/v1/org-units` | [Organisation structure](#get-apiv1org-units) |
| POST | `/api/v1/org-units` | [Organisation structure](#post-apiv1org-units) |
| PATCH | `/api/v1/org-units/{id}` | [Organisation structure](#patch-apiv1org-unitsid) |
| POST | `/api/v1/org-units/{id}/move` | [Organisation structure](#post-apiv1org-unitsidmove) |
| GET | `/api/v1/org-units/{id}/employees` | [Organisation structure](#get-apiv1org-unitsidemployees) |
| GET | `/api/v1/positions` | [Organisation structure](#get-apiv1positions) |
| POST | `/api/v1/positions` | [Organisation structure](#post-apiv1positions) |
| PATCH | `/api/v1/positions/{id}` | [Organisation structure](#patch-apiv1positionsid) |
| DELETE | `/api/v1/positions/{id}` | [Organisation structure](#delete-apiv1positionsid) |
| GET | `/api/v1/employees` | [Organisation structure](#get-apiv1employees) |
| POST | `/api/v1/employees` | [Organisation structure](#post-apiv1employees) |
| GET | `/api/v1/employees/{id}` | [Organisation structure](#get-apiv1employeesid) |
| PATCH | `/api/v1/employees/{id}` | [Organisation structure](#patch-apiv1employeesid) |
| POST | `/api/v1/employees/{id}/password` | [Organisation structure](#post-apiv1employeesidpassword) |
| POST | `/api/v1/employees/{id}/sessions/revoke` | [Organisation structure](#post-apiv1employeesidsessionsrevoke) |
| POST | `/api/v1/employees/{id}/dismiss` | [Organisation structure](#post-apiv1employeesiddismiss) |
| POST | `/api/v1/employees/{id}/employments` | [Organisation structure](#post-apiv1employeesidemployments) |
| PATCH | `/api/v1/employments/{id}` | [Organisation structure](#patch-apiv1employmentsid) |
| POST | `/api/v1/employees/{id}/roles` | [Organisation structure](#post-apiv1employeesidroles) |
| DELETE | `/api/v1/role-assignments/{id}` | [Organisation structure](#delete-apiv1role-assignmentsid) |
| POST | `/api/v1/employees/{id}/identities` | [Organisation structure](#post-apiv1employeesididentities) |
| DELETE | `/api/v1/identities/{id}` | [Organisation structure](#delete-apiv1identitiesid) |
| GET | `/api/v1/structure-import` | [Organisation structure](#get-apiv1structure-import) |
| GET | `/api/v1/structure-import/template.xlsx` | [Organisation structure](#get-apiv1structure-importtemplatexlsx) |
| POST | `/api/v1/structure-import` | [Organisation structure](#post-apiv1structure-import) |
| GET | `/api/v1/tasks` | [Tasks](#get-apiv1tasks) |
| GET | `/api/v1/tasks/{id}` | [Tasks](#get-apiv1tasksid) |
| GET | `/api/v1/tasks/{id}/history` | [Tasks](#get-apiv1tasksidhistory) |
| GET | `/api/v1/tasks/{id}/entries` | [Tasks](#get-apiv1tasksidentries) |
| GET | `/api/v1/task-form` | [Tasks](#get-apiv1task-form) |
| POST | `/api/v1/tasks` | [Tasks](#post-apiv1tasks) |
| GET | `/api/v1/task-numbers/preview` | [Tasks](#get-apiv1task-numberspreview) |
| GET | `/api/v1/task-drafts` | [Tasks](#get-apiv1task-drafts) |
| POST | `/api/v1/task-drafts` | [Tasks](#post-apiv1task-drafts) |
| GET | `/api/v1/task-drafts/{id}` | [Tasks](#get-apiv1task-draftsid) |
| PUT | `/api/v1/task-drafts/{id}` | [Tasks](#put-apiv1task-draftsid) |
| DELETE | `/api/v1/task-drafts/{id}` | [Tasks](#delete-apiv1task-draftsid) |
| POST | `/api/v1/task-drafts/{id}/send` | [Tasks](#post-apiv1task-draftsidsend) |
| POST | `/api/v1/tasks/{id}/result` | [Tasks](#post-apiv1tasksidresult) |
| POST | `/api/v1/tasks/{id}/entries` | [Tasks](#post-apiv1tasksidentries) |
| DELETE | `/api/v1/tasks/{id}/files/{fileId}` | [Tasks](#delete-apiv1tasksidfilesfileid) |
| DELETE | `/api/v1/tasks/{id}/entries/{entryId}` | [Tasks](#delete-apiv1tasksidentriesentryid) |
| POST | `/api/v1/tasks/{id}/release` | [Tasks](#post-apiv1tasksidrelease) |
| POST | `/api/v1/tasks/{id}/executors/{executorId}/release` | [Tasks](#post-apiv1tasksidexecutorsexecutoridrelease) |
| POST | `/api/v1/tasks/{id}/executors/{executorId}/return` | [Tasks](#post-apiv1tasksidexecutorsexecutoridreturn) |
| POST | `/api/v1/tasks/{id}/executors/{executorId}/replace` | [Tasks](#post-apiv1tasksidexecutorsexecutoridreplace) |
| POST | `/api/v1/tasks/{id}/executors/{executorId}/make-main` | [Tasks](#post-apiv1tasksidexecutorsexecutoridmake-main) |
| POST | `/api/v1/tasks/{id}/executors/{executorId}/series-decision` | [Tasks](#post-apiv1tasksidexecutorsexecutoridseries-decision) |
| POST | `/api/v1/tasks/{id}/executors` | [Tasks](#post-apiv1tasksidexecutors) |
| PATCH | `/api/v1/tasks/{id}/due-date` | [Tasks](#patch-apiv1tasksiddue-date) |
| PATCH | `/api/v1/tasks/{id}/number` | [Tasks](#patch-apiv1tasksidnumber) |
| POST | `/api/v1/tasks/{id}/reopen` | [Tasks](#post-apiv1tasksidreopen) |
| GET | `/api/v1/series` | [Tasks](#get-apiv1series) |
| GET | `/api/v1/series/{id}` | [Tasks](#get-apiv1seriesid) |
| PATCH | `/api/v1/series/{id}` | [Tasks](#patch-apiv1seriesid) |
| POST | `/api/v1/series/{id}/stop` | [Tasks](#post-apiv1seriesidstop) |
| GET | `/api/v1/dashboard/summary` | [Dashboard and reports](#get-apiv1dashboardsummary) |
| GET | `/api/v1/dashboard/overdue-by-form` | [Dashboard and reports](#get-apiv1dashboardoverdue-by-form) |
| GET | `/api/v1/dashboard/by-executor` | [Dashboard and reports](#get-apiv1dashboardby-executor) |
| GET | `/api/v1/dashboard/overview` | [Dashboard and reports](#get-apiv1dashboardoverview) |
| GET | `/api/v1/dashboard/by-unit` | [Dashboard and reports](#get-apiv1dashboardby-unit) |
| GET | `/api/v1/reports/tasks.xlsx` | [Dashboard and reports](#get-apiv1reportstasksxlsx) |
| GET | `/api/v1/reports/svod` | [Dashboard and reports](#get-apiv1reportssvod) |
| GET | `/api/v1/reports/svod.xlsx` | [Dashboard and reports](#get-apiv1reportssvodxlsx) |
