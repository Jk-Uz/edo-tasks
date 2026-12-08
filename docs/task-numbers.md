# Task numbers: how to get one

How a task gets its number (`RT-1`, `IF-7`, …), how the frontend shows it before sending, and how to keep an old task's own number. All paths are under the API prefix (`/api/v1`; on staging `https://stg-operator.urban.uz/api/edo-api/api/v1`).

## 1. The format

| | |
|---|---|
| Default template | `{DOC}-{N}` |
| Examples | `RT-1`, `RT-2`, … `IF-1`, `IF-2`, … |
| Counter | one per document type (`RT` and `IF` count separately), starts at 1, **never restarts** (no year in the number) |
| Where it comes from | the document type's own template if it has one, else the `task.number_template` setting, else `{DOC}-{N}` |

On staging the setting is `{DOC}-{N}` (migration `00014` replaced the old default `{DOC}-{YYYY}-{NNNN}`). Numbers issued before stay as they were (the first staging task keeps `RT-2026-0001`).

## 2. Show the next number: `GET /task-numbers/preview`

```http
GET /api/v1/task-numbers/preview?docTypeId=11
```

```json
{ "number": "RT-1" }
```

- **Who:** a task giver (`GIVER` role; in urban.uz roles: `EDO_NAZORATCHI`).
- **`docTypeId`:** id of the document type (reference list `DOC_TYPE`; on staging `11` = RT, `12` = IF). Missing or not a document type → `400 ERR-VALIDATION` "docTypeId: no such document type".
- **It reserves nothing and never moves the counter.** Call it as often as needed (each time the document type changes, on every form open): it returns the same number until a task is actually sent.
- It already steps over numbers that are taken (see §4), so it shows what sending will give. It can differ only if someone else sends a task of the same type, or enters that number by hand, in between.

The new-task form (`edo-frontend/src/features/tasks/new-task.tsx`) calls it whenever a document type is chosen and shows the result as a hint in the number field.

## 3. Send the task: `POST /tasks`

The number is issued **only here**, inside the same transaction that creates the task.

**Automatic number** — leave `number` out (or send `""` / `null`):

```json
{ "docTypeId": 11, "text": "…", "executors": [ … ], "dueDate": "2026-12-20" }
```

The response is the task card; its `number` is the issued one, e.g. `"RT-1"`.

- The counter row is locked until the transaction ends, so two tasks sent at the same moment never get the same number.
- A refused or failed send leaves no gap: the counter goes back with the rolled-back transaction.

**Own number** — send `number`:

```json
{ "docTypeId": 11, "number": "RT-57", "text": "…", "executors": [ … ], "dueDate": "2026-12-20" }
```

- Use it for an old task that already has a number (entered from paper or another system), or any number the giver wants.
- Rules: up to 50 characters, only letters, digits, space and `- _ . /` (else `400 ERR-VALIDATION`). Leading and trailing spaces are trimmed.
- It must be free: a number used by any task → `400 MSG-05` (number taken), also when someone took it a moment earlier.
- It does not have to follow the template (`RT-57`, `57/2019`, `Q-12` are all fine).

Drafts (`/task-drafts`) keep the typed number in their payload; it is checked only when the draft is sent.

## 4. Old numbers entered by hand

Automatic numbering never issues a number that is already taken. It continues from the counter and steps over every taken number of the same form:

| Already in the system | Counter | Next automatic number |
|---|---|---|
| nothing | 0 | `RT-1` |
| `RT-1` … `RT-57` entered by hand | 0 | `RT-58` |
| `RT-1`, `RT-2` issued, `RT-3` entered by hand | 2 | `RT-4` |
| `RT-200` entered by hand, counter at 5 | 5 | `RT-6` … then `RT-199`, `RT-201` (200 is skipped) |

Only numbers that the template would produce count as taken for this purpose (`RT-0005` or `RT 5` is a different number from `RT-5`). There is no limit on how many old numbers can be stepped over.

Tip for loading old tasks: enter them with their own numbers (§3) before or after new ones are sent; either way no number is issued twice.

## 5. Change a task's number later: `PATCH /tasks/{id}/number`

```json
{ "number": "RT-57/A", "reason": "Raqam xato kiritilgan" }
```

- **Who:** a giver who can manage the task.
- `reason` is required (`400 MSG-10` without it). Same character rules as §3; the new number must be free (`400 MSG-05`).
- A completed task keeps its number (`409 ERR-CONFLICT`). The same number again → `400 ERR-VALIDATION`.
- The old number, the new one and the reason go to the task's history (`NUMBER_CHANGED`). The counter is not touched.

## 6. Changing the format (administrator)

| What | Endpoint |
|---|---|
| Installation-wide template | `PUT /settings/task.number_template` with `{ "value": "{DOC}-{N}" }` (`ADMIN` role) |
| One document type's own template | `PATCH /references/doc-types/{id}` with `"numberTemplate": "…"` (`""` removes it) |
| Try a template before saving | `POST /settings/number-template/preview` with `{ "template": "…", "docCode": "RT" }` → `{ "examples": [ "RT-1", "RT-142" ] }` (counter 1 and 142) |

Template tokens: `{DOC}` document type code, `{YYYY}` / `{YY}` year, `{MM}` month, and exactly one counter `{N}` … `{NNNNNNNNN}` (zero-padded to that many digits). Other text: letters, digits, space and `- _ . /`, at most 60 characters in all.

The counter restarts whenever the rest of the number changes: with `{YYYY}` every year, with `{MM}` every month. With `{DOC}-{N}` it never restarts. Changing the template starts a new counter for the new form (for example from `RT-2026-0001` to `RT-1`).

## 7. Where it lives in the code

| Piece | File |
|---|---|
| Template, issue, preview, stepping over taken numbers | `edo-backend/internal/numbering/numbering.go` |
| Preview endpoint, number on send | `edo-backend/internal/task/http.go`, `edo-backend/internal/task/send.go` |
| Own number rules, renumbering | `edo-backend/internal/task/model.go`, `edo-backend/internal/task/actions.go` (`ChangeNumber`) |
| Default for staging and new installations | `edo-backend/internal/migrations/sql/00014_short_task_numbers.sql` |
| Tests | `internal/numbering/numbering_test.go`, `internal/server/task_test.go` (preview, own number), `internal/server/admin_test.go` (parallel sends, 1,500 old numbers) |
| Full API reference | `docs/api-reference.md`, sections `GET /api/v1/task-numbers/preview` and `POST /api/v1/tasks` |
