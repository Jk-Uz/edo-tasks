# Editing a sent task — frontend guide

New endpoint: **`PATCH /api/v1/tasks/{id}`**. The giver (anyone who can manage tasks) can edit an open task in one request. Full rules are in `api-reference.md`, section «PATCH /api/v1/tasks/{id}».

## What can and cannot change

| Field | Editable? |
|---|---|
| Task type (`taskTypeId`) | ✅ |
| Form (`formId`) | ✅ |
| Text (`text`) | ✅ |
| Basis document number (`basisDocNo`) and date (`basisDocDate`) | ✅ |
| Priority (`priority`) | ✅ |
| Custom fields (`custom`) | ✅ |
| Deadline (`dueDate`) | ✅ past dates allowed; not for `PERMANENT` tasks |
| Distribution and executors (`distribution` + `executors`) | ✅ always sent together |
| Basis files (`fileIds`) | ✅ |
| **Document type** (`docTypeId`, РТ / ИФ) | ❌ |
| **Number** (`number`) | ❌ (it keeps its own action, `PATCH /tasks/{id}/number`) |
| **Recurrence** (`recurrence`) | ❌ |

Show the three fixed fields **read-only** in the edit form. Sending them is allowed only with the task's current values; any other value returns 400.

**No reason is asked.** The separate actions (deadline change, replace or add an executor) still exist and still ask for one.

## When to show «Таҳрирлаш»

- The user can manage tasks: the same users who see the other giver actions on the card.
- The task is not completed. A completed task returns **409**; it must be reopened first.

## Request

Every field is optional; **only what is sent changes**. You can send just the changed fields, or the whole form. If nothing actually changed, nothing is written: no history line, no notifications.

```json
PATCH /api/v1/tasks/123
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

**Response:** the updated task card, the same shape as `GET /tasks/{id}`. Replace the card state with it.

### Field notes

- **Clearing:**
  - `basisDocNo: ""` clears the number.
  - `basisDocDate: null` or `""` clears the date.
  - `priority: null` or `""` clears the priority.
  - To keep a value unchanged, leave the field out.
- **`custom`** replaces *all* custom values: send the full object.
- **`dueDate`** may be in the past. The task then becomes `OVERDUE` at once. Reminders restart for the new date.
- **`text`**:
  - The task must keep text or at least one file (error `MSG-04`).
  - Every `[[img:<id>]]` image in the text must be among the task's files after the edit.

### Executors

Send `distribution` **and** the full `executors` list together; one without the other returns 400. The rules are the same as for creating a task:
- 1-tur (`MAIN_WITH_CO`): exactly one `MAIN` and at least one `CO`.
- 2-tur (`EQUAL`): everyone has the role `EQUAL`.

The list **replaces** the current executors:

| Person | What happens |
|---|---|
| In the old list and in the new one | Keeps their row, their result and their entries. `MAIN` ↔ `EQUAL` keeps their status. Becoming `CO` drops the status. Going from `CO` to `MAIN`/`EQUAL` starts `IN_PROGRESS`. |
| In the old list, not in the new one | Taken off the task: the row stays with `removed: true`. |
| New | Gets the task: `IN_PROGRESS`, or no status as `CO`. |

Pre-fill the list from the card's executors where `removed` is false, using each one's `employeeId` and `role`.

### Basis files

`fileIds` is the **whole new list** of basis files:
1. Upload new files first with `POST /files` (as on create), and add their ids.
2. Leave out the ids of files to remove; they are withdrawn.
3. Keep the ids of files that stay.

Pre-fill the list from the card's `files`.

## Errors

| Status | Code | Show |
|---|---|---|
| 400 | `ERR-VALIDATION` | Message from `reason`: fixed field changed, executors without distribution, bad priority or date, inactive list value, file not yours or already attached, too many executors, person cannot be an executor… |
| 400 | `MSG-01` / `MSG-02` | No executors / wrong 1-tur roles |
| 400 | `MSG-04` | No text and no file left |
| 400 | `MSG-06` | A new executor is not active |
| 403 | `AUTH-FORBIDDEN` | The user cannot manage tasks |
| 409 | `ERR-CONFLICT` | The task is completed; reopen it first |

## History and notifications

- **History:** each edit adds a new action, **`TASK_EDITED`**. Add it to `history.actions` in the three locale files:
  - uz: «Topshiriq tahrirlandi»
  - uz-Cyrl: «Топшириқ таҳрирланди»
  - ru: «Поручение отредактировано»

  The line's `old` and `new` hold only the changed fields. Possible keys: `taskTypeId`, `formId`, `text`, `basisDocNo`, `basisDocDate`, `priority`, `custom`, `dueDate`, `executors`, `fileIds`. You can show them as "field: old → new".
- **Notifications:**
  - A new type, **`NTF-18`** («{number} топшириғи таҳрирланди»), goes to executors who stay on the task. The payload is `{number, fields}`. The text comes from the backend, so nothing to translate.
  - New executors get `NTF-12` with `{role}`.
  - Removed executors get `NTF-12` with `{removed: true}`.

## Suggested UI

1. Add a «Таҳрирлаш» button on the task card, shown under the conditions in «When to show «Таҳрирлаш»» above.
2. The button opens the same form as «Янги топшириқ», pre-filled from the card:
   - document type, number and recurrence are shown but disabled;
   - recurrence fields (start date, interval, end date…) are hidden or disabled.
3. On save, send the changed fields, or the whole form.
4. Replace the card with the response and refresh the history tab.
5. For a recurring task, add a note: «Фақат шу нусха ўзгаради»: only this instance changes, not the future ones.
