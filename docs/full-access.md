# Full access — a person with all four roles

**For:** frontend developer
**Backend:** pushed to GitLab `master` (`48441c6`); staging deploys it automatically.
All paths are under `/api/v1` (through the gateway: `/api/edo-api/api/v1`).

## 1. Who has it

A person with **all four** roles: `GIVER`, `EXECUTOR`, `HEAD` and `ADMIN`. Their scope units don't matter. Three roles are not enough.

Such a person may do **anything on any task**:

- sees every task, every executor and every unit (list, card, dashboard, svod);
- takes every giver action: «Nazoratdan olish», release, return, replace, make main, add executor, edit, change due date, change number, reopen, series decision;
- takes an **executor's** actions **on that executor's behalf**: sends their result, adds a note;
- takes back anyone's co-executor comment or file.

The history always names the person who actually acted.

## 2. How to know on the card

`GET /tasks/{id}` has a new field:

```json
{
  "canManage": true,
  "fullAccess": true,
  "actions": ["changeNumber", "changeDueDate", "addExecutor", "release"],
  "executors": [
    { "id": 501, "employeeId": 7, "fullName": "Saidov", "role": "MAIN", "status": "IN_PROGRESS",
      "actions": ["submitResult", "addEntry", "replace"] },
    { "id": 502, "employeeId": 8, "fullName": "Qodirov", "role": "CO", "status": null,
      "actions": ["addEntry", "replace", "makeMain"] }
  ]
}
```

| Field | Meaning |
|---|---|
| `fullAccess` | `true` when the reader has all four roles. `false` for everyone else |
| `executors[].actions` | with `fullAccess`, may also contain **`submitResult`** and **`addEntry`**: the reader may do them for this executor. Not on the reader's own row (if they are an executor themselves, the card's `actions` covers it as before) |

Show the buttons only when the action is in the list. The server checks everything again.

When each action is offered on an executor's row:

| Action | Offered when |
|---|---|
| `submitResult` | executor is `MAIN` or `EQUAL` and status is `IN_PROGRESS` or `RETURNED` |
| `addEntry` | task not done, and: `MAIN`/`EQUAL` not `RELEASED`; `CO` while the main executor has not closed the task (`closedByMain` false) |

## 3. Send a result for an executor

Same endpoint as an executor uses, plus `executorId` (= `executors[].id` from the card, **not** `employeeId`):

```http
POST /tasks/{id}/result
```

```json
{
  "executorId": 501,
  "text": "Hisobot tayyorlandi",
  "fileIds": [5570],
  "confirmClose": true
}
```

Everything else works as for the executor:

- `MAIN` needs `confirmClose: true`. Without it → `409 MSG-09`: show the question, then repeat with `true`.
- `stopSeries` + `confirmStop`: same as before (`409 MSG-19` without `confirmStop`).
- `text` or at least one file is required (`400 MSG-07`).
- Files: upload first with `POST /files` (the full-access person uploads them), then pass the ids.

Response: the updated card.

## 4. Add a note for an executor

```http
POST /tasks/{id}/entries
```

```json
{ "executorId": 502, "text": "Qo'shimcha ma'lumot", "fileIds": [] }
```

The kind follows that executor's role: `ADDITION` for `MAIN`/`EQUAL`, `CO_COMMENT` for `CO`.

## 5. Take back a co-executor's comment or file

The existing endpoints. With full access they work on **anyone's** co-executor comment, not only your own:

```http
DELETE /tasks/{id}/entries/{entryId}
DELETE /tasks/{id}/files/{fileId}
```

Allowed only while the task is open and the main executor has not closed it (otherwise `409`).

## 6. What the history and entries show

| Where | Shows |
|---|---|
| `GET /tasks/{id}/history` → `actor` | the full-access person (who clicked) |
| `GET /tasks/{id}/history` → `executor` | the executor it was done for |
| `GET /tasks/{id}/entries` → `author` | the full-access person |
| `GET /tasks/{id}/entries` → the entry's executor | the executor it was for |
| Notification `NTF-03` to the giver | `payload.executor` = the **executor's** name |

Example history line:

```json
{ "action": "RESULT_SUBMITTED", "actor": "Super", "executor": "Saidov", "old": "IN_PROGRESS", "new": "RESULT_SUBMITTED" }
```

Suggested label: «Super (Saidov nomidan)».

## 7. Errors

| Status | Code | When |
|---|---|---|
| 403 | `AUTH-FORBIDDEN` | `executorId` of another executor without full access; the named executor is not active on this task; a result for a `CO` |
| 409 | `ERR-CONFLICT` | business rules, same as for the executor: "the result is already sent", "the task is completed", "you are released from this task", "the main executor has closed the task; entries are read-only" |
| 409 | `MSG-09` / `MSG-19` | confirmation questions (see section 3) |
| 400 | `MSG-07` | no text and no file |

## 8. UI checklist

- [ ] Read `fullAccess` from the card.
- [ ] On each executor row, show «Natija yuborish» when `actions` contains `submitResult`, and «Izoh qo'shish» when it contains `addEntry`.
- [ ] Reuse the executor's result and note dialogs; pass `executorId: executor.id`.
- [ ] Show in the dialog title on whose behalf it is sent: «Saidov nomidan».
- [ ] Handle `409 MSG-09` / `MSG-19` with the same confirmations as for executors.
- [ ] With `fullAccess`, show the withdraw button on every co-executor comment and file while the task is open.
- [ ] In the history, show `actor` and, when it differs, `executor` («Super (Saidov nomidan)»).
