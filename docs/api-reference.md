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
| `MSG-03` | the due date can't be before today. No longer returned: a new one-off task and a moved deadline may both be in the past |
| `MSG-04` | enter the task text or upload an approved file |
| `MSG-05` | (no longer returned: task numbers may repeat) |
| `MSG-06` | the employee is inactive and can't be an executor |
| `MSG-07` | enter the result text or attach a file |
| `MSG-08` | file rejected: format or size not allowed |
| `MSG-09` | *confirmation question* before closing a task (see 1.6) |
| `MSG-10` | a comment (reason) is required |
| `MSG-12` | no right to view this task |
| `MSG-14` | the unit still has active people or active bo'lims |
| `MSG-15` | a unit can't move under its own sub-unit. No longer returned: with a two-level tree a move can't make a cycle |
| `MSG-17` | this login is already taken |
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

The access rules check four **system roles**, stored as `role_assignment` rows:

| Role | Uzbek | Can do |
|---|---|---|
| `GIVER` | topshiriq beruvchi | create tasks and series, manage their executors, due dates, closing |
| `EXECUTOR` | ijrochi | see assigned tasks, add comments and files, send results |
| `HEAD` | rahbar | see the tasks of their unit and the units below it (vertical scoping) |
| `ADMIN` | administrator | structure, employees, references, settings, audit log, SSO providers |

An administrator does not assign these directly. Each person gets **exactly one user role**
(`role` on the employee, set with `POST`/`PATCH /employees`), and the server writes the
system-role rows for it:

| User role | Uzbek | Stored rows | Sees tasks | Gives tasks | Executes |
|---|---|---|---|---|---|
| `ADMIN` | Administrator | `ADMIN` | none | no | no |
| `CONTROLLER` | Nazoratchi | `GIVER`, no scope | all | yes | no |
| `DEPUTY` | Rais o'rinbosari | `EXECUTOR` + `HEAD` scoped to the person's own primary unit | own tasks, plus tasks with an executor in their unit or below it | no | yes |
| `EXECUTOR` | Ijrochi | `EXECUTOR` | own tasks | no | yes |

- A person's user role is derived from their rows valid today, with precedence
  `ADMIN` > `CONTROLLER` (any `GIVER`) > `DEPUTY` (any `HEAD`) > `EXECUTOR`. It is `null` for
  a person with no valid row.
- Changing the role deletes all the person's rows and writes the new ones. The `HEAD` scope of
  a `DEPUTY` follows their unit: moving a deputy to another unit moves the scope in the same
  transaction.
- Only `EXECUTOR` and `DEPUTY` can be task executors. A `CONTROLLER` or `ADMIN` named as an
  executor is refused (see section 4).
- `GET /me` and the session still carry the **system** roles (`roles[].role`), because the
  access rules check those.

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

**Who signs in how.** Everyone signs in through **urban.uz SSO**. The urban.uz account is
matched to an `ACTIVE` employee by **PINFL** (JShShIR), so every employee needs a `pinfl`
(it is required in `POST /employees`). An `EDO_*` role on the urban.uz account (`EDO_ADMIN`,
`EDO_NAZORATCHI`, `EDO_RAIS_ORINBOSARI`, `EDO_IJROCHI`) replaces the role set in EDO at sign-in,
and the employee then has `roleSource: "URBAN"`. Without one, the role set in EDO stays. Nobody
is created at sign-in; an account with no matching active employee gets `AUTH-NOT-REGISTERED`.
The local login and password form (`POST /auth/login`) is **for administrators only**: any
other person gets `401 AUTH-INVALID-CREDENTIALS`, even with the right password. The urban.uz
session (`urban_at` cookie or `Authorization: Bearer`, `GET /auth/ticket/{code}`) is described
in `docs/staging-host-and-auth.md`.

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
Signs in with login and password (the local provider) and opens a session. Only people whose
user role is `ADMIN` may sign in this way (a valid `ADMIN` row today); everyone else signs in
through urban.uz.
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
| 401 | `AUTH-INVALID-CREDENTIALS` | Unknown login, employee not `ACTIVE`, no password set (SSO-only account), wrong password, or a correct password for a person without a valid `ADMIN` role. All cases give the same answer, so the response does not reveal that the account exists. For an unknown login a dummy hash is verified so the timing matches. |
| 423 | `AUTH-LOCKED` | The account is locked. Param `{minutes}` is the time left, rounded up. Checked before the password, so even a correct password gets 423 while locked. |
| 500 | `ERR-INTERNAL` | Database error, or the stored hash is malformed |

- **Side effects:**
  - Success: resets `failed_logins` and `locked_until`, inserts an `auth_session` row (with IP and user agent truncated to 500 characters), and writes audit `LOGIN` with `{"provider":"local"}`.
  - Wrong password: increments `failed_logins` and writes audit `LOGIN_FAILED` (`reason: "wrong password"`). On reaching `auth.local.max-failed-logins` (default 5) the account is locked for `auth.local.lock-duration` (default 15m), the counter resets to 0, and audit `ACCOUNT_LOCKED` is written. The attempt that triggers the lock still returns 401.
  - Unknown or inactive login: audit `LOGIN_FAILED` (`reason: "unknown or inactive"`) with no actor.
  - Correct password but not an administrator: audit `LOGIN_FAILED` with the person as actor (`reason: "password sign-in is for administrators only"`). This does not count as a failed attempt: `failed_logins` is not incremented.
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
| `task.number_template` | string | Valid number template, see the preview endpoint (`SET-TEXT` / `SET-TEMPLATE`) | `"{DOC}-{N}"` (migration 00014 replaced the old default `"{DOC}-{YYYY}-{NNNN}"`; a template an administrator chose is kept) |
| `task.max_executors` | integer | 1–500 (`SET-NUMBER`, params `min`, `max`) | `50` |
| `reminder.time` | string | `HH:MM`, 24-hour, `^([01][0-9]|2[0-3]):[0-5][0-9]$` (`SET-TEXT` / `SET-TIME`) | `"09:00"` |
| `reminder.late_interval_days` | integer | 1–30 (`SET-NUMBER`) | `1` |
| `reminder.late_recipients` | string[] | Non-empty, no repeats, each one of `EXECUTORS`, `GIVER`, `HEADS` (`SET-RECIPIENTS`) | `["EXECUTORS","GIVER"]` |
| `file.max_size_mb` | integer | 1–1024 (`SET-NUMBER`). Interpreted as MiB. | `50` |
| `file.allowed_types` | string[] | 1–50 items (`SET-EXTS`); each `^[a-z0-9]{1,10}$`, lower-case with no dot (`SET-EXT`, param `ext`) | `["pdf","doc","docx","xls","xlsx","ppt","pptx","jpg","jpeg","png","zip","rar"]` (zip and rar added by migration 21 to the existing list too) |
| `branding.system_name` | object | `{"uz":…, "uz-Cyrl":…, "ru":…}`: `uz` required and non-empty, no other language keys, each value at most 500 bytes (`SET-NAME`) | `{"uz":"EDO Topshiriqlar","uz-Cyrl":"ЭДО Топшириқлар","ru":"ЭДО Поручения"}` |
| `telegram.enabled` | boolean | Must be a JSON boolean (`SET-BOOL`) | `false` |
| `telegram.detail_level` | string | `MINIMAL` or `FULL` (`SET-TEXT` / `SET-DETAIL`). **Has no effect since data encryption:** both send the notice and a link only, never the task text. Kept so existing clients keep working; may be removed later. | `"MINIMAL"` |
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
  "task.number_template": "{DOC}-{N}",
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
  "text": "Sizga yangi topshiriq: RT-142",
  "payload": { "number": "RT-142" },
  "createdAt": "2026-12-07T09:00:00+05:00",
  "read": false
}
```
| Field | Type | Meaning |
|---|---|---|
| `id` | int64 | |
| `type` | string | Message code `NTF-01` … `NTF-18` |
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

The organisation module (`internal/org`) models who works where. There is **one organisation**, and its units form a **two-level tree**: **blocks** (blok, `depth` 0, `parentId: null`) and **bo'lims** (`depth` 1, whose parent is a block). A person may work in either a block or a bo'lim. The tree is stored with a closure table, so "this unit and everything below it" is cheap to compute. An **employee** is a person with exactly one **user role** (`ADMIN`, `CONTROLLER`, `DEPUTY` or `EXECUTOR`, see [1.8 Roles](#18-roles)) and one current primary workplace. An administrator adds a person with five fields: full name, phone, PINFL, role and unit. Everyone signs in through urban.uz, which finds the person by PINFL; only administrators can also have a local password. **Employments** (workplaces) and **role assignments** are still stored, but the API writes them itself from the employee's `unitId` and `role`; they are returned as read-only history. Every workplace carries the built-in position `XODIM`, and positions are not part of the API any more. **Identities** link an employee to an account at an outside sign-in provider (SSO). Units are never deleted, only made inactive.

The organisation itself is created automatically with the first unit (`POST /org-units`) on a fresh installation. It is named after the `branding.system_name` setting.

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

**Dates** are `YYYY-MM-DD` strings. "Today" means the database function `edo_today()`, which is the current date in the `app.timezone` system setting.

**Errors common to every endpoint in this section:**

| HTTP | code | When |
|---|---|---|
| 401 | `AUTH-NO-SESSION` | No valid session: the cookie is missing, expired or revoked, or the employee is no longer `ACTIVE`. |
| 403 | `AUTH-FORBIDDEN` | The caller has none of the roles the endpoint requires. |
| 404 | `ERR-NOT-FOUND` | A `{id}` path parameter is not a positive integer. This check runs before the body is read. |
| 400 | `ERR-BAD-REQUEST` | The JSON body is malformed or empty, a field has the wrong JSON type, or the body is over 1 MB. This applies only to endpoints that read a JSON body. Unknown fields are ignored. |
| 500 | `ERR-INTERNAL` | An unexpected database or server error. |

**Roles used for access.** The checks use the system roles from `role_assignment` rows that are valid today (`validFrom` ≤ today ≤ `validTo`, where null means unbounded). The scope of a role is **not** considered by this module.

- **Read access** means the caller holds `GIVER`, `HEAD` or `ADMIN`: in user roles, a `CONTROLLER`, a `DEPUTY` or an `ADMIN`. An `EXECUTOR` (ijrochi) is refused.
- **Admin** means the caller holds `ADMIN`.

**Audit.** Every successful change writes one `audit_log` row with `action = "ORG_CHANGED"`, `actor_id` = the caller, the `object_type` and `object_id` listed per endpoint, and `details` holding at least `{"op": "<operation>"}`. Audit rows are written after the transaction commits. A failed audit write is only logged and does not fail the request.

**Structure lock.** Changes to units and employees (create, update, move, dismiss) run under one transaction-level advisory lock, so checks like "one administrator remains" cannot race.

**`?all=true`** (on `GET /org-units`) includes inactive units only when the caller is an administrator. For anyone else it is silently ignored.

### Shared objects

#### Organization object

Returned only by `GET /organizations`, which is kept for older clients.

```json
{
  "id": 1,
  "code": "MAIN",
  "name": { "uz": "Qo'mita", "ru": "Комитет" },
  "shortName": { "uz": "Q" },
  "label": "Qo'mita",
  "shortLabel": "Q",
  "typeId": 13,
  "parentId": null,
  "curatorUnitId": null,
  "inStaff": true,
  "active": true
}
```

| field | type | notes |
|---|---|---|
| `id` | int64 | |
| `code` | string | |
| `name` | i18n.Text | |
| `shortName` | i18n.Text | **Omitted** when the organisation has no short name. |
| `label` | string | `name` in the request language. |
| `shortLabel` | string | `shortName` in the request language. `""` when there is none. |
| `typeId` | int64 | `reference_item` of kind `ORG_TYPE`. |
| `parentId` | int64, nullable | `null` for the one organisation. A non-null value appears only on a former subordinate organisation, which the 00012 migration made inactive. |
| `curatorUnitId` | int64, nullable | Legacy. The migration sets it to `null`. |
| `inStaff` | bool | Legacy. |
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
  "headPositionId": null,
  "staffCount": null,
  "actualCount": 6,
  "sortOrder": 10,
  "validFrom": null,
  "validTo": null,
  "active": true,
  "depth": 1
}
```

| field | type | notes |
|---|---|---|
| `id` | int64 | |
| `organizationId` | int64 | Always the one organisation for units of the tree. Clients don't need it. |
| `parentId` | int64, nullable | `null` for a block; the block's id for a bo'lim. |
| `name` | i18n.Text | |
| `label` | string | `name` in the request language. |
| `typeId` | int64 | `reference_item` of kind `UNIT_TYPE`: `BLOCK` for a block, `DEPARTMENT` for a bo'lim. Set by the server. |
| `headPositionId` | int64, nullable | Legacy, no longer set. |
| `staffCount` | int, nullable | Legacy, no longer set. |
| `actualCount` | int | The unit's **member count**: current employments (start ≤ today ≤ end or open-ended) of `ACTIVE` employees in this unit only. A block's count does not include its bo'lims. Note: this counts employment rows, not distinct people. |
| `sortOrder` | int | |
| `validFrom`, `validTo` | string (date), nullable | Legacy, informational. |
| `active` | bool | |
| `depth` | int | `0` for a block, `1` for a bo'lim. |

#### Employee object (list item)

```json
{
  "id": 42,
  "fullName": "Karimov Aziz Botirovich",
  "login": "12345678901234",
  "email": null,
  "phone": "+998901234567",
  "pinfl": "12345678901234",
  "locale": "uz",
  "status": "ACTIVE",
  "hasPassword": false,
  "unitId": 12,
  "unitName": "Moliya bo'limi",
  "blockId": 3,
  "blockName": "Raisning birinchi o'rinbosari",
  "role": "EXECUTOR"
}
```

| field | type | notes |
|---|---|---|
| `id` | int64 | |
| `fullName` | string | |
| `login` | string | Hidden in the interface. For everyone except an administrator it equals the PINFL and follows it when the PINFL changes. An administrator keeps their own login for the local sign-in form. |
| `email` | string, nullable | Legacy. Not set through this API. |
| `phone` | string, nullable | `+998XXXXXXXXX`. Older records may hold other formats. |
| `pinfl` | string, nullable | 14 digits. `null` only for people created before the change who have not been given one yet; they cannot sign in through urban.uz. |
| `locale` | string | `uz` \| `uz-Cyrl` \| `ru`. Default `uz`; the person changes it with `PATCH /me`. |
| `status` | string | `ACTIVE` \| `LEFT` |
| `hasPassword` | bool | `true` if the person has a local password. Only administrators can be given one. |
| `unitId` | int64, nullable | The unit of the **current primary** employment (start ≤ today ≤ end or open-ended). `null` if there is none. |
| `unitName` | string, nullable | The unit name in the request language, falling back to `uz`. |
| `blockId` | int64, nullable | The block of `unitId`: the unit itself for a block, its parent for a bo'lim. |
| `blockName` | string, nullable | The block name in the request language, falling back to `uz`. |
| `role` | string, nullable | The user role: `ADMIN` \| `CONTROLLER` \| `DEPUTY` \| `EXECUTOR`. Derived from the role rows valid today with precedence `ADMIN` > `CONTROLLER` > `DEPUTY` > `EXECUTOR`. `null` for a person with no valid role row. |

#### Employee detail object

This is the Employee object with three read-only arrays added. The employee fields are inlined at the top level, not nested.

```json
{
  "id": 42,
  "fullName": "Karimov Aziz Botirovich",
  "login": "12345678901234",
  "email": null,
  "phone": "+998901234567",
  "pinfl": "12345678901234",
  "locale": "uz",
  "status": "ACTIVE",
  "hasPassword": false,
  "unitId": 12,
  "unitName": "Moliya bo'limi",
  "blockId": 3,
  "blockName": "Raisning birinchi o'rinbosari",
  "role": "DEPUTY",
  "employments": [
    { "id": 78, "unitId": 12, "unitName": "Moliya bo'limi", "startDate": "2026-12-07", "endDate": null, "isPrimary": true },
    { "id": 77, "unitId": 9, "unitName": "Kadrlar bo'limi", "startDate": "2026-03-01", "endDate": "2026-12-06", "isPrimary": true }
  ],
  "roles": [
    { "id": 301, "role": "EXECUTOR", "scopeUnitId": null, "scopeName": null, "validFrom": null, "validTo": null },
    { "id": 302, "role": "HEAD", "scopeUnitId": 12, "scopeName": "Moliya bo'limi", "validFrom": null, "validTo": null }
  ],
  "identities": [
    { "id": 9, "providerId": 2, "providerCode": "keycloak", "externalSubject": "a1b2c3" }
  ]
}
```

`employments[]`: the workplace history ("Ish joyi tarixi"), past, current and future. Open ones are listed first, then by `startDate` descending, then by `id` descending.

| field | type | notes |
|---|---|---|
| `id` | int64 | The employment id. |
| `unitId`, `unitName` | int64, string | |
| `startDate` | string (date) | |
| `endDate` | string (date), nullable | `null` means open. Inclusive. |
| `isPrimary` | bool | |

`roles[]`: the stored system-role rows behind `role` (see [1.8 Roles](#18-roles)), ordered by `role` then `id`. Read-only.

| field | type | notes |
|---|---|---|
| `id` | int64 | The assignment id. |
| `role` | string | `GIVER` \| `EXECUTOR` \| `HEAD` \| `ADMIN` |
| `scopeUnitId` | int64, nullable | `null` means the whole organisation. A `DEPUTY`'s `HEAD` row is scoped to their own unit. |
| `scopeName` | string, nullable | The scope unit name in the request language. |
| `validFrom`, `validTo` | string (date), nullable | Rows written by this API have neither. |

`identities[]`: linked SSO accounts, ordered by `id`. An SSO provider with `auto_link` creates them at first sign-in. urban.uz sign-in matches by PINFL and needs none.

| field | type | notes |
|---|---|---|
| `id` | int64 | Used by `DELETE /identities/{id}`. |
| `providerId` | int64 | |
| `providerCode` | string | `auth_provider.code` |
| `externalSubject` | string | The account id at the provider. |

The arrays are `[]` when empty, never `null`.

### Organisation

#### `GET /api/v1/organizations`
Lists every organisation row, active and inactive. Kept for older clients: the structure is one organisation, and the former subordinate organisations remain only as inactive rows. Organisations can no longer be created or changed through the API.
- **Who:** Read access (`GIVER`, `HEAD` or `ADMIN`).
- **Path / query parameters:** none.
- **Request body:** none.
- **Response:** an array of [Organization objects](#organization-object). The one organisation comes first (`parentId` nulls first), then the rest ordered by `parentId` and `id`. On a fresh installation with no units yet, `[]`.
  ```json
  [ { "id": 1, "code": "MAIN", "name": { "uz": "Qo'mita" }, "label": "Qo'mita", "shortLabel": "", "typeId": 13,
      "parentId": null, "curatorUnitId": null, "inStaff": true, "active": true } ]
  ```
- **Errors:** only the common errors.
- **Side effects:** none.

### Units

#### `GET /api/v1/org-units`
Lists the units of the tree as a flat list. The client builds the tree from `parentId`.
- **Who:** Read access.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `all` | `"true"` (query) | no | Include inactive units. Applies to administrators only and is ignored for others. |
  | `organizationId` | — | — | No longer needed and ignored. |
- **Request body:** none.
- **Response:** an array of [Unit objects](#unit-object), blocks first, then bo'lims, each ordered by `sortOrder`, then `id`. Only units of the one organisation are listed. `[]` on a fresh installation.
  ```json
  [ { "id": 3, "organizationId": 1, "parentId": null, "name": { "uz": "Rahbariyat" }, "label": "Rahbariyat", "typeId": 20,
      "headPositionId": null, "staffCount": null, "actualCount": 2, "sortOrder": 0, "validFrom": null, "validTo": null,
      "active": true, "depth": 0 } ]
  ```
- **Errors:** only the common errors.
- **Side effects:** none.

#### `POST /api/v1/org-units`
Creates a bo'lim of a block (the usual case), or a block with `"block": true`. How-to: [creating-sections.md](creating-sections.md).
- **Who:** Admin.
- **Path / query parameters:** none.
- **Request body:**
  ```json
  { "parentId": 7, "name": { "uz": "Moliya bo'limi", "uz-Cyrl": "Молия бўлими", "ru": "Финансовый отдел" } }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `parentId` | int64 | **yes for a bo'lim** | The block (rais o'rinbosari) the bo'lim is under: an active block (`depth` 0 in `GET /org-units`). A bo'lim cannot be a parent. Left out without `"block": true` → 400. |
  | `block` | bool | no | `true` creates a **block**; then `parentId` must not be sent. Default `false`. |
  | `name` | i18n.Text | yes | **All three** of `uz`, `uz-Cyrl`, `ru`, none blank (blocks too). |
  | `sortOrder` | int | no | Left out: last among the block's bo'lims (or last among blocks). |
  | `active` | — | — | Ignored here. A new unit is always active. |

  `organizationId`, `typeId`, `headPositionId`, `staffCount`, `validFrom` and `validTo` are no longer accepted; they are ignored like any unknown field. The server sets the type to the `UNIT_TYPE` value `BLOCK` or `DEPARTMENT` by level.
- **Response:** the created [Unit object](#unit-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"parentId is required: the block (rais o'rinbosari) the bo'lim is under; a block is created with \"block\": true"` |
  | 400 | `ERR-VALIDATION` | `"a block has no parentId"` (`block: true` with `parentId`) |
  | 400 | `ERR-VALIDATION` | `"name: uz, uz-Cyrl and ru are all required (ru is missing)"`, or other i18n.Text errors |
  | 400 | `ERR-VALIDATION` | `"parentId must be an active block: a bo'lim cannot contain another bo'lim"`. The parent is unknown, inactive, or itself a bo'lim. |
- **Side effects:** on a fresh installation, first creates the organisation (and the `ORG_TYPE` value `MAIN` if missing). Inserts the unit and its closure rows. Audit `object_type = "org_unit"`, `details = {"op": "created"}`. Runs under the structure lock.

#### `PATCH /api/v1/org-units/{id}`
Changes a unit's name, order or active flag. Fields that are omitted or `null` are left unchanged. To move a bo'lim to another block, use `/move`.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The unit id. |
- **Request body:**
  ```json
  { "name": { "uz": "Moliya va hisob bo'limi", "uz-Cyrl": "Молия ва ҳисоб бўлими", "ru": "Отдел финансов и учёта" }, "sortOrder": 20, "active": false }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `parentId` | — | — | **Must not be sent.** A non-null value gives a 400. |
  | `name` | i18n.Text | no | Replaces the whole object. All three of `uz`, `uz-Cyrl`, `ru` are required, as on create. |
  | `sortOrder` | int | no | |
  | `active` | bool | no | `false` is refused while the unit has members or active bo'lims. `true` is refused for a bo'lim whose block is inactive. |
- **Response:** the updated [Unit object](#unit-object).
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"parentId cannot be changed here; use move"` |
  | 400 | `ERR-VALIDATION` | i18n.Text errors for `name` |
  | 409 | `MSG-14` | `active: false` was sent while the unit has employments that are not yet ended (open, or ending today or later, including future-dated ones) for `ACTIVE` employees, or, for a block, has active bo'lims. Move the members first. |
  | 400 | `ERR-VALIDATION` | `"move the bo'lim to an active block first"`: `active: true` for a bo'lim under an inactive block |
  | 404 | `ERR-NOT-FOUND` | No unit has this id. Checked after the checks above. |
- **Side effects:** audit `object_type = "org_unit"`, `details = {"op": "updated"}`. Runs under the structure lock.

#### `POST /api/v1/org-units/{id}/move`
Moves a bo'lim to another block. Blocks cannot be moved: putting one under a block would make a third level. Role scopes follow at once, because they are evaluated through the closure table.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The bo'lim to move. |
- **Request body:**
  ```json
  { "parentId": 4 }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `parentId` | int64 | yes | The new block. It must be an active block of the organisation. |
- **Response:** the moved [Unit object](#unit-object), with the new `parentId`.
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 404 | `ERR-NOT-FOUND` | No unit has this id. |
  | 400 | `ERR-VALIDATION` | `"a block cannot be moved; only a bo'lim moves to another block"` |
  | 400 | `ERR-VALIDATION` | `"parentId must be an active block"`: `parentId` is missing, `null`, unknown, inactive, or a bo'lim |
- **Side effects:** updates `parent_id` and rebuilds the closure rows. Audit `object_type = "org_unit"`, `details = {"op": "moved", "from": <old block id>, "to": <new block id>}`. Runs under the structure lock. Note: an inactive bo'lim can be moved, and moving a bo'lim to the block it is already in is accepted.

#### `GET /api/v1/org-units/{id}/employees`
Lists the active people who currently work in a unit, optionally including its bo'lims. Used for the members list on the Structure page and to pick task executors.
- **Who:** Read access.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The unit id. |
  | `recursive` | `"true"` (query) | no | Also include everyone in the units below this one (for a block, its bo'lims). |
  | `executors` | `"true"` (query) | no | Only people who can be given tasks: those holding a valid `EXECUTOR` row, i.e. user role `EXECUTOR` or `DEPUTY`. `CONTROLLER` and `ADMIN` people are left out. The executor pickers send it. |
- **Request body:** none.
- **Response:** an array of [Employee objects](#employee-object-list-item), ordered by `fullName` then `id`. Only employees with `status = ACTIVE` are included, and only if they have a **current** employment, primary or not, in the unit (or subtree). An unknown unit gives `[]`, not 404. Note: `unitId`, `unitName`, `blockId` and `blockName` show the person's *primary* workplace, which may be a different unit from the one queried.
  ```json
  [ { "id": 42, "fullName": "Karimov Aziz Botirovich", "login": "12345678901234", "email": null, "phone": "+998901234567",
      "pinfl": "12345678901234", "locale": "uz", "status": "ACTIVE", "hasPassword": false, "unitId": 12,
      "unitName": "Moliya bo'limi", "blockId": 3, "blockName": "Raisning birinchi o'rinbosari", "role": "EXECUTOR" } ]
  ```
- **Errors:** only the common errors.
- **Side effects:** none.

### Employees

#### `GET /api/v1/employees`
Returns a paged, searchable list of employees. **Only `ACTIVE` people are listed:** someone who was dismissed (`LEFT`) is in no list. Their record stays only so that old tasks and history keep their name, and `GET /employees/{id}` still opens it from there.
- **Who:** Read access.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `q` | string (query) | no | A search text split on whitespace. Only the **first 5 words** are used, and **every** word must match. A word matches, case-insensitively and as a substring in any alphabet, if it appears in `fullName`, `login`, `phone`, or the name (in any language) of the unit of a **current** employment or of its block. A word also matches if it equals `pinfl` exactly. `%` and `_` are treated literally. |
  | `unitId` | int64 (query) | no | Only people with a current employment, primary or not, in this unit **or any unit below it** (for a block, its bo'lims too). A malformed value or `0` is ignored. |
  | `status` | string (query) | no | Empty or `ACTIVE`; both give the same list. `LEFT` is refused (400). |
  | `role` | string (query) | no | `ADMIN`, `CONTROLLER`, `DEPUTY` or `EXECUTOR`: only people whose user role is this one. If empty, any role or none. |
  | `executors` | `"true"` (query) | no | Only people who can be given tasks (a valid `EXECUTOR` row: user role `EXECUTOR` or `DEPUTY`). Use it for an executor picker. |
  | `page` | int (query) | no | 0-based. Default `0`, and negative values are treated as `0`. |
  | `size` | int (query) | no | Default `20`. Values ≤ 0 become `20` and values > 200 become `200`. |
- **Request body:** none.
- **Response:** an array of [Employee objects](#employee-object-list-item), ordered by `fullName` then `id`. The envelope also has `paging: {"page", "size", "total"}` and `totalCount` = `total`.
  ```json
  [ { "id": 42, "fullName": "Karimov Aziz Botirovich", "login": "12345678901234", "email": null, "phone": "+998901234567",
      "pinfl": "12345678901234", "locale": "uz", "status": "ACTIVE", "hasPassword": false, "unitId": 12,
      "unitName": "Moliya bo'limi", "blockId": 3, "blockName": "Raisning birinchi o'rinbosari", "role": "EXECUTOR" } ]
  ```
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"status must be ACTIVE; people who left are not listed"` (any other `status`, `LEFT` included) |
  | 400 | `ERR-VALIDATION` | `"role must be ADMIN, CONTROLLER, DEPUTY or EXECUTOR"` |
- **Side effects:** none.

#### `POST /api/v1/employees`
Adds a person with their unit and role in one step: the employee row, a primary workplace in the unit from today, and the role rows. The person signs in through urban.uz, which finds them by PINFL.
- **Who:** Admin.
- **Path / query parameters:** none.
- **Request body:**
  ```json
  { "fullName": "Karimov Aziz Botirovich", "phone": "+998 90 123-45-67", "pinfl": "12345678901234", "userRoles": ["CONTROLLER", "EXECUTOR"], "unitId": 12 }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `fullName` | string | yes² | Trimmed. Must be 1–200 characters. |
  | `phone` | string | no | Optional: left out, `null` or blank (`""`, spaces) → no phone. Otherwise spaces (including non-breaking ones), `-`, `(` and `)` are removed, then a leading `+`. What is left must be `998` and 9 digits, or 9 digits alone, which get `998` in front. Stored as `+998XXXXXXXXX`. Need not be unique. |
  | `pinfl` | string | yes | Trimmed. Exactly 14 digits. Must be unique. It also becomes the person's (hidden) `login`. |
  | `userRoles` | string[] | yes¹ | One or more of `ADMIN` \| `CONTROLLER` \| `DEPUTY` \| `EXECUTOR`, case-sensitive. The person holds them together. Repeats are removed, and `EXECUTOR` next to `DEPUTY` is dropped (a deputy executes anyway). `[]` gives `ERR-VALIDATION` `"userRoles must have at least one role"`. |
  | `role` | string | yes¹ | The old single role. It means `userRoles: [role]` and is ignored when `userRoles` is sent. |

  ² **With the population register on** (`REESTR_USERNAME` / `REESTR_PASSWORD`, see [pinfl-lookup.md](pinfl-lookup.md)) `fullName` is not required and is ignored: the name is read from the register for `pinfl` (as `GET /employees/lookup` returns it) and saved. The register having nobody with the PINFL → 404 `PINFL-NOT-FOUND`; the register not answering → 502 `PINFL-LOOKUP-FAILED`; nobody is added in either case. With the register off, `fullName` is required and saved as sent.

  ¹ One of `userRoles` and `role` is required, **except when the urban.uz sign-in is on**. Then roles come only from the person's `EDO_*` roles in urban.uz, copied at sign-in: both fields are ignored here and in `PATCH`, and the new person has no roles until their first sign-in (`docs/user-creation.md`).
  | `unitId` | int64 | yes | An active unit, block or bo'lim. |

  `login`, `email`, `locale` and `password` are no longer accepted; they are ignored like any unknown field. The locale starts as `uz`, and there is no password. To let an administrator use the local sign-in form, set one with `POST /employees/{id}/password`.
- **Response:** the [Employee detail object](#employee-detail-object) of the new employee.
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"fullName, pinfl, role and unitId are required"` (`"fullName, pinfl and unitId are required"` with the urban.uz sign-in on): a field is missing or `null`. `fullName` is not required with the population register on |
  | 400 | `ERR-VALIDATION` | `"fullName: 1–200 characters"` |
  | 400 | `ERR-VALIDATION` | `"phone must be +998 and 9 digits"` |
  | 400 | `ERR-VALIDATION` | `"pinfl is required"` (blank) or `"pinfl must be 14 digits"` |
  | 400 | `ERR-VALIDATION` | `"role must be ADMIN, CONTROLLER, DEPUTY or EXECUTOR"` |
  | 400 | `ERR-VALIDATION` | `"unitId: no such active unit"` |
  | 400 | `ERR-VALIDATION` | `"pinfl is already used by another employee"` |
  | 400 | `MSG-17` | The PINFL is free but already used as another person's login (an administrator's own login). |
- **Side effects:** in one transaction under the structure lock:
  - inserts the `employee` with `login = pinfl`;
  - inserts a primary employment in `unitId` from today, with position `XODIM`;
  - inserts the role rows for `role` (see [1.8 Roles](#18-roles)); for a `DEPUTY`, the `HEAD` row is scoped to `unitId`.

  Audit `object_type = "employee"`, `details = {"op": "created", "role": "<role>", "unitId": <id>}`.

#### `GET /api/v1/employees/lookup`
Looks a person up in the state population register by PINFL, so the staff form can fill in the name. The same register urban-dashboard-api reads for `/api/exchange/fiz-own`; EDO asks it directly (config `reestr`, `REESTR_USERNAME` / `REESTR_PASSWORD`), not through urban-dashboard-api.
- **Who:** Admin.
- **Query parameters:** `pinfl` (string, required) — exactly 14 digits.
- **Response:**
  ```json
  {
    "pinfl": "31207850120012",
    "fullName": "ABDURAXIMOV MUXAMMADYUSUF MAXAMMATJON O'G'LI",
    "fullNameRu": "АБДУРАХИМОВ МУХАММАДЮСУФ МАХАММАТЖОН УГЛИ",
    "lastName": "ABDURAXIMOV",
    "firstName": "MUXAMMADYUSUF",
    "middleName": "MAXAMMATJON O'G'LI",
    "birthDate": "1985-07-12",
    "employee": null
  }
  ```

  | field | meaning |
  |---|---|
  | `fullName` | last, first and middle name in the register's Uzbek (Latin) spelling, as the register writes it (often upper case) |
  | `fullNameRu` | the same in the Russian spelling; empty when the register has none |
  | `lastName`, `firstName`, `middleName` | the Uzbek parts |
  | `birthDate` | as the register gives it |
  | `employee` | `{id, fullName}` of the **active** employee who already has this PINFL, else `null`. Adding a second one fails with `"pinfl is already used by another employee"` |

  Nothing else from the register (passport, address, contacts, TIN) is returned, logged or stored.
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | `"pinfl must be 14 digits"` |
  | 404 | `PINFL-NOT-FOUND` | the register has nobody with this PINFL |
  | 502 | `PINFL-LOOKUP-FAILED` | the register did not answer, refused EDO's login, or answered something unreadable |
  | 503 | `PINFL-LOOKUP-OFF` | the register's account is not configured on this installation; the name is typed by hand |
- **Side effects:** audit `action = "PINFL_LOOKUP"`, `object_type = "pinfl"`, `object_id` = the PINFL masked (`3120******0012`), `details = {"found": true|false}` — for every lookup that reached the register. The register's login token is kept in memory and reused; a refused token is replaced by a new login once.

#### `GET /api/v1/employees/{id}`
Returns one employee with their workplace history, role rows and linked SSO accounts.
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
Changes any of the five fields of the add form. Fields that are omitted or `null` are left unchanged. A new `unitId` is a transfer from today; a new `role` replaces the old one.
- **Who:** Admin.
- **Path / query parameters:**

  | name | type | required | meaning |
  |---|---|---|---|
  | `id` | int64 (path) | yes | The employee id. |
- **Request body:**
  ```json
  { "fullName": "Karimov Aziz", "phone": "901112233", "role": "DEPUTY", "unitId": 3 }
  ```

  | field | type | required | rules |
  |---|---|---|---|
  | `fullName` | string | no | As on create. **Ignored with the population register on**: the name cannot be typed by hand. |
  | `phone` | string | no | As on create. `""` clears it (no phone); left out or `null` keeps it. |
  | `pinfl` | string | no | As on create. `""` is refused: a PINFL cannot be cleared. With the population register on, the name is read again for the PINFL sent and replaces the old one (404 `PINFL-NOT-FOUND` / 502 `PINFL-LOOKUP-FAILED` change nothing). |
  | `role` | string | no | As on create. |
  | `unitId` | int64 | no | As on create. |

  Other fields (`login`, `email`, `locale`, `password`) are ignored.
- **Response:** the updated [Employee detail object](#employee-detail-object).
- **Behaviour:**
  - **`pinfl`**: the `login` follows the new PINFL, unless the person is (or becomes, in the same request) an `ADMIN`, whose login stays fixed for the local sign-in form.
  - **`unitId`** different from the unit of the open primary workplace: a transfer. The open primary workplace is closed yesterday and a new one opens today with position `XODIM`. A workplace that starts today or later is moved to the new unit instead. For a `DEPUTY`, the `HEAD` scope moves to the new unit.
  - **`role`** different from the current one: all the person's role rows are deleted and the rows for the new role are written. When the new role is `CONTROLLER` or `ADMIN`, the open tasks where the person is a current executor are flagged `needs_reassign` and each task giver gets `NTF-13`, as on dismissal. When the new role is not `ADMIN`, the login is set to the PINFL.
  - The same value as the current one is not a change.
- **Errors:**

  | HTTP | code | When |
  |---|---|---|
  | 400 | `ERR-VALIDATION` | A field rule error, with the same messages as on create |
  | 404 | `ERR-NOT-FOUND` | No employee has this id. Checked after the field rules. |
  | 409 | `ERR-CONFLICT` | `"the employee has left"`: `role` or `unitId` changes for a `LEFT` person. Their name, phone and PINFL can still be edited. |
  | 409 | `ERR-CONFLICT` | `"the role comes from urban.uz and is changed there"`: `role` changes for a person with `roleSource = "URBAN"` |
  | 400 | `ERR-VALIDATION` | `"pinfl is already used by another employee"` |
  | 400 | `MSG-17` | The new login (the PINFL) is already another person's login. |
  | 400 | `ERR-VALIDATION` | `"unitId: no such active unit"` |
  | 400 | `ERR-VALIDATION` | `"unitId is required"`: the new role is `DEPUTY` and the person has no open primary workplace and no `unitId` was sent |
  | 409 | `MSG-18` | An `ADMIN` would become something else, and no other `ACTIVE` employee holds a valid `ADMIN` role. |
- **Side effects:** all in one transaction under the structure lock. Audit `object_type = "employee"`, `details = {"op": "updated", ...}` with only the changed keys: `"role": "<new role>"`, `"unitId": <new unit>`, and `"fullName"`, `"phone"`, `"pinfl"` as `true` when sent. The audit entry is written even when nothing changed.

#### `POST /api/v1/employees/{id}/password`
Sets a new local password for an administrator, clears any sign-in lock, and ends all of the person's sessions. Only administrators sign in with a password.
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
  | 409 | `ERR-CONFLICT` | `"only administrators have a password"`: the person's user role is not `ADMIN`. |
- **Side effects:** all in one transaction:
  - `password_hash` is replaced.
  - `failed_logins` is set to `0` and `locked_until` to `null`.
  - **Every open session of the employee is revoked** (`revoked_at = now()`, and the stored provider token is cleared).

  Audit `object_type = "employee"`, `details = {"op": "password set"}`. Note: if administrators set their own password, their current session is revoked as well. Note: there is no status check, so the password of a `LEFT` administrator can be set, but that person still cannot sign in.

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
  - `status` is set to `LEFT`; from now on the person is in no list of people (`GET /employees`, unit members, executor pickers; the dashboard overview and svod no longer list them with zero tasks). Tasks they already worked on keep their name, so the dashboard and svod still count those under them.
  - What is unique to the person is given up, so the same person can be added again later as a new employee with the same PINFL: `login` becomes `~left-<id>`, `pinfl`, `email` and the password are cleared, and every linked sign-in account (`employee_identity`) is deleted. Migration `00015` does the same for people who left before.
  - Every open employment is closed with `endDate = max(today, startDate)`.
  - Every open session is revoked (`revoked_at = now()`, provider token cleared).
  - All of the person's notification channels are disabled (`employee_channel.enabled = false`).
  - Every open task (`completed_at` null, not already flagged) where the person is a current executor (not removed, status not `RELEASED`) is flagged `needs_reassign = true`. For each such task, an `NTF-13` notification is created for the task giver, with payload `{"number": <task number>, "employee": "<full name>"}`.

  Audit `object_type = "employee"`, `details = {"op": "dismissed", "tasksToReassign": <n>}`. Note: role assignments are **not** removed (they only show on the person's own card).

### Linked sign-in accounts (SSO identities)

These two routes stay in the API but are no longer used by the interface. Linked accounts are created at sign-in by a provider with `auto_link`; urban.uz matches by PINFL and needs no link.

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

The starting structure is loaded once from a workbook. The workbook can contain organisation and unit types, positions, organisations and the unit tree. The load is allowed only while **no organisation exists**. Because the first `POST /org-units` creates the organisation, this means: only on a fresh installation before any unit exists. After that, the structure is changed through the endpoints above. The interface no longer offers the import; a fresh installation normally creates its blocks and bo'lims on the Structure page. The whole file is checked first, and every problem is reported with its sheet, row and column. Nothing is written unless the file has no problems, and then everything is written in one transaction.

> **Note:** the workbook format has not been changed for the two-level model. The import still accepts subordinate organisations with curator units, unit trees deeper than two levels, head positions and staff counts, and it does not create employees or roles. A structure loaded this way may not follow the blok → bo'lim rule, and the units of its subordinate organisations are not listed by `GET /org-units`.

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
| `MAIN_WITH_CO` | 1-tur | exactly one `MAIN` executor and at least one `CO` (co-executor). When the main executor sends the result, the task is "closed by main" (`closedByMain: true`) and co-executors can no longer write. The giver takes the task off control as a whole (`POST /tasks/{id}/release`, at any time). |
| `EQUAL` | 2-tur | every executor has role `EQUAL`; each sends a result and is released separately, or the giver takes the whole task off control (`POST /tasks/{id}/release`). |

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
- `GIVER` role without a scope unit — all tasks (a `HEAD` role always has a scope unit: there is no organisation-wide head, «Rais»);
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

**Notifications** are rows in `notification` (`recipient_id`, `type`, `task_id`, `payload` JSON). Every task-action payload contains `"number"` (the task number) plus the extra keys listed per endpoint. Types used here: `NTF-01` new task, `NTF-02` next instance of a series, `NTF-03` result sent, `NTF-04` result returned, `NTF-05` released, `NTF-06` task completed, `NTF-07` deadline changed, `NTF-12` reassigned, `NTF-14` reopened, `NTF-15` stop of series requested, `NTF-16` series decision, `NTF-18` task edited.

**History** lines are rows in `task_history` (`action`, `actor`, `executor`, `old`, `new`, `comment`). Actions written by these endpoints: `SENT`, `RESULT_SUBMITTED`, `ENTRY_ADDED`, `ENTRY_WITHDRAWN`, `FILE_WITHDRAWN`, `RELEASED`, `RETURNED`, `EXECUTOR_REPLACED`, `EXECUTOR_ADDED`, `MAIN_CHANGED`, `DUE_DATE_CHANGED`, `NUMBER_CHANGED`, `TASK_EDITED`, `REOPENED`, `COMPLETED`, `SERIES_STOPPED`, `SERIES_STOP_REJECTED`. The background job also writes `OVERDUE` lines (actor = system).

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
| `responsible` | bool | `true`: `unitId` and `executorId` count only `MAIN`/`EQUAL` executors (co-executors excluded). The dashboard and svod never count co-executors, so their links to the list should pass it |
| `priority` | string | `HIGH`, `MEDIUM`, `LOW`, or `NONE` (tasks without a priority); case-insensitive; anything else → 400 "priority must be HIGH, MEDIUM, LOW or NONE" |
| `mine` | bool | `true`: only tasks where the caller is an active executor (any role, incl. `CO`) |
| `needsReassign` | bool | `true`: only tasks flagged "needs reassignment" (an unreleased executor has left) |
| `awaitingReview` | bool | `true`: only open tasks with at least one active executor in `RESULT_SUBMITTED` |
| `from` | date | deadline on or after (`dueDate >= from`) |
| `to` | date | deadline on or before |
| `sentFrom` | date | sent on or after this day (in the `app.timezone` setting, default `Asia/Tashkent`) |
| `sentTo` | date | sent on or before this day (same time zone) |
| `q` | string | the number: case-insensitive substring (`%`, `_`, `\` literal). The text and the basis document number: **whole words and word beginnings**, every word of `q` must match (AND), case-insensitive, Uzbek Cyrillic and Latin interchangeable, apostrophes ignored, letters and digits separate words (`№45-B` is found by `45`); not the middle of a word; `[[img:…]]` markers are not searchable. A task matches when the number matches **or** all words do (docs/data-encryption.md, D17) |
| `sort` | string | `dueDate` (default; nulls last, then id desc), `-dueDate`, `sentAt`, `-sentAt`, `number`; anything else → 400 |
| `cf.<code>` | string | custom-field filter, e.g. `cf.priority=HIGH`. The field must be marked filterable (inactive fields included). `MULTI_SELECT`: the stored list contains the value; other types: text equality with the stored value (`BOOLEAN` → `true`/`false`). Only the first value of a repeated parameter is used |

Integer ids that are missing or malformed are ignored (treated as no filter). Booleans are on only for the literal `true`.

- **Request body:** none.
- **Response:** `data` is an array; the envelope carries `paging` and `totalCount`.

```json
[
  {
    "id": 1042,
    "number": "RT-142",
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
    "priority": "HIGH",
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
| `priority` | `HIGH`, `MEDIUM`, `LOW` or `null` (not set) |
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
  "number": "RT-142",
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
  "priority": "HIGH",
  "dueDate": "2026-12-10",
  "status": "IN_PROGRESS",
  "daysLeft": 3,
  "deadlineGroup": "NEAR",
  "completedAt": null,
  "completedLate": false,
  "needsReassign": false,
  "closedByMain": false,
  "seriesId": null,
  "series": null,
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
  "fullAccess": false,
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
| `priority` | `HIGH`, `MEDIUM`, `LOW` or `null` (not set) |
| `seriesId` | nullable; set for instances of a recurring task |
| `series` | nullable; for an instance of a recurring task, the rule it follows: `{id, seq, status, intervalDays, weekday, monthDay, startDate, endDate}`. `seq` is this instance's place in the series (from 1), `status` is `ACTIVE` or `STOPPED`; only the field for its `recurrence` is set (`intervalDays` for `EVERY_N_DAYS`, `weekday` 1 = Monday for `WEEKLY`, `monthDay` for `MONTHLY`, none for `DAILY`); `endDate` is null when the series has no end. Example: `{"id": 2, "seq": 1, "status": "ACTIVE", "intervalDays": 2, "weekday": null, "monthDay": null, "startDate": "2026-12-08", "endDate": "2026-12-26"}` |
| `version` | incremented by every action |
| `executors` | all executor rows including removed ones; order: active first, then `MAIN`, `EQUAL`, `CO`, then row id. Visible to everyone who sees the task |
| `executors[].id` | the **executor row id** — this is the `{executorId}` used in executor action paths (not the employee id) |
| `executors[].unitName` | unit at release (closed task) or current unit; nullable |
| `executors[].status` | `null` for `CO`; `REMOVED` for a replaced/removed main/equal executor |
| `executors[].stopRequested` | the executor's latest result asks to stop the series and the giver has not decided yet |
| `executors[].actions` | what the caller may do on this executor now; empty unless `canManage` or `fullAccess`. Values: `release`, `return`, `replace`, `seriesDecision`, `makeMain`; with `fullAccess` also `submitResult`, `addEntry` (on that executor's behalf; not on the caller's own row, which the card's `actions` cover) |
| `my` | the caller's own active executor place `{executorId, role, status}`, or `null` |
| `canManage` | caller has the `GIVER` role |
| `fullAccess` | caller has all four roles (`GIVER`, `EXECUTOR`, `HEAD`, `ADMIN`): sees every task and may act for any executor; see [full access](#full-access-all-four-roles) |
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
      "number": "RT-142",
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

`RELEASE` entries (the giver's note when taking the task off control) are returned to everyone who may see the task.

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
| `kind` | `RESULT`, `ADDITION`, `CO_COMMENT`, `RETURN`, `SERIES_DECISION`, `RELEASE` (the giver's note on taking the task off control; `executorId` null) |
| `executorId` | executor row whose work the entry belongs to; nullable |
| `executor` | that executor's name; nullable |
| `author` | `{id, name}` of the writer (the giver for `RETURN` / `SERIES_DECISION` / `RELEASE`) |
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
  "priority": "HIGH",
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
| `executors` | array | yes | at least one (MSG-01); `employeeId` > 0, no duplicates; every employee `ACTIVE` (MSG-06) and able to execute, i.e. holding a valid `EXECUTOR` role (user role `EXECUTOR` or `DEPUTY`; a `CONTROLLER` or `ADMIN` is refused); count ≤ `task.max_executors` (default 50) |
| `executors[].employeeId` | int64 | yes | employee id |
| `executors[].role` | string | yes | `MAIN_WITH_CO`: exactly one `MAIN`, at least one `CO`, no other role (MSG-02). `EQUAL`: every role `EQUAL` |
| `recurrence` | string | yes | `ONCE`, `DAILY`, `EVERY_N_DAYS`, `WEEKLY`, `MONTHLY`, `PERMANENT` |
| `priority` | string/null | no | `HIGH`, `MEDIUM` or `LOW` (case-insensitive, stored upper-case); absent, `null` or `""` = no priority. A recurring task keeps it on every instance |
| `dueDate` | date/null | `ONCE`: yes | `PERMANENT`: must be absent. Periodic: optional — when omitted it is computed from `startDate` and the rule (DAILY: the start day; EVERY_N_DAYS: start + N − 1 days; WEEKLY: first matching weekday from start; MONTHLY: the chosen day this month, or next month if already past; short months use their last day). `ONCE`: may be before today — the task is then `OVERDUE` from the start. Periodic: not before `startDate` (which is not in the past) |
| `startDate` | date/null | no | periodic only; default today; not in the past |
| `intervalDays` | int/null | `EVERY_N_DAYS`: yes | 1–3650; only for `EVERY_N_DAYS` |
| `weekday` | int/null | `WEEKLY`: yes unless `dueDate` given | 1 (Monday) – 7 (Sunday); default: weekday of `dueDate`; `dueDate` must fall on it; only for `WEEKLY` |
| `monthDay` | int/null | `MONTHLY`: yes unless `dueDate` given | 1–31; default: day of `dueDate`; `dueDate` must be that day (or the month's last day when shorter); only for `MONTHLY` |
| `endDate` | date/null | no | periodic only; no instance after it; not before `dueDate` / the first deadline |
| `number` | string/null | no | manual number replacing the automatic one (BR-007): trimmed; `""` → automatic; must match `^[A-Za-z0-9][A-Za-z0-9 _./-]{0,49}$`; may repeat another task's number (tasks are numbered after their source document, e.g. `RT-087`) |
| `fileIds` | int64[] | no | files uploaded beforehand via `/files` by the caller, not withdrawn, not attached to a task/entry/series, and either unattached to a draft or attached to the draft being sent. Non-positive ids and duplicates are dropped |

Automatic number: the document type's own template, else the `task.number_template` setting, else `{DOC}-{N}`: `RT-1`, `RT-2`, … one counter per document type that starts at 1 and never restarts (no year). `number` may be given to keep a task's own number (for example an old task entered with the number it already has, or the number of its source document); it may repeat another task's number. Automatic numbering never issues a number that is already taken, however many old numbers were entered: it steps over them (with `RT-1`…`RT-57` entered by hand, the next automatic number is `RT-58`).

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
| 400 | `ERR-VALIDATION` | "priority must be HIGH, MEDIUM or LOW" |
| 400 | `ERR-VALIDATION` | "weekday is required" / "weekday must be from 1 (Monday) to 7 (Sunday)" / "dueDate does not fall on weekday `<n>`" |
| 400 | `ERR-VALIDATION` | "monthDay is required" / "monthDay must be from 1 to 31" / "dueDate does not fall on monthDay `<n>`" |
| 400 | `ERR-VALIDATION` | "endDate is before dueDate" |
| 400 | `ERR-VALIDATION` | "number: up to 50 letters, digits, space and - _ . /" |
| 400 | `ERR-VALIDATION` | custom fields: "`<code>`: a value is required", "`<code>`: no such field", "`<code>`: must be text / must be a number / must be a date like 2026-12-31 / must be true or false / must be one of the field's active options / must be a list of option codes / every item must be one of the field's active options / longer than N characters" |
| 400 | `ERR-VALIDATION` | "document type, task type and form must be active values of their lists" |
| 400 | `ERR-VALIDATION` | "startDate cannot be in the past" / "dueDate is before startDate" / "endDate is before the first deadline" |
| 400 | `ERR-VALIDATION` | "a task can have at most `<n>` executors" |
| 400 | `MSG-06` | an executor is not an `ACTIVE` employee (or does not exist) |
| 400 | `ERR-VALIDATION` | "`<full name>` cannot be an executor": an executor holds no valid `EXECUTOR` role (a nazoratchi or an administrator). With several such people, the first by name is reported. Checked after MSG-06 |
| 400 | `ERR-VALIDATION` | "fileIds: a file does not exist, was uploaded by someone else, or is already attached" |

- **Side effects:**
  - Periodic recurrence: `task_series` row (status `ACTIVE`, rule, start/end dates, text, custom) and `task_series_executor` rows; the task is instance #1 (`seriesId` set).
  - Task row created; files in `fileIds` attached to the task (and detached from the draft, if any). For a series, the task's files are copied to the series template and the template's text markers are rewritten to the copies.
  - One `task_executor` row per executor: status `IN_PROGRESS`, `null` for `CO`.
  - Notification `NTF-01` to every executor, payload `{number, role}`.
  - History `SENT` (actor = caller), `new`: `{number, executors: [{employeeId, role}], dueDate, manualNumber}`. Note: `dueDate` is the value as sent, so it is `null` when a periodic task's first deadline was computed.

#### `GET /api/v1/task-numbers/preview`
Shows the number a task of a document type would get if sent now. Nothing is reserved and the counter does not move: calling it any number of times returns the same number until a task is actually sent.

- **Who:** `GIVER` role.
- **Query parameters:**

| Name | Type | Required | Meaning |
|---|---|---|---|
| `docTypeId` | int64 | yes | document type id (missing/malformed → 0 → error) |

- **Request body:** none.
- **Response:**

```json
{ "number": "RT-143" }
```

- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "docTypeId: no such document type" (id missing or not a `DOC_TYPE`) |
| 500 | `ERR-INTERNAL` | the template in force cannot be parsed |

Note: an inactive document type is not rejected here. The preview steps over numbers already taken (entered by hand), as sending does; the issued number differs only if another task is sent, or the same number is entered by hand, in between.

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

#### Full access (all four roles)

A person who has **all four** roles — `GIVER`, `EXECUTOR`, `HEAD` and `ADMIN`, whatever their scope units — may do anything on any task:

- sees every task, every executor and every unit (like an unscoped giver), whatever the scopes of their giver/head roles;
- takes every giver action (release, return, replace, add executor, edit, change due date or number, reopen, series decision);
- takes an executor's actions **on that executor's behalf**: sends their result (`POST …/result`) or a note (`POST …/entries`) by passing the executor's `executorId` (the `task_executor` id from `executors[].id`);
- takes back anyone's co-executor comment or file (`DELETE …/entries/{entryId}`, `DELETE …/files/{fileId}`).

The business rules still apply: a co-executor sends no result, a result goes once, a released executor adds no note, a closed task is read-only. The history always records the person who acted (`actor`) and, for executor actions, whom it was for (`executor`); the entry's author is the person who acted. Three roles are not enough: `executorId` for another executor then → 403 `AUTH-FORBIDDEN`. The card tells the client with `fullAccess: true` and offers `submitResult` / `addEntry` in each executor's `actions`.

#### `POST /api/v1/tasks/{id}/result`
An executor sends the result of their work for review.

- **Who:** an active `MAIN` or `EQUAL` executor of the task (co-executors send no result → 403), whose status is `IN_PROGRESS` or `RETURNED`; or a person with [full access](#full-access-all-four-roles) for such an executor (`executorId`). A late result is accepted.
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
| `executorId` | int64 | no | [full access](#full-access-all-four-roles) only: the executor (`executors[].id`) the result is sent for. Omitted, `0` or the caller's own place = the caller's own result. Another executor without full access → 403; an id not active on this task → 403 |

Note: unlike task texts, `[[img:…]]` markers in a result text are not checked against `fileIds`.

- **Response:** updated card.
- **Errors** (in order):

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "text is longer than 20000 characters" |
| 400 | `MSG-07` | no text and no file |
| 404 / 403 | `ERR-NOT-FOUND` / `MSG-12` | task missing / not visible |
| 403 | `AUTH-FORBIDDEN` | caller is not an active executor, or is `CO`; `executorId` of another executor without full access; the named executor is `CO` or not active |
| 409 | `ERR-CONFLICT` | "the result is already sent" (status not `IN_PROGRESS`/`RETURNED`) |
| 400 | `ERR-VALIDATION` | "stopSeries applies to recurring tasks only" |
| 409 | `MSG-19` | `stopSeries` without `confirmStop` (checked before `MSG-09`) |
| 409 | `MSG-09` | `MAIN` without `confirmClose` |
| 400 | `ERR-VALIDATION` | "fileIds: a file does not exist, was uploaded by someone else, or is already attached" |

- **Side effects:**
  - Entry `RESULT` (with `stopSeries` flag) on the caller's executor row; files attached to the entry.
  - Executor status → `RESULT_SUBMITTED`. If `MAIN`: task `closedByMain` set (co-executor entries become read-only).
  - History `RESULT_SUBMITTED`, `actor` = caller, `executor` = the executor it was sent for, `old` = previous status (`"IN_PROGRESS"`/`"RETURNED"`), `new` = `"RESULT_SUBMITTED"`.
  - Notification `NTF-03` to the task's giver, payload `{number, executor: <the executor's name>}` (the executor, also when sent on their behalf); plus `NTF-15` (same payload) when `stopSeries`.
  - The task is **not** completed; the giver must release.

#### `POST /api/v1/tasks/{id}/entries`
Adds a note: an addition to one's work (main/equal) or a co-executor comment.

- **Who:** an active executor of the task, or a person with [full access](#full-access-all-four-roles) for any active executor (`executorId`). `MAIN`/`EQUAL`: until released (also after sending the result). `CO`: until the main executor has closed the task. Nobody once the task is completed.
- **Path parameters:** `id` (int64, required).
- **Request body:**

```json
{ "text": "Qo'shimcha: Samarqand ma'lumotlari.", "fileIds": [5581] }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `text` | string | text or files | trimmed, ≤ 20 000 characters; text or a file (MSG-07) |
| `fileIds` | int64[] | text or files | caller's own unattached uploads |
| `executorId` | int64 | no | [full access](#full-access-all-four-roles) only: the executor (`executors[].id`) the note is for; the kind follows that executor's role |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | text too long |
| 400 | `MSG-07` | no text and no file |
| 403 | `AUTH-FORBIDDEN` | caller is not an active executor; `executorId` of another executor without full access, or not active on the task |
| 409 | `ERR-CONFLICT` | "the task is completed" |
| 409 | `ERR-CONFLICT` | "the main executor has closed the task; entries are read-only" (`CO`) |
| 409 | `ERR-CONFLICT` | "you are released from this task" (`MAIN`/`EQUAL`) |
| 400 | `ERR-VALIDATION` | fileIds not claimable |

- **Side effects:** entry `ADDITION` (main/equal) or `CO_COMMENT` (co); files attached to it; history `ENTRY_ADDED`, `actor` = caller, `executor` = the executor it is for, `new` = `{entryId, kind}`. No notification.

#### `DELETE /api/v1/tasks/{id}/files/{fileId}`
A co-executor takes back a file of their own comment. The file is marked withdrawn, not deleted.

- **Who:** a user who can see the task and uploaded the file (with [full access](#full-access-all-four-roles): anyone's file), and the file is on a `CO_COMMENT` entry of this task. Note: the code does not re-check that the caller is still an active executor.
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

- **Who:** the comment's author, or a person with [full access](#full-access-all-four-roles); the entry must be a `CO_COMMENT` of this task.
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

**Release and completion** (used by `release`, `executors/{executorId}/release` and an approving `series-decision`): the executor's status becomes `RELEASED` (`released_at` set); history `RELEASED` (`old` `"RESULT_SUBMITTED"`, `new` `"RELEASED"`); notification `NTF-05` to the executor (`{number}`). If no active `MAIN`/`EQUAL` executor remains unreleased, the task is completed: `completedAt` = now, `completedLate` = today is after `dueDate`, `needsReassign` cleared, each active executor's unit is frozen; history `COMPLETED` (`new` `{late}`); `NTF-06` (`{number, late}`) to the giver and all active co-executors; for a recurring instance the next instance is created (see the model above: new number, files and text copied from the series, executors from the series template, `needs_reassign` set if a template executor is no longer active (note: the template executors are not checked for the `EXECUTOR` role, so a person who has since become a `CONTROLLER` or `ADMIN` is still put on the next instance, without the flag), history `SENT` with actor `null` and `new` `{number, dueDate, seriesId, after: <previous number>}`, `NTF-02` `{number, dueDate}` to the giver and every executor). Only the latest instance continues the series; if the next deadline is after the series `endDate`, the series is set to `STOPPED` instead.

#### `POST /api/v1/tasks/{id}/release`
Takes the task off control as a whole («nazoratdan olish»). The giver may do it at any time while the task is open — any distribution, whatever the executors have done (no result yet, returned, sent) — with an optional note and files. Every active `MAIN`/`EQUAL` executor not yet released is released (co-executors are never released) and the task is completed. A recurring task closes only this instance: the next one is created as on any completion.

- **Who:** manage (the card offers `release` in `actions` while the task is open and no executor's request to stop the series is waiting).
- **Path parameters:** `id` (int64, required).
- **Request body** (optional; may be empty):
```json
{ "text": "Masala hal qilindi", "fileIds": [812] }
```

| Field | Type | Required | Meaning |
|---|---|---|---|
| `text` | string | no | The giver's note, up to 20000 characters |
| `fileIds` | int64[] | no | Files uploaded by the caller (`POST /files`) and not attached elsewhere |

- **Response:** updated card (`status: "DONE"`).
- **Errors:**

| Status | Code | When |
|---|---|---|
| 403 | `AUTH-FORBIDDEN` | the caller may not manage tasks (e.g. an executor) |
| 400 | `ERR-VALIDATION` | a file is not the caller's, is attached elsewhere, or does not exist; text too long |
| 409 | `ERR-CONFLICT` | "the task is completed" |
| 409 | `ERR-CONFLICT` | "an executor asked to stop the series; approve or reject that first" |

- **Side effects:**
  - With a note or files: an entry `RELEASE` (no executor, author the giver) with the files; history `ENTRY_ADDED`. Everyone who may see the task reads it in `GET /tasks/{id}/entries`.
  - Per released executor: status `RELEASED`, history `RELEASED` (comment = the note), `NTF-05` `{number, comment?}` (`comment` only when a note was written).
  - Then completion (above): `NTF-06` to the giver and co-executors; for a recurring task the next instance and `NTF-02`.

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
| `employeeId` | int64 | yes | new executor; must be `ACTIVE` (missing/0 → MSG-06), not already an active executor of the task, and hold a valid `EXECUTOR` role (user role `EXECUTOR` or `DEPUTY`) |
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
| 400 | `ERR-VALIDATION` | "`<full name>` cannot be an executor": the new employee holds no valid `EXECUTOR` role |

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
| `employeeId` | int64 | yes | `ACTIVE` employee, not already an active executor, holding a valid `EXECUTOR` role (user role `EXECUTOR` or `DEPUTY`) |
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
| 400 | `ERR-VALIDATION` | "`<full name>` cannot be an executor": the employee holds no valid `EXECUTOR` role |
| 400 | `ERR-VALIDATION` | "a task can have at most `<n>` executors" (active executors ≥ `task.max_executors`) |
| 409 | `ERR-CONFLICT` | "the main executor has closed the task; return the result first" (1-tur, closed by main) |

- **Side effects:** new executor row (`CO` with null status, or `EQUAL` with `IN_PROGRESS`); with `updateSeries`, template row added (no-op if present); history `EXECUTOR_ADDED`, `executor` = new row, `new` `{employeeId, role}`, `comment` = reason; `NTF-12` to the employee `{number, role}`.

#### `PATCH /api/v1/tasks/{id}`
Edits a sent, open task in one request. Only the fields sent change. The **document type, number and recurrence cannot be changed**: they may be sent (a form may send the whole task back) but only with the task's current values, otherwise 400. The number still has its own action, `PATCH /tasks/{id}/number`. No reason is asked.

- **Who:** manage (same as the other giver actions).
- **Path parameters:** `id` (int64, required).
- **Request body** (every field optional):

```json
{
  "taskTypeId": 14,
  "formId": 18,
  "text": "Hisobot 25-dekabrgacha tayyorlansin",
  "basisDocNo": "090-РТ",
  "basisDocDate": "2026-12-02",
  "priority": "HIGH",
  "custom": {},
  "dueDate": "2026-12-25",
  "distribution": "MAIN_WITH_CO",
  "executors": [
    { "employeeId": 45, "role": "MAIN" },
    { "employeeId": 52, "role": "CO" }
  ],
  "fileIds": [5531, 5540]
}
```

| Field | Type | Rules |
|---|---|---|
| `taskTypeId`, `formId` | int64 | non-zero; an active value of its list |
| `text` | string | trimmed; up to 20 000 characters; the task must keep text or at least one file (MSG-04); every `[[img:<id>]]` must be one of the task's files after the edit |
| `basisDocNo` | string | up to 100 bytes; `""` clears |
| `basisDocDate` | date/null | `YYYY-MM-DD`; `null` or `""` clears |
| `priority` | string/null | `HIGH`, `MEDIUM`, `LOW` (any case); `null` or `""` clears |
| `custom` | object | replaces all custom values; validated as on create |
| `dueDate` | date | not empty; may be in the past (the task is then `OVERDUE`); not for `PERMANENT` tasks |
| `distribution` + `executors` | string + array | sent together; the same rules as on create (one `MAIN` and ≥ 1 `CO`, or all `EQUAL`; active people with the executor role; ≤ `task.max_executors`). The list **replaces** the active executors: someone who stays keeps their row and what they wrote (`MAIN` ↔ `EQUAL` keeps the status; becoming `CO` drops it; leaving `CO` starts `IN_PROGRESS`); someone left out is taken off (`removed`); someone new starts `IN_PROGRESS` (`CO`: no status). A new main executor, or a change of distribution, lets co-executors write again |
| `fileIds` | int64[] | the task's whole list of basis files: ids not in it are withdrawn, new ids are attached (uploaded by the caller through `/files`, not attached elsewhere) |
| `docTypeId`, `number`, `recurrence` | — | only the current value is accepted |

- **Response:** the updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | "the document type of a sent task cannot be changed" / "the number cannot be changed here" / "the recurrence of a sent task cannot be changed" |
| 400 | `ERR-VALIDATION` | "distribution and executors are changed together" / "taskTypeId and formId cannot be empty" / "`<field>` must be an active value of its list" / "priority must be HIGH, MEDIUM or LOW" / date format / "dueDate cannot be empty" / "a permanent task has no deadline" / file and image errors / "a task can have at most N executors" / "`<name>` cannot be an executor" |
| 400 | `MSG-01` / `MSG-02` | no executors / wrong 1-tur roles |
| 400 | `MSG-04` | no text and no file left |
| 400 | `MSG-06` | a new executor is not active |
| 403 | `AUTH-FORBIDDEN` | caller cannot manage tasks |
| 409 | `ERR-CONFLICT` | "the task is completed; reopen it first" |

- **Side effects:** one history line `TASK_EDITED` with `old` and `new` holding only the changed fields (`taskTypeId`, `formId`, `text`, `basisDocNo`, `basisDocDate`, `priority`, `custom`, `dueDate`, `executors`, `fileIds`); none when nothing changed. A changed deadline restarts reminders. Notifications: `NTF-12` to new executors `{number, role}` and to removed ones `{number, removed: true}`; `NTF-18` («task edited») to everyone else still on the task `{number, fields}`. If only released executors are left, the task is completed. Only this instance of a recurring task changes; its series is untouched.

#### `PATCH /api/v1/tasks/{id}/due-date`
Moves the deadline of an open task. An overdue task with a new future deadline is simply in progress again; a date already past is accepted and leaves the task overdue.

- **Who:** manage.
- **Path parameters:** `id` (int64, required).
- **Request body:**

```json
{ "dueDate": "2026-12-20", "reason": "Qo'shimcha ma'lumot kutilmoqda" }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `dueDate` | date | yes | `YYYY-MM-DD`; may be before today (the task is then `OVERDUE`); different from the current deadline |
| `reason` | string | yes | reason rules |

- **Response:** updated card.
- **Errors** (in order):

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 400 | `ERR-VALIDATION` | "dueDate must be a date like 2026-12-31" / "dueDate is required" |
| 409 | `ERR-CONFLICT` | "the task is completed" |
| 409 | `ERR-CONFLICT` | "a permanent task has no deadline" |
| 400 | `ERR-VALIDATION` | "this is already the deadline" |

- **Side effects:** `due_date` updated; the task's `reminder_log` rows deleted (reminders restart for the new deadline); history `DUE_DATE_CHANGED`, `old` = previous date string, `new` = new date string, `comment` = reason; `NTF-07` to every active (non-removed) executor, released ones included, `{number, old, new, reason}`. Only this instance changes (the series rule is untouched).

#### `PATCH /api/v1/tasks/{id}/number`
Replaces the number of an open task.

- **Who:** manage.
- **Path parameters:** `id` (int64, required).
- **Request body:**

```json
{ "number": "RT-142/A", "reason": "Raqam xato kiritilgan" }
```

| Field | Type | Required | Rules |
|---|---|---|---|
| `number` | string | yes | trimmed; `^[A-Za-z0-9][A-Za-z0-9 _./-]{0,49}$`; different from the current number; may repeat another task's number |
| `reason` | string | yes | reason rules |

- **Response:** updated card.
- **Errors:**

| Status | Code | When |
|---|---|---|
| 400 | `MSG-10` / `ERR-VALIDATION` | reason blank / too long |
| 400 | `ERR-VALIDATION` | "number: up to 50 letters, digits, space and - _ . /" |
| 409 | `ERR-CONFLICT` | "a completed task keeps its number" |
| 400 | `ERR-VALIDATION` | "this is already the number" |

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
| `GIVER` role **without** a scope unit | every task (condition is `true`). A `HEAD` role always has a scope unit (no «Rais» role, migration 18) |
| Anyone | tasks on which they are named as an executor in any role (`MAIN`, `EQUAL`, `CO`), **including** after they were removed/replaced (no `removed_at` check) |
| `HEAD` with a scope unit | tasks with at least one active (not removed) executor whose unit is inside the scope |
| `GIVER` with a scope unit | tasks with at least one active executor inside the scope, **plus** tasks they gave (`giver_id` = reader) |
| `ADMIN` | nothing through this role (only what the person sees as executor/giver/head) |

In user roles (see [1.8 Roles](#18-roles)): a `CONTROLLER` is an unscoped `GIVER` and sees every task; a `DEPUTY` holds `HEAD` scoped to their own unit and sees their own tasks plus every task with an active executor in that unit or below it (for a deputy placed in a block, all its bo'lims); an `EXECUTOR` sees their own tasks; an `ADMIN` sees none. Scoped `GIVER` rows and unscoped `HEAD` rows are no longer created, but the rules above still apply to any that remain.

"Inside the scope" is `edo_unit_in_scope(unit, scope)`: the scope unit itself or any unit below it (closure table). Since migration 00012 there is no curated-organisation branch: former subordinate organisations are bo'lims of a block. An executor's unit is `coalesce(unit_id_at_close, edo_employee_unit(employee_id))`: the unit stored when the task was closed, otherwise the person's current primary workplace (BR-064). Roles come from `role_assignment` rows valid today.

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

Executor roles: `MAIN`, `EQUAL`, `CO`.

**Counting rule (every figure in this section: cards, overdue by form, by executor, by unit, overview, svod and its table).** The unit of counting is a **pair** = one visible task × one counted executor:

- a task with a main executor (`MAIN_WITH_CO`) counts **once, for its `MAIN` executor**; its co-executors (`CO`) are never counted;
- a task of equal executors (`EQUAL`) counts **once for each `EQUAL` executor**: a task with 3 equal executors counts 3.

So the totals agree everywhere: the cards' `total` = the overview's `total` = the svod's `total` = the sum of every svod grouping's rows. Removed executors (`removed_at` set) are not counted. Only executors the reader may see in a breakdown are counted (`ExecutorInView`: a deputy counts a shared task only for his own vertical's executors). The filters that pick people (`executorId`, `unitId`, `mine`) narrow the pairs too: with `executorId`, only that person's pairs count.

A pair's state: `DONE` when the executor's status is `RELEASED` or the task is `DONE`; else `OVERDUE` when the task is `OVERDUE`; else in progress. `doneLate`: done pairs of tasks completed late. `today` / `near`: in-progress pairs whose task has that deadline group. A pair's unit is the executor's unit when the task was closed, else their current unit.

**The task list is not counted this way:** it shows each task once. A card's number equals the list's row count only when no task in it has more than one equal executor.

### Shared filter parameters

Parsed by `task.FilterFromQuery` for every endpoint in this section and validated in `task.Service.Where`. All optional.

| Name | Type | Meaning | Allowed values / notes |
|---|---|---|---|
| `status` | string | task status | `IN_PROGRESS`, `OVERDUE`, `DONE`; anything else → 400 |
| `deadlineGroup` | string | deadline group | `NEAR`, `TODAY`, `OVERDUE`, or `REST` (= `IN_PROGRESS` with no deadline group: more than 3 days left or no due date); anything else → 400 |
| `docType` | int64 | document type (reference item id) | malformed or `0` = ignored |
| `taskType` | int64 | task type (reference item id) | malformed or `0` = ignored |
| `form` | int64 | task form (reference item id) | malformed or `0` = ignored |
| `unitId` | int64 | tasks with an active executor whose unit is inside this unit's scope (`edo_unit_in_scope`: the unit and, for a block, its bo'lims) | malformed or `0` = ignored |
| `executorId` | int64 | tasks where this employee is an active executor | malformed or `0` = ignored |
| `giverId` | int64 | tasks given by this employee | malformed or `0` = ignored |
| `responsible` | bool | with `true`, `unitId` and `executorId` match only `MAIN`/`EQUAL` executors | only the literal `true` enables |
| `priority` | string | task priority: `HIGH`, `MEDIUM`, `LOW`, or `NONE` (no priority) | case-insensitive; empty = ignored; anything else → 400 |
| `from` | date | due date ≥ | `YYYY-MM-DD`; else 400 |
| `to` | date | due date ≤ | `YYYY-MM-DD`; else 400 |
| `sentFrom` | date | period start: sent on or after this day (00:00 in `app.timezone`) | `YYYY-MM-DD`; else 400 |
| `sentTo` | date | period end: sent on or before this day (inclusive, `< day+1` in `app.timezone`) | `YYYY-MM-DD`; else 400 |
| `q` | string | the number: case-insensitive substring (`%`, `_`, `\` literal). The text and the basis document number: **whole words and word beginnings**, every word of `q` must match (AND), case-insensitive, Uzbek Cyrillic and Latin interchangeable, apostrophes ignored, letters and digits separate words (`№45-B` is found by `45`); not the middle of a word; `[[img:…]]` markers are not searchable. A task matches when the number matches **or** all words do (docs/data-encryption.md, D17) | trimmed; empty = ignored |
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

- **Who:** any signed-in user; tasks limited by `TaskCondition`, executors by `ExecutorInView`. Counts pairs (see the [counting rule](#common-definitions)).
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| all [shared filter parameters](#shared-filter-parameters) | — | no | narrow the counted tasks | see table above |

- **Response:** pairs, by the [counting rule](#common-definitions).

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
| `total` | pairs of the visible tasks matching the filter |
| `done` | of those, status `DONE` |
| `doneLate` | of those, `completed_late = true` (subset of `done`) |
| `inProgress` | pairs in progress (includes `near`, `today` and permanent tasks) |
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
| `count` | overdue pairs of tasks with this form, matching the filter |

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
| `total` | pairs of this person: tasks where they are the main executor or an equal executor (not co-executor) |
| `done`, `doneLate`, `inProgress`, `overdue`, `percent` | those pairs by pair state (see [Common definitions](#common-definitions)) |

Note: an executor already released from a task that is still open counts as done, as in `/dashboard/overview`.

Note: the service comment says "limit 0 means all" (internally 1000), but over HTTP the limit can never be 0: it is always between 1 and 200.

- **Errors:** [common errors](#common-errors).

#### `GET /api/v1/dashboard/overview`
The main table of the home page («Общие показатели»): task–executor pairs by block and bo'lim (`view=units`) or by executor, paged (`view=executors`).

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

- **Everyone is listed (both views):** besides the people with pairs, every **active employee with a current primary unit** whom the reader may see is listed, with zero `cells` when they have no pairs. Who may be seen is `EmployeeInView`: an unscoped giver sees everyone; a scoped head or giver (a deputy) sees the people whose unit is in their scope; anyone else sees only themselves. The filters that pick people narrow this list: `executorId` (that person only), `mine=true` (the reader only), `unitId` (people in that unit or below). The other filters (state, deadline, type, form, period, text…) narrow tasks only, so people whose tasks are all filtered out still appear with zeros. Employees with no current unit (for example the built-in `admin`) are not listed unless they have pairs.

- **`Cells` object** (used by `total`, groups, rows and executors):

| Field | Meaning |
|---|---|
| `total` | pairs |
| `done` | pairs in state `DONE` |
| `inProgress` | pairs in progress |
| `today` | in-progress pairs, task due today |
| `near` | in-progress pairs, task due in 1–3 days |
| `overdue` | pairs in state `OVERDUE` |
| `byDocType` | object: key = document-type reference id **as a string**, value = **overdue** pairs of tasks with that type; only non-zero keys present. They add up to `overdue`, not to `total` |
| `byForm` | object: key = task-form reference id as a string, value = **overdue** pairs of tasks with that form; only non-zero keys present. They add up to `overdue` |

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
    "total": 8, "done": 4, "inProgress": 3, "today": 1, "near": 1, "overdue": 1,
    "byDocType": { "10": 1 }, "byForm": { "31": 1 }
  },
  "groups": [
    {
      "unitId": 2,
      "label": "Raisning birinchi o'rinbosari",
      "headName": "Heada",
      "cells": { "total": 4, "done": 3, "inProgress": 1, "today": 0, "near": 1, "overdue": 0, "byDocType": {}, "byForm": {} },
      "rows": [
        {
          "kind": "unit",
          "unitId": 5,
          "label": "Department A",
          "external": false,
          "people": [
            { "id": 42, "fullName": "Karimov",
              "cells": { "total": 4, "done": 3, "inProgress": 1, "today": 0, "near": 1, "overdue": 0, "byDocType": {}, "byForm": {} } }
          ],
          "cells": { "total": 4, "done": 3, "inProgress": 1, "today": 0, "near": 1, "overdue": 0, "byDocType": {}, "byForm": {} }
        }
      ]
    },
    {
      "unitId": 3,
      "label": "Rais o'rinbosari (B)",
      "headName": null,
      "cells": { "total": 4, "done": 1, "inProgress": 2, "today": 1, "near": 0, "overdue": 1, "byDocType": { "10": 1 }, "byForm": { "31": 1 } },
      "rows": [
        { "kind": "unit", "unitId": 6, "label": "Department B", "external": false, "people": [ { "id": 43, "fullName": "Saidov", "cells": { "total": 3, "…": "…" } } ],
          "cells": { "total": 3, "done": 1, "inProgress": 2, "today": 1, "near": 0, "overdue": 0, "byDocType": {}, "byForm": {} } },
        { "kind": "unit", "unitId": 90, "label": "Kadastr agentligi", "external": false, "people": [ { "id": 44, "fullName": "Qodirov", "cells": { "total": 1, "…": "…" } } ],
          "cells": { "total": 1, "done": 0, "inProgress": 0, "today": 0, "near": 0, "overdue": 1, "byDocType": { "10": 1 }, "byForm": { "31": 1 } } }
      ]
    }
  ],
  "executors": null
}
```

(Figures follow `internal/server/dashboard_overview_test.go`: one executor released from a shared task, the co-executor not counted, 7 pairs in all.)

| Field | Meaning |
|---|---|
| `columns.docTypes` | **all active** `DOC_TYPE` reference items (whether or not they have counts), ordered by `sort_order`, `id`; `label` in request language with `uz` fallback |
| `columns.forms` | all active `TASK_FORM` items; codes `TAQDIMOT`, `AXBOROT`, `HISOBOT`, `AMALIY` first in that order, then the rest by `sort_order`, `id` |
| `total` | `Cells` over all pairs |
| `groups[]` | one group per **block** (a top unit of the organisation), ordered by `sort_order`, id. A block is listed only when it has at least one row, so a block with no bo'lims and nobody listed in it is left out. The Rahbariyat block is an ordinary block: its people are listed (with zeros when they get no tasks) |
| `groups[].unitId`, `label` | the group's unit and its name |
| `groups[].headName` | an active employee whose current unit is the block and who has a `HEAD` role assignment valid today, in practice the `DEPUTY` placed in the block (preferring one whose scope is exactly this unit, then by name, id); `null` when none |
| `groups[].cells` | sum of the group's rows |
| `rows[].kind` | `direct` = people whose pair unit is exactly the block (always first; `label` omitted); `unit` = a bo'lim of the block, with everything in its scope (`edo_unit_in_scope`) |
| `rows[].unitId` | the row's unit (for `direct`, the group's own unit) |
| `rows[].label` | unit name; omitted (`omitempty`) for `direct` rows |
| `rows[].external` | always `false`. Kept for older clients: former subordinate organisations are now ordinary bo'lims |
| `rows[].people` | the people of the row: executors counted in it, by their `cells.total` descending, then name, then id, followed by the listed employees of the row's units who have no pairs (zero `cells`, by name, id) |
| `rows[].people[].cells` | `Cells` over that person's pairs **in this row** (same shape as above); the people's cells add up to the row's `cells` |
| `rows[].cells` | `Cells` over the row's pairs, zero when nobody in it has pairs. A `direct` row is omitted when it has neither pairs nor people; a bo'lim row is omitted when it has neither, unless the reader may see the unit (`UnitInView`: every unit for an unscoped giver/head, units in the scope for a scoped one) and no `executorId`/`unitId`/`mine` filter is set (then an empty bo'lim shows with `people: []` and zero `cells`). Bo'lim rows are ordered by `sort_order`, id |

Note: `total` counts every pair, but a pair appears in a group only if its unit is a block or inside a bo'lim. Pairs whose executor has no unit, or whose unit lies outside the tree (for example a unit of a former subordinate organisation that the migration did not fold), count in `total` but in no group.

- **Response, `view=executors`** (`groups` is `[]`, `executors` is set; `columns` and `total` as above):

```json
{
  "columns": { "docTypes": [], "forms": [] },
  "total": { "total": 8, "done": 4, "inProgress": 3, "today": 1, "near": 1, "overdue": 1, "byDocType": { "10": 1 }, "byForm": { "31": 1 } },
  "groups": [],
  "executors": {
    "items": [
      {
        "employeeId": 42,
        "fullName": "Karimov",
        "unitName": "Department A",
        "external": false,
        "cells": { "total": 4, "done": 3, "inProgress": 1, "today": 0, "near": 1, "overdue": 0, "byDocType": {}, "byForm": {} }
      }
    ],
    "total": 3
  }
}
```

(`columns`/`byDocType`/`byForm` abbreviated above.)

| Field | Meaning |
|---|---|
| `executors.items` | one item per executor with at least one visible pair **and** per listed employee with none (zero `cells`), ordered by `cells.total` descending, then `fullName`, then `employeeId` (so people with no tasks come last, by name); the slice `[page × size, page × size + size)` |
| `items[].unitName` | name of the executor's **current** primary unit; `null` when none |
| `items[].external` | `true` when that current unit belongs to an organisation other than the one organisation (the one with no parent); `false` when there is no current unit. After migration 00012 it is always `false` |
| `items[].cells` | `Cells` over the executor's pairs |
| `executors.total` | number of items over all pages, people with no tasks included |

Paging is inside `data.executors`; the envelope's `paging`/`totalCount` are not filled. A page past the end returns `items: []` with the real `total`.

- **Errors:**

| HTTP | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | `view` is not `units`/`executors` (detail `view must be units or executors`); invalid shared filter |
| 401 | `AUTH-NO-SESSION` | not signed in |
| 500 | `ERR-INTERNAL` | unexpected error |

#### `GET /api/v1/dashboard/by-unit`
Opens one level of the structure (the blocks, or the bo'lims of one block) with each unit's tasks by state, plus the people working directly in the opened unit (FR-038, BR-090).

- **Who:** any signed-in user; tasks limited by `TaskCondition`, executors/units by `ExecutorInView`.
- **Query parameters:**

| Name | Type | Required | Meaning | Allowed values |
|---|---|---|---|---|
| `parentId` | int64 | no | unit to open | absent, `0` or non-numeric → top level: the blocks. Otherwise: the bo'lims whose parent is `parentId`. A non-existent id gives empty arrays, not 404 |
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
      "unitName": "Raisning birinchi o'rinbosari",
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
| `units[]` | child units (see `parentId`) that have at least one counted pair; units with no tasks are omitted. Ordered by `sort_order`, id |
| `units[].label` | unit name, request language with `uz` fallback |
| `units[].hasChildren` | the unit has bo'lims (a block with at least one, active or not) |
| `units[].total` … `percent` | pairs whose unit is inside this unit's scope (for a block, its bo'lims included); a task of two equal executors in the unit counts twice. States are pair states |
| `people[]` | only when `parentId ≠ 0` (always `[]` at top level): visible counted executors whose pair unit is **exactly** `parentId`, ordered by `total` descending, then name |
| `people[].unitName` | the name of the opened unit `parentId` (not the person's current unit) |
| `people[].total` … `percent` | that person's pairs in that unit, by pair state |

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
| `organization` | name of the organisation of that unit. Since the structure is one organisation, this gives a single row unless some executor's unit still belongs to a former subordinate organisation; group by `unit` for blocks and bo'lims |
| `docType` / `taskType` / `form` | reference item name |
| `status` | pair state translated (`ST-*`) |
| `month` | month of the task's **due date**, `MM.YYYY` |

  Missing values (no unit, no due date…) appear as `NONE-VALUE` (`uz` «ko'rsatilmagan», `ru` «не указано»). Names use the request language with `uz` fallback.

- **Counting:** every grouping counts pairs by the [counting rule](#common-definitions), so the rows of any grouping add up to `total`, and `total` equals `/dashboard/summary` and the overview's `total` for the same filter.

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
| `total` | grand total of pairs |
| `filters` | the filter in words, `; `-separated, in this order: sent period, status, deadline group, due period, doc type, task type, form, unit, executor, giver, `q` (in «»), mine, needsReassign, awaitingReview, custom fields (by code, as `label: value`). `SVOD-NO-FILTERS` («все поручения») when none |
| `generatedAt` | server time when the report was built (RFC 3339, server's local zone) |
| `table` | only with `groupBy=organization` (alone): the paper report «Topshiriqlar — ijrochilar kesimida», see below. Absent for every other grouping |

##### `table` — the report «Topshiriqlar — ijrochilar kesimida» (`groupBy=organization`)

Laid out like the paper report: a **Jami** row, then per block (deputy) a heading, the block's own people, and its numbered units, each with its people. It is built like the [overview](#get-apiv1dashboardoverview) units view (same pairs, same people, same rules: everyone the reader may see is listed, also with no tasks; a block with no rows is not), only with the paper report's columns. **Nothing is ever null or missing:** every count is a number (0 when nothing), and `byDocType` / `byForm` have a key for **every** column in `columns`, in every row and for every person.

```json
"table": {
  "columns": {
    "docTypes": [{ "id": 11, "code": "RT", "label": "Rais topshirig'i" }, { "id": 12, "code": "IF", "label": "Ichki faoliyat" }],
    "forms": [{ "id": 16, "code": "TAQDIMOT", "label": "Taqdimot" }, { "id": 17, "code": "AXBOROT", "label": "Axborot" },
              { "id": 18, "code": "HISOBOT", "label": "Hisobot" }, { "id": 19, "code": "CHORA", "label": "Amaliy chora-tadbir" }]
  },
  "total": {
    "total": 3,
    "done": { "total": 0, "onTime": 0, "late": 0 },
    "inProgress": {
      "total": 3,
      "byDeadline": { "withTime": 3, "near": 0, "overdue": 0 },
      "byDocType": { "11": 0, "12": 0 },
      "byForm": { "16": 0, "17": 0, "18": 0, "19": 0 }
    }
  },
  "groups": [
    {
      "unitId": 2, "label": "Raisning birinchi o'rinbosari", "headName": "Fayziyev O.O.",
      "cells": { "...": "same shape as total" },
      "rows": [
        { "kind": "direct", "no": null, "unitId": 2, "label": "", "external": false,
          "cells": { "...": "..." },
          "people": [{ "id": 2, "fullName": "Fayziyev O.O.", "cells": { "...": "all zeros" } }] },
        { "kind": "unit", "no": 1, "unitId": 3, "label": "Hududlarda kompleks qurilishni ... departamenti", "external": false,
          "cells": { "...": "..." },
          "people": [{ "id": 3, "fullName": "Latifjonov A.", "cells": { "...": "..." } }] },
        { "kind": "unit", "no": 2, "unitId": 31, "label": "Kadastr agentligi", "external": false,
          "cells": { "...": "..." },
          "people": [{ "id": 8, "fullName": "Fayzullayev M.", "cells": { "...": "..." } }] }
      ]
    }
  ]
}
```

(Column ids as on staging; people and counts illustrative. The Excel headings RT / IF are the doc types' `code`.)

| Excel column | Field in `cells` |
|---|---|
| Jami topshiriqlar | `total` |
| Bajarilgan — Jami / Muddatida / Kechiktirib | `done.total` / `done.onTime` / `done.late` |
| Ijro etilmoqda — Jami | `inProgress.total`: not done yet, **overdue included** (`= withTime + near + overdue`) |
| Muddati bo'yicha — Muddati bor | `inProgress.byDeadline.withTime`: more than 3 days left, or no due date |
| Muddati bo'yicha — Muddati 1–3 kun | `inProgress.byDeadline.near`: 0–3 days left (due today included) |
| Muddati bo'yicha — Muddati o'tgan | `inProgress.byDeadline.overdue` |
| Shakllar bo'yicha — RT, IF | `inProgress.byDocType["<column id>"]`: **overdue** pairs only, columns from `columns.docTypes` |
| Shakllar bo'yicha — Taqdimot, Axborot, Hisobot, Amaliy chora-tadbir… | `inProgress.byForm["<column id>"]`: **overdue** pairs only, columns from `columns.forms` (paper-report forms first). Doc-type columns and form columns each add up to `inProgress.byDeadline.overdue` |

| Field | Meaning |
|---|---|
| `total` | the **Jami** row: every pair in the table once; equals the svod's top-level `total` |
| `groups[]` | one per block; the heading is `label` + ` — ` + `headName` (`headName` null when the block has no head) |
| `rows[].kind` | `direct`: the block's own people, shown right under the heading, without a number. `unit`: a bo'lim or curated organisation with everything below it |
| `rows[].no` | the row number in the block (1, 2, …) for `unit` rows; `null` for `direct` |
| `people[]` | the people of the row, each with their own `cells`; most tasks first, then by name. They add up to the row, rows to the group, groups to `total` |

Counting is per task–executor pair, as in the overview: a task with two executors counts once for each. A pair is done when the task is done or that executor was released; `done.late` uses the task's `completed_late`.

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

98 endpoints.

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
| GET | `/api/v1/org-units` | [Organisation structure](#get-apiv1org-units) |
| POST | `/api/v1/org-units` | [Organisation structure](#post-apiv1org-units) |
| PATCH | `/api/v1/org-units/{id}` | [Organisation structure](#patch-apiv1org-unitsid) |
| POST | `/api/v1/org-units/{id}/move` | [Organisation structure](#post-apiv1org-unitsidmove) |
| GET | `/api/v1/org-units/{id}/employees` | [Organisation structure](#get-apiv1org-unitsidemployees) |
| GET | `/api/v1/employees` | [Organisation structure](#get-apiv1employees) |
| POST | `/api/v1/employees` | [Organisation structure](#post-apiv1employees) |
| GET | `/api/v1/employees/{id}` | [Organisation structure](#get-apiv1employeesid) |
| PATCH | `/api/v1/employees/{id}` | [Organisation structure](#patch-apiv1employeesid) |
| POST | `/api/v1/employees/{id}/password` | [Organisation structure](#post-apiv1employeesidpassword) |
| POST | `/api/v1/employees/{id}/sessions/revoke` | [Organisation structure](#post-apiv1employeesidsessionsrevoke) |
| POST | `/api/v1/employees/{id}/dismiss` | [Organisation structure](#post-apiv1employeesiddismiss) |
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
