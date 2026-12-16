# EDO «Topshiriqlar» — backend technical specification (draft 3)

Source: `EDO_biznes_talab_v1.5.docx`, the UI prototype (`index.html`), and decisions taken in review.
Status: **design only, no code yet.** Section 11 lists what is still open.

---

## 1. Decisions so far

| Topic | Decision |
|---|---|
| Language | **Go** (1.27) |
| Database | PostgreSQL 18 |
| Migrations | **goose**, plain SQL, compiled into the binary (see 2.1) |
| API | REST + JSON |
| Shape | **One service**; auth and SSO are modules inside it |
| Installation | One installation (own database) per buyer; single app instance for now; Docker Compose or Kubernetes depending on buyer |
| Frontend | Built by us, served from the **same domain** as the API |
| UI languages | Uzbek Latin (`uz`), Uzbek Cyrillic (`uz-Cyrl`), Russian (`ru`) |
| Sign-in | Local login + pluggable SSO (OIDC, SAML2, custom adapters). First custom adapter: UrbanLab SSO |
| E-imzo signing | Out of scope |
| Per-buyer configuration | References (CRUD), task number template, **custom task fields**, logo and system name |
| Fixed for all buyers | Four roles, three task statuses, two distribution types |
| Notifications | In-app + **Telegram bot**; e-mail deferred (see 7) |
| Reminders | 3 days, 1 day, **due day (new)**, overdue — all at 09:00 |
| Files | RustFS (S3-compatible): private bucket, the backend's own key, who sees a file decided by the backend; a directory for local `go run`; max 50 MB; PDF, Office, images; ClamAV optional |
| Audit | Kept forever |
| Existing tasks | Not imported by the system; loaded manually by us at go-live if needed |
| HR sync | Not now |

---

## 2. Stack

Aligned with the team's existing Go service (`urban-concil-application-api`) so the code looks familiar.

| Concern | Choice | Notes |
|---|---|---|
| HTTP router | `go-chi/chi` v5 | Same as existing service. |
| Database driver | `jackc/pgx` v5 with pool | Plain SQL in repository packages; no ORM. |
| Config | YAML files + environment overrides | Same convention (`configs/application*.yml`). |
| Logging | `log/slog` (JSON) | Standard library. |
| API docs | `swaggo/swag` → Swagger UI | Generated from handler comments. |
| Excel | `xuri/excelize` | List export and svod. |
| OIDC | `coreos/go-oidc` + `golang.org/x/oauth2` | Standard SSO. |
| SAML2 | `crewjam/saml` | Added when the first buyer needs it. |
| Telegram | Bot API called directly over HTTP | Only `getUpdates` and `sendMessage` are needed; no library. |
| Scheduling | In-process ticker + PostgreSQL advisory lock | No external scheduler; safe if a second instance is added later. |
| Tests | `testing` + `testcontainers-go` (real PostgreSQL 18) | Rules depend on SQL behaviour. |
| Packaging | One static binary in a small Docker image; frontend build embedded with `embed` | One container serves API and UI on one domain. |
| Local run | `docker compose`: postgres, keycloak (test SSO), clamav (optional) | |

### 2.1 Migrations with goose

`pressly/goose` v3, the same tool the team's other Go service uses.

- Migrations are plain SQL files in `internal/migrations/sql/` (`00001_references_settings.sql` …), each with `-- +goose Up` and `-- +goose Down` sections, embedded into the binary.
- **On start the service applies pending migrations, then serves.** A buyer upgrades by replacing one image; there is no separate migration step or second image.
- `cmd/migrator` offers the same as a command (`up`, `status`, `down`) for buyers who want to run migrations by hand before switching versions. Automatic migration on start can be turned off by config.
- A PostgreSQL advisory lock is held while migrating, so two instances starting together cannot collide.
- Released migrations are never edited; a fix is always a new file.

### 2.2 File storage

MinIO is not used (community edition archived in 2026, no security fixes).

| Adapter | When | Notes |
|---|---|---|
| **Filesystem** (default) | Most on-premise installs | Mounted directory; files stored as `yyyy/mm/<uuid>`, never by original name. |
| **S3-compatible** | Buyer already runs object storage | AWS S3, Ceph, SeaweedFS, Garage… Only put/get/head are used. |

Chosen per installation by one config property.

---

## 3. Project layout

```
edo-backend/
  cmd/server/main.go
  cmd/migrator/main.go         manual migrate: up / status / down
  configs/application.yml, application-Staging.yml, application-Production.yml
  deploy/                      docker-compose.yml, Dockerfile, k8s manifests
  web/                         built frontend, embedded into the binary
  internal/
    config/        load YAML + env
    server/        router, middleware (request id, recover, locale, auth)
    response/      JSON envelope, error codes
    i18n/          locales uz / uz-Cyrl / ru, message catalogue, Latin↔Cyrillic helper
    db/            pool, transactions, advisory locks
    migrations/    goose runner + sql/ (embedded)
    auth/          sessions, local login, provider registry
      provider/    oidc, saml, urbansso (custom), …
    access/        visibility scope: who sees which tasks (one place, BR-060)
    reference/     hujjat turi, topshiriq turi, shakl, org/unit types
    customfield/   field definitions + value validation
    org/           tashkilot, tuzilma birligi, lavozim, xodim, ish joyi, rol
    draft/         qoralama (not yet a task, BR-034)
    task/          task, executors, entries, state rules, actions, numbering
    series/        recurring series, next-instance calculation
    file/          upload, download, storage adapters, scan
    notify/        in-app notifications, outbox, channels (telegram, later email)
    job/           scheduled jobs (overdue, reminders, outbox)
    dashboard/     KPI cards, lists, by-unit / by-executor
    report/        Excel export, svod
    history/       task history + audit log (append-only)
    settings/      system settings, branding
```

Each domain package: `handler.go` (HTTP) → `service.go` (rules, transactions) → `repository.go` (SQL), `model.go`. Packages call each other only through services.

---

## 4. Authentication and SSO

**Principle:** an outside system only *proves who the person is*. The service then creates **its own session**; roles and scopes always come from our database (`role_assignment`). Nothing after login depends on the provider.

**Session:** because UI and API share a domain, the session is an opaque random token in an `HttpOnly`, `Secure`, `SameSite=Strict` cookie; only its hash is stored (`auth_session`). No JWT is needed. Sessions can be listed and revoked; dismissal (BR-065) revokes all of a person's sessions.

### 4.1 Provider types

| Type | Covers | Per-buyer effort |
|---|---|---|
| `LOCAL` | No SSO; emergency admin access | None. Can be disabled. Password hash (argon2id), lockout after failed attempts. |
| `OIDC` | Okta, Keycloak, Microsoft Entra, most modern SSO | Configuration only. |
| `SAML2` | Older corporate SSO | Configuration only. |
| `CUSTOM` | SSO that follows no standard | One Go adapter per SSO product. |

Every provider implements one interface:

```go
type Provider interface {
    // Where to send the browser to sign in.
    AuthorizeURL(state, redirectURI string) string
    // Turn the callback into a verified identity.
    Exchange(ctx context.Context, callback url.Values) (*Identity, error)
    // Optional: end the session at the provider too.
    Logout(ctx context.Context, providerToken string) error
}

type Identity struct {
    Subject  string // stable id at the provider
    PINFL    string
    Username string
    Name     string
    Email    string
    Phone    string
    Raw      map[string]any // kept for audit / mapping
}
```

### 4.2 UrbanLab SSO adapter (`urbansso`)

Protocol taken from how `urban-concil-application-api` consumes it today. (The `urban-auth` module itself is not in `D:\urban\urban-project`; only its client side is visible.)

| Step | Call |
|---|---|
| 1. Sign in | Browser goes to `authorize-uri`; the user signs in there (E-imzo happens on that page). SSO returns a one-time `code` to our frontend. |
| 2. Exchange | `GET token-uri?client_id&client_secret&grant_type=authorization_code&code` → `access_token`, `refresh_token`, `expires_in`. |
| 3. Who is it | `GET account-uri` with `Authorization: Bearer <token>` and header `App-Client-Id: <client id>` → account JSON. |
| 4. Logout | `GET logout-uri` with the same headers. |

It looks like OAuth2 but is **not standard OIDC** (token exchange is a GET with query parameters, there is no ID token or discovery document), so it is a `CUSTOM` adapter, not configuration.

The account JSON includes: `pinfl`, `username`, `name`, `tin`, `phone`, `language`, `organizationName`, `departmentName`, `positionName`, `roles`, `roleGroups`.

How EDO uses it:
- **Match on `pinfl`** → `employee`. Then create our own session. The SSO token is kept only to call logout.
- **SSO roles are ignored.** Other urban services take roles from the SSO; EDO roles need a unit scope and are managed by our admin (BR-086), so they stay in our database.
- `organizationName` / `departmentName` / `positionName` are not trusted for placement; they can be shown to the admin as a hint when creating the employee.
- We need a `client_id` / `client_secret` registered for EDO in that SSO, and our callback URL allowed.

### 4.3 Rules

- **No auto-registration by default.** An SSO login for someone not in `employee` is refused and audited. Per-provider option: auto-link on first login when exactly one active employee matches by PINFL (or e-mail).
- A `LEFT` employee cannot log in through any provider.
- All logins, failures and provider changes go to `audit_log`.

### 4.4 Tables

| Table | Columns |
|---|---|
| **auth_provider** | code, type, display_name (i18n), config jsonb (secrets encrypted), enabled, sort_order |
| **employee_identity** | employee_id, provider_id, external_subject — unique (provider_id, external_subject) |
| **auth_session** | employee_id, provider_id, token_hash, provider_token (encrypted, for logout), created_at, last_seen_at, expires_at, revoked_at, ip, user_agent |

---

## 5. Data model

All tables have `id bigint` identity. Timestamps `timestamptz`; deadlines `date` (BR-014). Nothing is physically deleted unless stated.

**Translated names:** columns marked *(i18n)* are `jsonb` — `{"uz": "…", "uz-Cyrl": "…", "ru": "…"}`. `uz` is required; the others fall back to `uz` when empty. The admin form offers an automatic Latin→Cyrillic suggestion. User-written content (task text, comments, results) is stored as typed and never translated.

### 5.1 References, settings, custom fields

**reference_item**

| Column | Notes |
|---|---|
| kind | `DOC_TYPE`, `TASK_TYPE`, `TASK_FORM`, `ORG_TYPE`, `UNIT_TYPE` |
| code | unique per kind; for `DOC_TYPE` it is the number prefix |
| name *(i18n)*, active, sort_order | |
| number_template | `DOC_TYPE` only, optional override of the global template |

CRUD by the admin: create, edit, reorder, deactivate. **Delete is allowed only while the value has never been used**; a used value can only be deactivated (BR-004).

**system_setting** (key, value jsonb, updated_by, updated_at)

| Key | Default |
|---|---|
| `task.number_template` | `{DOC}-{N}` (RT-1, RT-2, …) |
| `task.max_executors` | 50 |
| `reminder.time` | 09:00 |
| `reminder.late_interval_days` | 1 |
| `reminder.late_recipients` | `["EXECUTORS", "GIVER"]`; `HEADS` adds a daily digest per vertical (FR-033) |
| `file.max_size_mb`, `file.allowed_types` | 50; pdf, doc(x), xls(x), ppt(x), jpg, png |
| `branding.system_name` *(i18n)*, `branding.logo_file_id` | |
| `telegram.bot_token` (encrypted), `telegram.enabled`, `telegram.detail_level` | off |

**Task number template.** Tokens: `{DOC}` doc-type code, `{YYYY}` / `{YY}` year, `{MM}` month, `{N…}` counter with that many digits. The counter restarts for each distinct combination of the other tokens (so with `{YYYY}` it restarts yearly, with `{MM}` monthly). The template must contain a counter; changing it affects only new tasks. Uniqueness of the final number is still enforced by the database.

**custom_field** — extra task fields defined by each buyer's admin.

| Column | Notes |
|---|---|
| code | unique, used as the key in the task |
| label *(i18n)*, hint *(i18n)* | |
| type | `TEXT`, `LONG_TEXT`, `NUMBER`, `DATE`, `BOOLEAN`, `SELECT`, `MULTI_SELECT` |
| options | for select types: list of `{code, label (i18n), active}` |
| required, sort_order, active | |
| show_in_list, show_in_export, filterable | where the field appears |

Values are stored on the task in `custom jsonb` (`{"code": value}`), validated by the service against the definitions on send, with a GIN index for filtering. Rules:
- Custom fields are part of the task content, so like the text they are **fixed after send** (BR-017).
- A definition cannot change `type` once used; it can be relabelled or deactivated. Deactivated fields disappear from the form but stay visible on old tasks.
- Custom fields are filled by the giver on the task. Custom fields on results, employees or units are not in this version.
- They appear in the task card, optionally as list columns, filters and Excel columns; they are not used in dashboard KPIs or svod grouping (select-type grouping can be added later).

### 5.2 Organisation

| Table | Columns | Rules |
|---|---|---|
| **organization** | code (unique), name *(i18n)*, short_name *(i18n)*, type_id, parent_id, curator_unit_id, in_staff, active, external_id | one root (BR-076); curator required for subordinates (BR-078) |
| **org_unit** | organization_id, parent_id, name *(i18n)*, type_id, head_position_id, staff_count, sort_order, valid_from, valid_to, active, external_id | tree, no cycles (BR-079); BR-080 |
| **org_unit_closure** | ancestor_id, descendant_id, depth | maintained by the service; "unit and everything below" becomes a join |
| **job_position** | code (unique), name *(i18n)*, category (`HEAD`/`SPECIALIST`/`ASSISTANT`), rank, default_role, active | BR-082, BR-087 |
| **employee** | full_name, login (unique), email (unique, optional), phone, pinfl (unique, optional), locale, status (`ACTIVE`/`LEFT`), password_hash (null if local login unused), failed_logins, locked_until, external_id | BR-085 |
| **employment** | employee_id, unit_id, position_id, start_date, end_date, is_primary | one open primary per employee; history kept (BR-083) |
| **role_assignment** | employee_id, role (`GIVER`/`EXECUTOR`/`HEAD`/`ADMIN`), scope_unit_id (null = whole organisation), valid_from, valid_to | BR-061, BR-086, BR-088 |

`external_id` columns are unused for now; they exist so an HR sync can be added without a schema change.

### 5.3 Tasks

**task_draft** (author_id, payload jsonb, updated_at) — the wizard's state. Not a task: no number, no status; only the author sees or deletes it (BR-018, BR-034).

**task**

| Column | Notes |
|---|---|
| number | unique; from the template (5.1), issued at send |
| doc_type_id, task_type_id, form_id | fixed after send (BR-017) |
| text, basis_doc_no, basis_doc_date | text or file required (BR-005) |
| custom jsonb | custom field values |
| giver_id | creator; an admin can transfer to another giver |
| distribution | `MAIN_WITH_CO` / `EQUAL`; never changes |
| recurrence | `ONCE`, `DAILY`, `EVERY_N_DAYS`, `WEEKLY`, `MONTHLY`, `PERMANENT` (FR-007; `DAILY` since migration 00010) |
| due_date | null only for `PERMANENT` |
| series_id, series_seq | recurring instances |
| closed_by_main_at | 1-tur: main executor sent the result → co-executor entries read-only (BR-025); cleared on return |
| completed_at, completed_late | set when the last releasable executor is released (BR-033) |
| needs_reassign | an executor left (BR-065) |
| sent_at, version | `version` = optimistic lock |

**task_number_counter** (scope_key, last_no) — `scope_key` is the rendered template without the counter (e.g. `RT-{N}`); row-locked when a number is issued; numbers already taken by hand are stepped over.

**Task status is derived, not stored:**

```
completed_at is not null              → BAJARILGAN
due_date < today (Asia/Tashkent)      → BAJARILMAGAN
otherwise (incl. no due date)         → BAJARILMOQDA
```

A view `task_v` adds `status`, `days_left`, `deadline_group`; lists, dashboard and reports all read it. The installation's time zone is a setting (default Asia/Tashkent).

**task_executor**

| Column | Notes |
|---|---|
| task_id, employee_id | one active row per person per task (BR-011) |
| role | `MAIN`, `CO`, `EQUAL`; exactly one active `MAIN` in 1-tur |
| status | `IN_PROGRESS`, `RESULT_SUBMITTED`, `RETURNED`, `RELEASED`, `REMOVED`; **null for `CO`** |
| unit_id_at_close | frozen at release (BR-064) |
| assigned_at, released_at, removed_at, replaced_by_id | |

**task_entry** — append-only (BR-020).

| Column | Notes |
|---|---|
| task_id, executor_id, author_id, created_at | |
| kind | `RESULT`, `ADDITION`, `CO_COMMENT`, `RETURN`, `SERIES_DECISION` |
| text, stop_series_requested | BR-052 |
| withdrawn_at, withdrawn_by | marked, never deleted (BR-027) |

**attachment** — task_id / entry_id / draft_id (exactly one), file_name, content_type, size, sha256, storage_key, scan_status (`PENDING`/`CLEAN`/`INFECTED`/`SKIPPED`), uploaded_by, uploaded_at, withdrawn_at, withdrawn_by.

### 5.4 Recurring tasks

| Table | Columns |
|---|---|
| **task_series** | giver_id, template (doc type, task type, form, text, custom, distribution), recurrence, interval_days, weekday, month_day, start_date, end_date, status (`ACTIVE`/`STOPPED`), stopped_at, stopped_by |
| **task_series_executor** | series_id, employee_id, role |

### 5.5 History, notifications, audit

| Table | Columns | Notes |
|---|---|---|
| **task_history** | task_id, at, actor_id (null = system), action, executor_id, old_value, new_value, comment | append-only; a DB trigger rejects UPDATE/DELETE (BR-067) |
| **notification** | recipient_id, type (`NTF-01`…`NTF-17`), task_id, payload jsonb, created_at, read_at | in-app; text rendered in the reader's language |
| **notification_delivery** | notification_id, channel (`TELEGRAM`, later `EMAIL`), status, attempts, next_try_at, sent_at, error | outbox, retried with back-off |
| **employee_channel** | employee_id, channel, address (Telegram chat id), linked_at, enabled | |
| **channel_link_code** | employee_id, code_hash, expires_at, used_at | one-time code for linking Telegram |
| **reminder_log** | task_id, executor_id, type, on_date — unique | "once" guarantee for reminders |
| **audit_log** | at, actor_id, action, object_type, object_id, details jsonb, ip | append-only, kept forever |

---

## 6. Rules — where each lives

**Sending a task** (`draft → task`, one transaction): validate BR-005/006/008/009/010/011/012/015 and custom fields → issue number → create task + executors → create series if recurring → history → NTF-01.

**Executor state machine**

| From | Action | By | To | Rule |
|---|---|---|---|---|
| IN_PROGRESS / RETURNED | send result | main / equal executor | RESULT_SUBMITTED | BR-019, BR-021; 1-tur sets `closed_by_main_at` after confirmation (BR-026) |
| RESULT_SUBMITTED | release | giver | RELEASED | BR-022, BR-030 |
| RESULT_SUBMITTED | return with comment | giver | RETURNED | BR-029; 1-tur clears `closed_by_main_at` |
| any except RELEASED | replace | giver | REMOVED (+ new executor) | BR-037 |
| RELEASED | reopen with reason | giver | RESULT_SUBMITTED | BR-035 |

After every action: if all active `MAIN`/`EQUAL` executors are `RELEASED` → set `completed_at`, `completed_late`, freeze `unit_id_at_close`, notify (NTF-06, including co-executors), and for a recurring task create the next instance in the same transaction (BR-051) unless a series stop was approved (BR-053).

**Decided details**
- **Adding executors after send:** 1-tur — only co-executors; 2-tur — equal executors. The distribution type never changes.
- **Replacing an executor on a recurring task** changes this instance only; the response asks whether to update the series too.
- **Reopening a recurring instance** is allowed even though the next instance already exists; the next instance stays.
- **Giver leaves or loses the role:** tasks stay open; any other giver may act; an admin can transfer tasks to a named giver (`POST /admin/tasks/transfer-giver`).
- **Open (decision deferred):** whether a giver may act on tasks created by another giver while both are active, and who receives "result submitted". This is a permission and recipient rule only — it does not affect the schema. Until decided: any giver may act, notification goes to the creator.

**Co-executor:** may add `CO_COMMENT` + files and withdraw own ones while `closed_by_main_at` is null and the task is not completed; never has a status, never released, excluded from percentages (BR-024–027).

**Next due date** (BR-046/047/050/051): previous due + N days / 7 days / next month's day (last day if shorter); if in the past, move to the nearest future date.

**Visibility** — one package builds the SQL condition used by every read path (BR-060):

| Role | Sees tasks where |
|---|---|
| Giver | all (within scope unit if set) |
| Executor | they are an executor (removed ones: read-only history) |
| Head | at least one executor's current unit is inside the head's scope subtree, or in an organisation curated from that subtree (BR-057, BR-078, BR-089) |
| Admin | none (BR-059) |

Entry-level (BR-055, BR-057): a co-executor sees only own entries; equal executors do not see each other's results; a head sees results only of executors inside their scope.

**Response envelope:** the same shape as the team's other services — `{success, timestamp, data, paging, reason, code, totalCount}` — so the frontend handles every API alike. For errors, `code` is stable (business rules use the document's message ids, `MSG-01` …) and `reason` is already translated. Language: a supported `Accept-Language` wins, then the user's saved locale, then `uz`.

---

## 7. Notifications

| Channel | Status | Notes |
|---|---|---|
| In-app | Built | Mandatory for everyone (BR-074). |
| **Telegram** | Built | See below. |
| E-mail | **Deferred** | The document does ask for it — BR-074 and the NTF table list "Tizim, e-mail" — but it is marked [T] (analyst's proposal, not a committee requirement). The channel interface and outbox already support it; only the SMTP adapter is left out. Confirm you are happy to release without it. |

**Telegram bot**
- One bot per installation; the admin enters the bot token in settings.
- **Linking:** the user opens "Telegram" in their profile → the system shows a link `t.me/<bot>?start=<one-time code>` → the user presses Start in Telegram → the bot receives the code and stores the chat id. Unlink from the profile or by `/stop` in the bot.
- **Receiving updates by long polling**, not webhook, so the installation does not need a public address — only outbound access to `api.telegram.org` (optional proxy setting).
- **What is sent:** the notice (number, deadline) and a link to the task, never the task text, because messages leave the buyer's network and task content is encrypted ([data-encryption.md](data-encryption.md), D36). `telegram.detail_level` (`MINIMAL` / `FULL`) is still accepted but has no effect.
- Messages in the user's language; a link opens the task card.
- A dismissed employee's link is disabled automatically.

**Reminder set** (all at `reminder.time`, default 09:00)

| Type | When | To |
|---|---|---|
| NTF-08 | 3 days before due | unreleased executors |
| NTF-09 | 1 day before due | unreleased executors |
| **NTF-17 (new)** | **on the due day** | unreleased executors |
| NTF-10 | first 00:00 after due | unreleased executors + giver |
| NTF-11 | daily while overdue | as `reminder.late_recipients`: executor; daily digest to giver; daily digest to heads of the vertical |

Users cannot switch reminders off (BR-044); linking Telegram is optional per user.

---

## 8. API (`/api/v1`)

**Auth**
- `GET /auth/providers` — enabled providers for the login page
- `POST /auth/login` — local login
- `GET /auth/login/{provider}` → redirect · `GET|POST /auth/callback/{provider}`
- `POST /auth/logout` · `GET /me` — profile, roles with scopes, locale, allowed menu
- `PATCH /me` — locale · `POST /me/telegram/link` → one-time link · `DELETE /me/telegram`

**Public**
- `GET /public/branding` — system name, logo (for the login page)

**Admin**
- `GET|POST /admin/auth-providers`, `PATCH|DELETE /admin/auth-providers/{id}`
- `GET /settings` · `PUT /settings/{key}` · `POST /settings/branding/logo`
- `POST /settings/number-template/preview` — shows the next number for a template
- `GET|POST /custom-fields`, `PATCH|DELETE /custom-fields/{id}` (delete only if unused)
- `GET|POST /references/{kind}`, `PATCH|DELETE /references/{kind}/{id}` (delete only if unused)
- `GET /audit-log`
- `POST /admin/tasks/transfer-giver`

**Organisation** (read: giver, head, admin; write: admin)
- `GET|POST /organizations`, `PATCH /organizations/{id}`
- `GET /org-units?organizationId=` (tree) · `POST /org-units` · `PATCH /org-units/{id}` · `POST /org-units/{id}/move`
- `GET /org-units/{id}/employees?recursive=true` (BR-013)
- `GET|POST /positions`, `PATCH /positions/{id}`
- `GET|POST /employees`, `GET|PATCH /employees/{id}`
- `POST /employees/{id}/employments` · `PATCH /employments/{id}`
- `POST /employees/{id}/roles` · `DELETE /role-assignments/{id}`
- `GET|POST|DELETE /employees/{id}/identities` · `GET /employees/{id}/sessions` · `POST /employees/{id}/sessions/revoke`
- `POST /employees/{id}/dismiss` (BR-065)

**Task form metadata**
- `GET /task-form` — active references + active custom fields, in one call, for the wizard and filters

**Drafts** (giver)
- `GET|POST /task-drafts` · `PUT|DELETE /task-drafts/{id}`
- `GET /task-numbers/preview?docType=`
- `POST /task-drafts/{id}/send`

**Tasks — read**
- `GET /tasks?status=&deadlineGroup=&docType=&taskType=&form=&unitId=&executorId=&from=&to=&q=&needsReassign=&cf.<code>=&page=&size=&sort=`
- `GET /tasks/{id}` — card, executors, custom fields, allowed actions for the current user
- `GET /tasks/{id}/entries` · `/files` · `/history`

**Tasks — executor**
- `POST /tasks/{id}/result` — `{text, fileIds, stopSeries, confirmClose}`
- `POST /tasks/{id}/entries` — additional note or co-executor comment
- `DELETE /tasks/{id}/entries/{entryId}` — withdraw (marked, not deleted)

**Tasks — giver**
- `POST /tasks/{id}/executors/{executorId}/release` · `/return` · `/replace`
- `POST /tasks/{id}/executors` — add
- `PATCH /tasks/{id}/due-date` · `PATCH /tasks/{id}/number`
- `POST /tasks/{id}/reopen` · `POST /tasks/{id}/series-decision`

**Series** — `GET /series` · `GET|PATCH /series/{id}` · `POST /series/{id}/stop`

**Files** — `POST /files` (multipart) → id · `GET /files/{id}/download`

**Dashboard** — `GET /dashboard/summary` · `/overdue-by-form` · `/by-unit?parentId=` · `/by-executor` · `/lists?group=near|today|overdue`

**Reports** — `GET /reports/tasks.xlsx` · `GET /reports/svod?groupBy=` · `GET /reports/svod.xlsx`

**Notifications** — `GET /notifications` · `/unread-count` · `POST /notifications/{id}/read` · `/read-all`

Everything outside `/api/` serves the embedded frontend.

---

## 9. Background jobs

Installation time zone; each job takes a PostgreSQL advisory lock so it runs once even if instances are added later.

| When | Job | Output |
|---|---|---|
| 00:00 daily | tasks whose due date was yesterday, not completed | history "Bajarilmoqda → Bajarilmagan", NTF-10 once |
| `reminder.time` daily | 3-day, 1-day, due-day, overdue reminders; giver digest | NTF-08, 09, 17, 11 |
| every 10 s | outbox | sends pending deliveries (Telegram), retries with back-off |
| continuous | Telegram long polling | handles `/start <code>` and `/stop` |
| on upload | virus scan (if ClamAV configured) | `scan_status` |
| hourly | expired sessions and link codes | cleanup |

---

## 10. Migrations (goose)

| File | Content |
|---|---|
| `00001_references_settings.sql` | reference_item, system_setting, custom_field |
| `00002_organisation_auth.sql` | organization, org_unit, closure, position, employee, employment, role_assignment, auth_provider, employee_identity, auth_session |
| `00003_tasks.sql` | task_draft, task, task_number_counter, task_executor, task_entry, view `task_v` |
| `00004_series.sql` | task_series, task_series_executor |
| `00005_files.sql` | attachment |
| `00006_history_notifications_audit.sql` | task_history, notification, delivery, employee_channel, channel_link_code, reminder_log, audit_log, append-only triggers |
| `00007_seed_defaults.sql` | default settings, local auth provider |

**First administrator** is not seeded in SQL: the service creates it on start from `EDO_ADMIN_LOGIN` / `EDO_ADMIN_PASSWORD`, only while no active administrator exists.

**Buyer-specific seed data is not in the product migrations.** The committee's references (RT/IF, IT/Umumiy/Master-reja, four forms), structure (Sxema 2) and UrbanLab SSO provider are loaded from a separate per-buyer seed script, so another buyer starts clean. Demo data loads only in the dev profile.

---

## 11. Open questions

| # | Question | Blocks |
|---|---|---|
| 1 | **Givers acting on each other's tasks / who gets "result submitted"** — deferred by you. Interim rule in section 6. | Nothing |
| 2 | **UrbanLab SSO registration** — we need a `client_id`/`client_secret` for EDO and our callback URL allowed in that SSO. Also confirm every EDO user has a PINFL there, including staff of subordinate organisations. | SSO adapter testing |
| 4 | **E-mail** — the document lists it (BR-074, marked [T]). Release without it? | Nothing |
| 5 | **Custom fields scope** — task-level only, filled by the giver, fixed after send (section 5.1). Enough for the first version? | First migration |
| 6 | **Telegram content** — default sends only number, deadline and link. Is sending task text acceptable for the committee? | Nothing (setting) |
| 7 | **Kubernetes** — plain manifests or a Helm chart for buyers who use it? | Packaging |
| 8 | **Spec conflicts in v1.5** (section 12) — confirm the assumptions or raise them with the analyst. | Rules |

---

## 12. Places where v1.5 contradicts itself — backend assumption

| # | Conflict | Assumption |
|---|---|---|
| 1 | FR-003 gives the number on save; BR-034 says a draft is not a task | Number issued at **send**; drafts show a preview. |
| 2 | Co-executor "Yechilgan (avtomatik)" still in 11.2, NTF-05, BR-030, Sxema 8/9 | Follow BR-024–027: no status, never released. |
| 3 | Returning a 1-tur result: are co-executors unlocked? | Yes. |
| 4 | Series stop: 8.1 vs FR-015/BR-054 | Giver can stop directly; an executor's request needs giver approval. |
| 5 | Svod grouping lists differ (7.3, BR-062, FR-036) | Union: executor, unit, organisation, doc type, task type, form, status, due month. |
| 6 | BR-068 pairs vs BR-090 "task counted once per unit" | Replaced (Dec 2026): every figure counts pairs — a 1-tur task once for its main executor, a 2-tur task once per equal executor, co-executors never — so all totals agree (`dashboard.Pairs`). |

---

## 13. Build order (after approval)

1. Skeleton: project, compose, migrations, config, i18n, sessions, local login, `/me`. **Done** — see `edo-backend/README.md`.
2. SSO: provider registry, OIDC, UrbanLab adapter. **Done** — tested against fake providers that speak the real protocols; not yet against Keycloak or the real UrbanLab SSO.
3. References, custom fields, number template, organisation CRUD. **Done** — endpoint list in `edo-backend/README.md`.
4. Drafts → send → list and card, with visibility. **Done.**
5. Executor and giver actions, history, in-app notifications. **← prototype fully backed here** **Done.**
6. Recurring series, reminder jobs, Telegram bot. **Done** — Telegram tested against a fake Bot API, not the real one.
7. Dashboard, Excel export, svod. **Done.**
8. Files with scanning, audit log screens, branding. **Done.**

Each step ships with tests for its rules; section 5.2 of the requirements (status examples) becomes the first test suite.
