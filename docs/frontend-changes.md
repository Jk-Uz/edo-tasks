# Frontend changes — December 2026

What the frontend has to know about the latest backend changes, and what the frontend in `edo-frontend` already does for them. Every endpoint is under `/api/v1`; full field lists are in [api-reference.md](api-reference.md).

| # | Change | Backend on staging | Frontend |
|---|---|---|---|
| 1 | [Employees: PINFL required, shown masked](#1-employees-pinfl-required-shown-masked) | already in place | `employees.tsx` (local) |
| 1a | [Employees: name filled in from the PINFL](#1a-employees-name-filled-in-from-the-pinfl) | pushed; needs the register account | `employees.tsx` (local) |
| 2 | [Employees: people who left are in no list](#2-employees-people-who-left-are-in-no-list) | `650cda0` | `employees.tsx` (local) |
| 3 | [Task card: the recurring rule (`series`)](#3-task-card-the-recurring-rule-series) | `bed2218` | not used yet |
| 4 | [Svod and dashboard count co-executors](#4-svod-and-dashboard-count-co-executors) | `f32627f` | `overview.tsx` (local) |
| 5 | [Svod table by organisation](#5-svod-table-by-organisation) | `a67feca` | see [svod-table.md](svod-table.md) |
| 12 | [One counting rule everywhere: main executor, or each equal executor](#12-one-counting-rule-everywhere-main-executor-or-each-equal-executor) | this change | dashboard links |

---

## 1. Employees: PINFL required, shown masked

### Rules (server)

- `POST /employees`: `pinfl`, `unitId` (and `userRoles` when roles are not taken from urban.uz) are required, and `fullName` when the population register is off. Without one → `400 ERR-VALIDATION` "fullName, pinfl and unitId are required".
- `phone` is **optional**: left out, `null` or `""` → no phone. On `PATCH`, `""` clears it. The form's phone field is no longer `required`.
- `pinfl` must be exactly 14 digits → otherwise `400` "pinfl must be 14 digits". Spaces around it are trimmed.
- `PATCH /employees/{id}` with `pinfl: ""` → `400` "pinfl is required" (it cannot be cleared).
- A PINFL already used by another employee → `400` "pinfl is already used by another employee".
- The PINFL is also the person's login (hidden) and how urban.uz sign-in finds them.

### Form (`EmployeeForm`)

| What | How |
|---|---|
| Label | `ЖШШИР` with a red `*` (`<b className="t-bad">*</b>`) |
| Input | `required`, `inputMode="numeric"`, `pattern="\d{14}"`, `maxLength={14}`, classes `inp num tracking-widest` |
| Mask | placeholder `______________` (14 cells) |
| Typing | non-digits are dropped, cut at 14: `value.replace(/\D/g, '').slice(0, 14)` |
| Counter | under the input: `14 та рақам · 9/14`; red (`t-bad`) while 1–13 digits, grey (`muted`) when empty or complete |
| Submit | the browser blocks the form until there are 14 digits |

### Display

Masking: the first 4 and the last 4 digits stay, the middle 6 become `•`.

```ts
const maskPinfl = (p: string | null) =>
  p && p.length > 8 ? `${p.slice(0, 4)}${'•'.repeat(p.length - 8)}${p.slice(-4)}` : (p ?? '')
// "31207850120012" → "3120••••••0012"
```

| Where | What is shown |
|---|---|
| Employee list, column «Ф.И.О.» | name, then on a second line in grey: `ЖШШИР: 3120••••••0012`. A person without a PINFL keeps the «SSO орқали кира олмайди» pill instead |
| Employee page, «ЖШШИР» | `3120••••••0012` and a link button «Кўрсатиш» that shows the full PINFL; it turns into «Яшириш» |
| Edit form | the full PINFL (the admin is editing it) |

The API still returns the full `pinfl`; masking is display only.

New i18n keys (`admin.emp.*`):

| Key | uz-Cyrl | uz | ru |
|---|---|---|---|
| `showPinfl` | Кўрсатиш | Ko'rsatish | Показать |
| `hidePinfl` | Яшириш | Yashirish | Скрыть |

---

## 1a. Employees: name filled in from the PINFL

`GET /employees/lookup?pinfl=31207850120012` (admin only) returns the name the state population register has. EDO asks the register itself (the same one urban-dashboard-api uses for `/api/exchange/fiz-own`), not urban-dashboard-api.

```json
{ "pinfl": "31207850120012", "fullName": "ABDURAXIMOV MUXAMMADYUSUF MAXAMMATJON O'G'LI",
  "fullNameRu": "АБДУРАХИМОВ МУХАММАДЮСУФ МАХАММАТЖОН УГЛИ", "lastName": "ABDURAXIMOV",
  "firstName": "MUXAMMADYUSUF", "middleName": "MAXAMMATJON O'G'LI", "birthDate": "1985-07-12",
  "employee": null }
```

| Answer | Form shows (under the PINFL) |
|---|---|
| while asking | «Аҳоли реестридан қидирилмоқда…» (grey) |
| 200, `employee: null` | «Реестрда: ABDURAXIMOV …» (green); Ф.И.О. is filled in |
| 200, `employee: {…}` | «Бу ЖШШИР ходимга берилган: Karimov A.» (red); saving would fail |
| 404 `PINFL-NOT-FOUND` | the server's message (amber); Ф.И.О. typed by hand |
| 502 `PINFL-LOOKUP-FAILED`, 503 `PINFL-LOOKUP-OFF` | the server's message (amber); Ф.И.О. typed by hand |

Rules in `EmployeeForm`:

- The PINFL field is now **first**, above Ф.И.О.
- The lookup runs when the PINFL has 14 digits and differs from the person's saved one (so opening the edit form does not look anyone up). React Query key `['admin', 'pinfl-lookup', pinfl]`, no retry, cached 10 minutes.
- The name found fills Ф.И.О. and locks it (`readOnly`), with «Ф.И.О. аҳоли реестридан олинади» under it. With the register on, the server ignores `fullName` on create and update and saves the register's name for the PINFL ([pinfl-lookup.md](pinfl-lookup.md)); with it off (503) Ф.И.О. is typed by hand.
- `employee` equal to the person being edited is not a conflict.

New i18n keys (`admin.emp.*`): `lookingUp`, `foundInReestr` (`{{name}}`), `pinflTaken` (`{{name}}`), `nameFromReestr`.

---

## 2. Employees: people who left are in no list

- `GET /employees` returns **active** people only. `status` may be left out or be `ACTIVE`; `status=LEFT` (or anything else) → `400 ERR-VALIDATION` "status must be ACTIVE; people who left are not listed".
- `POST /employees/{id}/dismiss` frees the person's login, PINFL, e-mail, password and linked urban.uz accounts, so the same person (same PINFL) can be added again as a new employee.
- Their past tasks keep their name and still count in the dashboard and svod.

Frontend: the «Ҳолат» filter and the status column were removed from the employee list; `status` is no longer sent.

---

## 3. Task card: the recurring rule (`series`)

`GET /tasks/{id}` (and the card returned by `POST /tasks`) now has `series` next to `seriesId`. It is `null` for one-off (`ONCE`) and permanent (`PERMANENT`) tasks.

```json
"recurrence": "EVERY_N_DAYS",
"seriesId": 2,
"series": {
  "id": 2,
  "seq": 1,
  "status": "ACTIVE",
  "intervalDays": 2,
  "weekday": null,
  "monthDay": null,
  "startDate": "2026-12-08",
  "endDate": "2026-12-26"
}
```

| Field | Meaning |
|---|---|
| `seq` | this task's place in the series, from 1 |
| `status` | `ACTIVE` or `STOPPED` (taken off control, or past `endDate`) |
| `intervalDays` | `EVERY_N_DAYS` only |
| `weekday` | `WEEKLY` only, 1 = Monday … 7 = Sunday |
| `monthDay` | `MONTHLY` only, 1–31 (a shorter month uses its last day) |
| `startDate` | `YYYY-MM-DD` |
| `endDate` | `YYYY-MM-DD` or `null` (no end) |
| — | `DAILY` has none of the three rule fields |

Suggested text on the card: «Ҳар 2 кунда · 08.12.2026 – 26.12.2026 · №1», «Ҳар душанба», «Ҳар ойнинг 31-куни», «Ҳар куни»; a `STOPPED` series as a grey pill «Тўхтатилган».

The full series is still at `GET /series/{id}` (with `instances`, `lastNumber`, `executors`, …).

---

## 4. Svod and dashboard count co-executors

> **Replaced by [section 12](#12-one-counting-rule-everywhere-main-executor-or-each-equal-executor):** co-executors are no longer counted.

Every per-person and per-unit figure now counts **all** active executors: main (`MAIN`), equal (`EQUAL`) **and co-executors (`CO`)**. This applies to:

- `GET /dashboard/overview`, `/dashboard/by-executor`, `/dashboard/by-unit`
- `GET /reports/svod?groupBy=executor|unit|organization` and its `table`

A co-executor sends no result, so their figure follows the task: done when the task is done, otherwise in progress / near / today / overdue like the task.

Example: RT-24 (main Xoliqov, co-executor Abduraximov) and IF-1 (main Abduraximov, co-executor Xoliqov) → Abduraximov **2**, Xoliqov **2** (before: 1 each).

**Frontend change:** a number on the dashboard opens the task list with `executorId=…` or `unitId=…`, **without** `responsible=true` (removed in `overview.tsx`). With `responsible=true` the list leaves co-executors out and would show fewer tasks than the number. The `responsible` parameter itself still works.

What did not change: a task is still completed when all its main/equal executors are released; co-executors are never released.

---

## 5. Svod table by organisation

`GET /reports/svod?groupBy=organization` returns `table`, laid out like the paper report «Топшириқлар — ижрочилар кесимида», with every column present (zeros, never `null`). Shape, Excel column → field mapping and examples: [svod-table.md](svod-table.md).

---

## 6. Task priority (optional)

A task has an optional built-in `priority`: `HIGH`, `MEDIUM`, `LOW`, or `null` (not set).

- **Create** (`POST /tasks`): send `"priority": "HIGH"` (case does not matter). Leave it out, or send `null` or `""`, for no priority. Any other value → 400 `ERR-VALIDATION` "priority must be HIGH, MEDIUM or LOW".
- **Card** (`GET /tasks/{id}`) and **list** (`GET /tasks`) items carry `priority`.
- **Filter**: `?priority=HIGH|MEDIUM|LOW|NONE` (`NONE` = tasks without a priority) on the task list, dashboard, svod and Excel export.
- A recurring task gives its priority to every next instance.
- It cannot be changed after sending (like the other task fields).

Form: an optional select «Муҳимлиги» with «Юқори» / «Ўрта» / «Паст» and an empty choice. List and card: a small pill, e.g. red for `HIGH`, amber for `MEDIUM`, grey for `LOW`, nothing for `null`.

This is separate from any admin custom field with the code `priority` (staging has none).

---

## 7. Past deadlines: new one-off task and deadline change

`POST /tasks` with `"recurrence": "ONCE"` now accepts a `dueDate` before today (no more `MSG-03` there). The task is `OVERDUE` at once (`daysLeft` negative, `deadlineGroup` `OVERDUE`). The form's due-date field already has no minimum, so nothing to change; optionally warn «Муддат ўтган — топшириқ дарҳол муддати ўтган бўлади».

Moving a deadline (`PATCH /tasks/{id}/due-date`) also accepts a past date now: the task stays or becomes `OVERDUE`. The change-deadline dialog has no minimum date, so nothing to change there either.

Unchanged: a recurring task's `startDate` still cannot be in the past. `MSG-03` is no longer returned by any endpoint.

---

## 8. Editing a sent task — `PATCH /tasks/{id}`

The giver (anyone who can manage tasks) can now edit an open task in one request. Full rules: `api-reference.md`, «PATCH /api/v1/tasks/{id}».

- **Editable:** task type, form, text, basis document number and date, priority, custom fields, deadline (past dates allowed), executors with the distribution, basis files.
- **Not editable:** document type (РТ / ИФ), number, recurrence. Show them read-only in the edit form. Sending their current values is fine; another value → 400.
- **Partial:** send only what changed, or the whole form; unchanged values write nothing.
- **Executors:** send `distribution` and the full `executors` list together. People who stay keep their progress; people left out are taken off; new people get the task.
- **Files:** `fileIds` is the full new list: upload new files with `POST /files` first, leave out the ones to remove.
- **No reason** is asked (unlike the separate deadline and executor actions, which stay).
- **Completed task:** 409; reopen it first.
- **Response:** the updated card.

Suggested UI: an «Таҳрирлаш» button on the card for the giver while the task is open, opening the new-task form filled from the card, with document type, number and recurrence locked.

New codes to show:
- history action `TASK_EDITED`: «Топшириқ таҳрирланди» / «Topshiriq tahrirlandi» / «Поручение отредактировано» (add to `history.actions` in the three locale files); `old` / `new` hold the changed fields.
- notification `NTF-18`: text comes from the backend («{number} топшириғи таҳрирланди»).

---

## 9. Task numbers may repeat

A task number is no longer unique: tasks are numbered after their source document (for example `RT-087`), and one document can give several tasks. A number typed by hand, on a new task or with `PATCH /tasks/{id}/number`, is accepted even if another task has it; `MSG-05` is no longer returned. Automatic numbers still skip numbers in use. Do not use the number as a key in the UI (lists, links, caches): use the task `id`.

---

## 10. No «Rais» role

There is no longer a head over the whole organisation («Rais»: a `HEAD` role without a unit, who saw every task). A head (`DEPUTY`, «Rais o'rinbosari») always heads a unit and sees only tasks with executors in it. Who sees everything: a nazoratchi (`CONTROLLER`). Effects in the UI:
- The dashboard and svod no longer leave a «Rais» or the Rahbariyat block out: the block is listed like any other (people with zeros when they get no tasks), and in the executors view its people appear too.
- Nothing to change in the staff form: it never offered a head without a unit.

---

## 11. «Nazoratdan olish» by the giver, with a note and files

`POST /tasks/{id}/release` now works at any time while the task is open, not only after the main executor's result, and for 2-tur (`EQUAL`) tasks too. Optional body `{ "text": "...", "fileIds": [..] }` (files uploaded with `POST /files` first). Every executor is released and the task is done; a recurring task closes only the current instance and the next one starts. See `docs/task-release.md`.
- Show the «Nazoratdan olish» button when the card's `actions` contains `release`; open a dialog with a note and file upload, both optional.
- The note is a new entry kind `RELEASE` in `GET /tasks/{id}/entries` (`executorId: null`), visible to everyone who sees the task.
- `NTF-05` may carry `payload.comment` (the note).

## 12. One counting rule everywhere: main executor, or each equal executor

Every figure — the cards (`/dashboard/summary`), `/dashboard/overdue-by-form`, `/by-executor`, `/by-unit`, `/overview`, the svod (every `groupBy`) and its `table` — now counts the same way, so the totals are the same in all places:

- a 1-tur task (`MAIN_WITH_CO`) counts **once, for its main executor**; co-executors are **not** counted (this reverses section 4);
- a 2-tur task (`EQUAL`) counts **once for each equal executor**: 3 equal executors → 3.

A figure is done when that executor was released or the task is done. With `executorId` / `unitId` / `mine`, only the pairs of that person / unit count (the overview no longer lists the other executors of the person's tasks).

Example: RT-24 (main Xoliqov, co-executor Abduraximov) and IF-1 (equal Abduraximov and Xoliqov) → total **3**: Xoliqov 2, Abduraximov 1.

**Frontend change:**
- A number on the dashboard that opens the task list with `executorId=…` or `unitId=…` should pass `responsible=true` again, so co-executor tasks are left out.
- The task list still shows each task once, so a card's number is larger than the list's row count when the list has 2-tur tasks with several executors. Don't compare the two.

## 13. Doc type and form columns count overdue tasks only

In `GET /dashboard/overview` (`cells.byDocType`, `cells.byForm`) and in the svod table (`GET /reports/svod?groupBy=organization` → `table…inProgress.byDocType`, `inProgress.byForm`), the doc-type columns (RT, IF…) and form columns (Taqdimot, Axborot, Hisobot, Amaliy…) now count **overdue** tasks only, by the same counting rule as section 12. They add up to `overdue` (overview) / `inProgress.byDeadline.overdue` (table), not to the total. The response shape is unchanged; a link from such a number to the task list should add `status=OVERDUE`.

## 14. Full access: all four roles may do anything on a task

A person with **all four** roles (`GIVER`, `EXECUTOR`, `HEAD`, `ADMIN`) sees every task and may take every action on it, an executor's too:
- The card has `fullAccess: true`. Each executor's `actions` may then contain `submitResult` and `addEntry` as well (besides the giver's `release`, `return`, `replace`…).
- To send a result or a note **for that executor**, call the usual `POST /tasks/{id}/result` or `POST /tasks/{id}/entries` with `"executorId": <executors[].id>` in the body. All other fields and confirmations (`confirmClose`, `confirmStop`) are the same.
- `DELETE /tasks/{id}/entries/{entryId}` and `DELETE /tasks/{id}/files/{fileId}` work on anyone's co-executor comment.
- The history shows the full-access person as `actor` and the executor as `executor`; the entry's author is the full-access person.

---

## Deploy status

- Backend: pushed to GitLab `master`, deployed to staging by CI.
- Backend PINFL lookup: answers 503 `PINFL-LOOKUP-OFF` on staging until the GitLab variables `EDO_STG_REESTR_USERNAME` and `EDO_STG_REESTR_PASSWORD` are set.
- Frontend (`employees.tsx`, `overview.tsx`, i18n): committed locally only; not deployed. Until it is, the staging UI still sends `responsible=true` from the dashboard and does not mask the PINFL.
