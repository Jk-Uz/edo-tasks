# EDO Topshiriqlar — backend

Go service for the task-control module. Specification: [../docs/backend-design.md](../docs/backend-design.md).

## What exists (build step 1)

- Project skeleton: config, logging, router, JSON envelope, three interface languages (`uz`, `uz-Cyrl`, `ru`).
- Full database schema as goose migrations (`internal/migrations/sql`), applied on start.
- Sign-in with login and password, server-side sessions in an HttpOnly cookie, lockout after failed attempts, audit log.
- Endpoints: `GET /healthz`, `GET /api/v1/auth/providers`, `POST /api/v1/auth/login`, `POST /api/v1/auth/logout`, `GET /api/v1/me`.

## What exists (build step 2 — SSO)

- Sign-in through outside providers: OpenID Connect (Okta, Keycloak, Entra, …) and the UrbanLab SSO adapter (`urbansso`).
- `GET /api/v1/auth/login/{provider}?returnTo=/path` sends the browser to the provider; the provider returns it to `/api/v1/auth/callback/{provider}`, which opens our session and redirects to `returnTo`, or to `/login?error=<code>` on failure.
- The person is matched to an employee through a linked account, or on first sign-in by PINFL or verified e-mail when the provider's `auto_link` setting allows it. Nobody is created automatically.
- Administrator API `GET|POST /api/v1/admin/auth-providers/`, `PATCH|DELETE /api/v1/admin/auth-providers/{id}`. Client secrets are stored encrypted and never returned.
- Requires `EDO_PUBLIC_URL` (the address users open) and `EDO_SECRET_KEY` (`openssl rand -base64 32`). Without the key the service runs with local login only.

### Adding the UrbanLab SSO

As an administrator, `POST /api/v1/admin/auth-providers/`:

```json
{
  "code": "urban",
  "type": "CUSTOM",
  "displayName": {"uz": "E-imzo orqali kirish", "ru": "Вход через E-imzo"},
  "config": {
    "driver": "urbansso",
    "authorize_uri": "https://.../user-api/v1/oauth/authorize",
    "token_uri": "https://.../user-api/v1/oauth/token",
    "account_uri": "https://.../user-api/oauth/account",
    "logout_uri": "https://.../user-api/logout-application",
    "client_id": "...",
    "client_secret": "...",
    "auto_link": "pinfl"
  }
}
```

The answer contains `callbackUrl` — register it at the SSO as the redirect address for this client.

### Adding another non-standard SSO

Implement `provider.Provider` in `internal/auth/provider` and call `provider.Register("name", factory)` in `init` — see `urbansso.go`.

## What exists (build step 3 — administration)

All under `/api/v1`. Reading: as noted; changing: administrators only. Every change is written to the audit log.

| Area | Endpoints | Notes |
|---|---|---|
| References | `GET|POST /references/{list}/`, `PATCH|DELETE /references/{list}/{id}` | Lists: `doc-types`, `task-types`, `task-forms`, `org-types`, `unit-types`. Any signed-in user reads. A used value can only be made inactive. `?all=true` (admin) includes inactive values. |
| Settings | `GET /settings/`, `PUT /settings/{key}`, `POST /settings/number-template/preview`, `GET /public/branding` | Each key is validated; branding is public for the login page. |
| Custom fields | `GET|POST /custom-fields/`, `PATCH|DELETE /custom-fields/{id}` | Types: TEXT, LONG_TEXT, NUMBER, DATE, BOOLEAN, SELECT, MULTI_SELECT. Code and type are fixed after creation. |
| Task form | `GET /task-form` | Active references and custom fields in one call. |
| Organisations | `GET|POST /organizations`, `PATCH /organizations/{id}` | One main organisation; a subordinate one needs a curator unit. |
| Units | `GET /org-units?organizationId=`, `POST /org-units`, `PATCH /org-units/{id}`, `POST /org-units/{id}/move`, `GET /org-units/{id}/employees?recursive=true` | Flat list with `parentId` and `depth`. |
| Positions | `GET|POST /positions`, `PATCH|DELETE /positions/{id}` | |
| Starting structure (FR-045) | `GET /structure-import`, `GET /structure-import/template.xlsx`, `POST /structure-import?dryRun=true` | Administrators. One-time load from Excel while no organisation exists: sheets `types`, `positions`, `organizations`, `units` (the template's first sheet explains them). `dryRun` only checks and returns every problem with sheet, row and column plus a preview of the tree; without it the file is loaded in one transaction, and only if it has no problems. Afterwards `409`. Unit keys are kept in `org_unit.external_id`. |
| Employees | `GET /employees?q=&unitId=&status=&page=&size=`, `GET|PATCH /employees/{id}`, `POST /employees` | Task givers, heads and administrators read. `q`: every word must match the name, login, PINFL, or the position, unit or organisation (name or code) of a current workplace, in any language and any alphabet (FR-004). Rows carry `organizationName`. |
| Employee actions | `POST /employees/{id}/password`, `/sessions/revoke`, `/dismiss`, `/employments`, `/roles`, `/identities`; `PATCH /employments/{id}`; `DELETE /role-assignments/{id}`, `/identities/{id}` | |

Task number template tokens: `{DOC}`, `{YYYY}`, `{YY}`, `{MM}` and one counter `{NNNN}` (1–9 digits). The counter restarts whenever the rest of the number changes. A document type may override the installation's template.

## What exists (build step 4 — tasks: send and read)

| Endpoints | Who | Notes |
|---|---|---|
| `POST /tasks` | task giver | Sends a task: all rules checked, number issued, executors notified, in one transaction. |
| `GET /task-numbers/preview?docTypeId=` | task giver | The number the next task would get. |
| `GET|POST /task-drafts`, `GET|PUT|DELETE /task-drafts/{id}`, `POST /task-drafts/{id}/send` | task giver | A draft is private to its author and is not a task. |
| `GET /tasks` | everyone | Only tasks the reader may see. Filters: `status`, `deadlineGroup`, `docType`, `taskType`, `form`, `unitId`, `executorId`, `giverId`, `from`, `to`, `q`, `mine`, `needsReassign`, `awaitingReview` (a result waits for the giver; rows carry `awaitingReview` counts for givers), `cf.<code>`; `sort`, `page`, `size`. |
| `GET /tasks/{id}`, `GET /tasks/{id}/history` | everyone | Outside the reader's visibility: 403 `MSG-12`, written to the audit log. |

Who sees a task is decided in one place, `internal/access`: executors see their own tasks; a task giver or head without a scope sees all; a head with a scope unit sees tasks with an executor in that unit, below it, or in an organisation it curates; an administrator sees none.

Until file storage exists (step 8) a task must have text; "text or file" comes with files.

## What exists (build step 5 — working on a task)

Every action answers with the updated task card. The card lists the actions the reader may take now (`actions`, and `actions` on each executor), so the client shows only buttons that will work.

| Endpoint | Who | Body |
|---|---|---|
| `POST /tasks/{id}/result` | main or equal executor | `text`, `stopSeries`, `confirmClose` (main executor: first call answers 409 `MSG-09`, repeat with `confirmClose: true`), `confirmStop` (with `stopSeries`: first call answers 409 `MSG-19`, repeat with `confirmStop: true`) |
| `POST /tasks/{id}/entries` | executor | `text` — a note, or a co-executor's comment |
| `DELETE /tasks/{id}/entries/{entryId}` | co-executor | takes back own comment (marked, not deleted) |
| `GET /tasks/{id}/entries` | anyone who sees the task | each reader gets only what they may read |
| `POST /tasks/{id}/executors/{executorId}/release` | task giver | |
| `POST /tasks/{id}/executors/{executorId}/return` | task giver | `comment` |
| `POST /tasks/{id}/executors/{executorId}/replace` | task giver | `employeeId`, `reason` |
| `POST /tasks/{id}/executors/{executorId}/make-main` | task giver | 1-tur: a co-executor becomes the main executor in place (keeps their entries); the previous main executor becomes a co-executor, or is taken off if they have left. `reason`, `updateSeries` |
| `POST /tasks/{id}/executors` | task giver | `employeeId`, `reason` — co-executor in 1-tur, equal executor in 2-tur |
| `PATCH /tasks/{id}/due-date` | task giver | `dueDate`, `reason` |
| `PATCH /tasks/{id}/number` | task giver | `number`, `reason` |
| `POST /tasks/{id}/reopen` | task giver | `reason` |
| `GET /notifications/?unread=true`, `GET /notifications/unread-count`, `POST /notifications/{id}/read`, `POST /notifications/read-all` | everyone | own notifications, text in the reader's language |

## What exists (build step 6 — recurring tasks, reminders, Telegram)

**Recurring tasks** (FR-007). `recurrence`: `ONCE` (needs `dueDate`), `DAILY`, `EVERY_N_DAYS` (`intervalDays`), `WEEKLY` (`weekday`, 1 = Monday), `MONTHLY` (`monthDay` 1–31; the month's last day when it is shorter, and back to the chosen day the month after), `PERMANENT` (no deadline). A recurring task takes `startDate` (default today, not in the past) and `endDate`; its first deadline is the first date from the start that fits the rule — or `dueDate`, if given, which must fit it. Releasing the last executor of an instance creates the next instance in the same transaction: one period after the previous deadline, moved forward past periods that are already gone. Executors come from the series, so a one-off replacement on one instance does not carry over unless the request says `updateSeries: true`.

| Endpoint | Who | Notes |
|---|---|---|
| `POST /tasks/{id}/executors/{executorId}/series-decision` | task giver | `approve`, `comment` — answers an executor's "take off control for good" request; a rejection needs a comment |
| `GET /series?status=`, `GET /series/{id}` | task giver | |
| `PATCH /series/{id}` | task giver | `endDate` (null clears) |
| `POST /series/{id}/stop` | task giver | `reason` |

**Scheduled jobs** (`internal/job`, on by default; `JOBS_ENABLED=false` turns them off). Each is safe to run twice.

| Job | When | What |
|---|---|---|
| Overdue | every tick | history line and NTF-10 once per missed deadline |
| Reminders | after `reminder.time` | NTF-08 (3 days), NTF-09 (1 day), NTF-17 (deadline day), NTF-11 (overdue, every `reminder.late_interval_days`, if `reminder.late_recipients` has `EXECUTORS`) to executors who still owe a result; the ones before the deadline cannot be switched off (BR-044) |
| Late digest | after `reminder.time` | one notice a day with the number of overdue tasks: to each giver (`GIVER`) and, with `HEADS`, to each head for their vertical (all tasks for a head without a scope); one digest per person, each task counted once. Recipients: setting `reminder.late_recipients` (FR-033), default `["EXECUTORS", "GIVER"]` |
| Cleanup | every tick | long-expired sessions, stale link codes |

**Telegram.** The administrator stores the bot token (`PUT /settings/telegram.bot_token`, kept encrypted — needs `EDO_SECRET_KEY`) and sets `telegram.enabled`. A person links their chat with `POST /me/telegram/link` (a one-time `t.me` link), checks with `GET /me/telegram/`, unlinks with `DELETE /me/telegram/` or `/stop` in the bot. The bot uses long polling, so only outbound access to the Bot API is needed (`TELEGRAM_API_URL` to go through a proxy). Messages carry the notice and a link only, never the task text (task content is encrypted, [../docs/data-encryption.md](../docs/data-encryption.md) D36); `telegram.detail_level` is still accepted but has no effect.

**Name by PINFL.** `GET /employees/lookup?pinfl=` asks the state population register — the one urban-dashboard-api reads for `/api/exchange/fiz-own` — for the person's name, so the staff form fills Ф.И.О. by itself. EDO logs in at `reestr-user-api` (`REESTR_LOGIN_URL`) with `REESTR_USERNAME` / `REESTR_PASSWORD` (the same account as `api.fizOwn` in urban-dashboard-api) and reads `reestr-indv-admin-api` (`REESTR_SERVICE_URL`); the token is kept until the register refuses it. With the register on, `POST /employees` and `PATCH /employees/{id}` ignore a sent `fullName` and save the register's name for the PINFL (`docs/pinfl-lookup.md`). Without the username and password the lookup answers 503 `PINFL-LOOKUP-OFF` and the name is typed by hand. On staging the deploy passes the GitLab CI/CD variables `EDO_STG_REESTR_USERNAME` and `EDO_STG_REESTR_PASSWORD`. Only the name and birth date are used; the register's answer (passport, address, contacts) is neither logged nor stored. Every lookup goes to the audit log (`PINFL_LOOKUP`, PINFL masked).

## What exists (build step 7 — dashboard and reports)

All take the same filter as `GET /tasks` (now also `sentFrom`/`sentTo` for the period and `responsible=true` to leave co-executors out of the executor and unit filters), so a number always equals the rows of the list it opens.

| Endpoint | Who | What |
|---|---|---|
| `GET /dashboard/summary` | everyone | total, done (with late and %), in progress, near, today, overdue — tasks counted once |
| `GET /dashboard/overdue-by-form` | everyone | overdue tasks per form |
| `GET /dashboard/by-executor?size=10` | everyone (own visibility) | task–executor pairs, co-executors left out; a scoped head or giver sees only executors in their vertical (BR-057), an executor only themselves |
| `GET /dashboard/by-unit?parentId=` | everyone (own visibility) | one level of the structure, a task once per unit; a subordinate organisation sits under its curator; with `parentId`, also the people of that unit; same vertical rule as by-executor, also for the svod's executor/unit/organisation groupings |
| `GET /reports/tasks.xlsx` | everyone | the list as Excel, one row per executor; result comments only where the reader may read them |
| `GET /reports/svod?groupBy=a,b`, `GET /reports/svod.xlsx` | task givers, heads | counts grouped by one or two of `executor, unit, organization, docType, taskType, form, status, month`, with subtotals and a grand total equal to the dashboard's; the file is laid out for A4 |

Downloads may name their language with `?lang=` (a download carries no language header).

## What exists (build step 8 — files, logo, audit log)

| Endpoint | Who | What |
|---|---|---|
| `POST /files` (multipart, field `file`) | everyone | uploads a file not yet attached; refused with `MSG-08` for a type or size the settings don't allow, or a virus |
| `GET /files/{id}/download` | per file | a task's file: whoever sees the task; a file on a result or comment: whoever may read that entry; a withdrawn file: its author and givers; an unattached one: its uploader. Every download and refusal is audited. |
| `fileIds` on `POST /tasks`, drafts, `POST /tasks/{id}/result`, `POST /tasks/{id}/entries` | | attaches uploads; a task may be just a file (BR-005), a result too (BR-019) |
| `DELETE /tasks/{id}/files/{fileId}` | co-executor | takes back a file of their own comment while the task is open |
| `POST|DELETE /settings/branding/logo`, `GET /public/logo` | admin / public | the logo (PNG, JPG, WEBP, up to 2 MB) |
| `GET /audit-log?action=&actorId=&from=&to=`, `GET /audit-log/actions` | admin | the audit log, newest first |

Files are kept in RustFS (S3-compatible) on Production, Staging and the local compose stand, or in a directory for `go run` without settings (`FILES_STORAGE=filesystem`, `FILES_PATH`, default `data/files`).

**RustFS and permissions.** The bucket is private and only the backend talks to it; the browser always downloads through `GET /files/{id}/download`, where the backend decides who may see the file (table above), so there are no S3 users per employee and no presigned links. The backend uses its own RustFS user, never the root key, with [deploy/rustfs/edo-policy.json](deploy/rustfs/edo-policy.json): get, put and delete objects under `urbanlab-edo-files/edo/*` and list the bucket (for the check at start) — nothing else. [deploy/rustfs/setup.sh](deploy/rustfs/setup.sh) creates the bucket, the policy and the user with `mc` (the compose stand runs it as `rustfs-setup`); on a server run it once with the root key, or do the same in the RustFS console (Users, Policies). Settings: `S3_ENDPOINT` (e.g. `http://rustfs:9000`), `S3_ACCESS_KEY`, `S3_SECRET_KEY`, `S3_BUCKET` (default `urbanlab-edo-files`), `S3_PREFIX` (default `edo`), `S3_PATH_STYLE` (default `true`). The server does not start if the bucket is missing or the key may not use it.

With `CLAMAV_ADDR=host:3310` every upload is scanned; if the scanner is down the file waits, cannot be downloaded, and is scanned again by the job runner. A recurring task's basis files go to every instance. Uploads never attached are removed after a day.

Not built yet: SAML2, e-mail.

## Run locally

Needs Go 1.26+ and PostgreSQL 18.

```
# database "edo" owned by user "edo" must exist
export EDO_DATA_MASTER_KEY=$(openssl rand -hex 32)   # once; keep it, see below
DB_PASSWORD=...  EDO_ADMIN_LOGIN=admin  EDO_ADMIN_PASSWORD=...  AUTH_COOKIE_SECURE=false  go run ./cmd/server
```

**Encryption.** Task content (texts, results, comments, files, custom values, drafts, history) is stored encrypted ([../docs/data-encryption.md](../docs/data-encryption.md)). The server and `cmd/devseed` need `EDO_DATA_MASTER_KEY`: 32 random bytes, base64 or 64 hex digits; how to make and set the keys: [deploy/MASTER-KEYS.md](deploy/MASTER-KEYS.md). It is never in the configuration files. The first start makes the data keys and wraps them with it; later starts refuse a missing or different key. Losing it loses the data of that database, so keep the key of a local database next to its password. A database that holds content from before encryption is converted at the first start (log line `crypt: conversion finished`). The integration tests make their own keys.

Or with Docker: copy `deploy/.env.example` to `deploy/.env`, set the passwords, then

```
docker compose -f deploy/docker-compose.yml --env-file deploy/.env up --build
```

The first administrator is created from `EDO_ADMIN_LOGIN` / `EDO_ADMIN_PASSWORD` only while the installation has no administrator; remove the variables afterwards.

## Demo data

For development and demos, on an empty database:

```
DEMO_PASSWORD=...  EDO_ADMIN_LOGIN=admin  EDO_ADMIN_PASSWORD=...  go run ./cmd/devseed
```

It uses the same configuration as the server and creates the Committee's structure with two subordinate organisations, 21 people in every role, the reference lists, two custom fields (importance, region), two drafts, and 38 tasks covering every state: near the deadline, due today, overdue, returned, closed by the main executor, completed on time and late, reopened, permanent, daily, weekly with three past instances, monthly on the 31st, and a series waiting for the giver's decision. Some carry real files (a protocol PDF as a basis document, Excel tables with a result and a comment). Tasks go through the real services; older ones are then moved back in time as a whole, and the deadline jobs run once at the end so notifications are there. Every demo person gets `DEMO_PASSWORD`. It refuses a database that already has an organisation.

| Login | Role | What they show |
|---|---|---|
| `admin` | administrator (`EDO_ADMIN_PASSWORD`) | administration; sees no tasks (BR-059) |
| `yusupova`, `xolmatova` | task givers | everything; drafts, series, svod |
| `rasulova` | task giver limited to the third vertical | only tasks that reach that vertical |
| `rais` | chairman (head without a scope) | everything, read-only |
| `saidov`, `hasanov`, `ismoilov` | deputies (heads of a vertical) | their vertical only |
| `abdullayev`, `holiqov` | department heads who are also executors | their department, and their own tasks |
| `karimov`, `nazarova`, `umarov`, … | executors | their own tasks |
| `sobirov`, `mirzayeva` | executors in subordinate organisations | their own tasks |
| `toshmatov` | dismissed | cannot sign in; his 1-tur task needs a new main executor |

## Configuration

`configs/application.yml`; every `${NAME:default}` can be overridden by an environment variable.
`APP_PROFILE=Staging` lays `configs/application-Staging.yml` over the base file. `CONFIG_DIR` changes the directory.
`APP_PROFILE=Production` lays `configs/application-Production.yml` over it instead.

## Deploy

GitLab CI (`.gitlab-ci.yml`), as urban-concil-application-api:

| Branch | Stage | Server | Port | Database / schema |
|---|---|---|---|---|
| `master` | STAGING, automatic | 172.24.60.33 | 10021 | `council_applications_db` on 172.24.61.11, schema `edo` |
| `production` | LIVE, by hand | 172.24.55.238 | 10024 (`EDO_PROD_PORT`) | `qurilish_obj_db` on 172.24.53.248:5432 (the urban project's database), schema `urbanlab_edo` |

The schema and its goose history (`<schema>.goose_db_version`) are created on the first start; other services' tables (the council service on staging, the urban services on production) are not touched.

Production, like staging, keeps every setting in its yml: `configs/application-Production.yml` holds the database login, the secret key, the SSO client secret and redirect, the first administrator, the population register account and the RustFS key. The production deploy passes no variable but `EDO_PROD_PORT` (host port, default 10024), because an empty variable would override a value in the yml. Values marked `TODO: fill in` there must be set before the first LIVE deploy.

Task files and the logo are kept in RustFS, so the services have no volume. Staging's RustFS address (`http://172.24.60.83:9000`), bucket and key are defaults in `configs/application-Staging.yml`, like its database login; the staging deploy passes no `S3_*`, because an empty variable would override them. Staging shares the escrow project's bucket `escrow-files` and its key (user `escrow-user`, policy `escrow-files-ew`); edo's files are under `edo/` there. Production has its own bucket `urbanlab-edo-files` and a key with [deploy/rustfs/edo-policy.json](deploy/rustfs/edo-policy.json), which covers `urbanlab-edo-files/edo/*`: changing `S3_BUCKET` or `S3_PREFIX` there needs the same change in the policy.

## Migrations

Plain SQL in `internal/migrations/sql/NNNNN_name.sql` with `-- +goose Up` / `-- +goose Down`, compiled into the binary.
Never edit a released migration — add a new file.

- Default: the server applies pending migrations on start.
- By hand: set `MIGRATIONS_AUTO=false` and use `go run ./cmd/migrator up | status | down`. The server then refuses to start on a schema that is behind.

## Tests

```
go test ./...
```

Database tests need a PostgreSQL 18 and are skipped without it:

```
EDO_TEST_DATABASE_URL="postgres://edo@127.0.0.1:5432/postgres?sslmode=disable" go test ./...
```

Each run creates and drops its own schema, so it is safe to point at a development database.

Load check (FR-054: search and filters on 10 000 tasks under 3 seconds). It seeds 10 000 tasks, times the list, dashboard, svod and export as a giver, the chairman, a scoped head and an executor, and fails if any call takes 3 seconds or more:

```
EDO_PERF=1 EDO_TEST_DATABASE_URL=... go test ./internal/server -run TestListPerformance -v
```

On a developer laptop the slowest call is about 1.1 s (a scoped head filtering by unit); most take 10–550 ms.
