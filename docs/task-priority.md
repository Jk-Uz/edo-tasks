# Task priority — frontend guide

A task has an optional **priority**: `HIGH`, `MEDIUM`, `LOW`, or `null` (not set).
Backend: on GitLab `master` (`d97da7b`), deployed to staging by CI.

---

## 1. Values and labels

| Value | uz-Cyrl | uz | ru | Pill colour |
|---|---|---|---|---|
| `HIGH` | Юқори | Yuqori | Высокий | red (`t-bad`) |
| `MEDIUM` | Ўрта | O'rta | Средний | amber (`t-warn`) |
| `LOW` | Паст | Past | Низкий | grey (`muted`) |
| `null` | — | — | — | no pill |

Field label: «Муҳимлиги» / «Muhimligi» / «Приоритет».

Types (`src/api/types.ts`):

```ts
export type Priority = 'HIGH' | 'MEDIUM' | 'LOW'
// TaskItem and TaskCard:
priority: Priority | null
```

---

## 2. Creating a task — `POST /api/v1/tasks`

Optional field in the body:

```json
{
  "docTypeId": 1,
  "taskTypeId": 4,
  "formId": 7,
  "text": "Hisobot tayyorlansin",
  "distribution": "EQUAL",
  "executors": [{ "employeeId": 31, "role": "EQUAL" }],
  "recurrence": "ONCE",
  "dueDate": "2026-12-19",
  "priority": "HIGH"
}
```

| Sent | Result |
|---|---|
| `"HIGH"`, `"MEDIUM"`, `"LOW"` (any letter case) | saved upper-case |
| field missing, `null` or `""` | no priority |
| anything else | 400 `ERR-VALIDATION` «priority must be HIGH, MEDIUM or LOW» |

Form (`src/features/tasks/new-task.tsx`): a select with an empty first option («—») and the three values. **Not required**. Send `priority` only when chosen, or send `null`.

Drafts (`drafts.tsx`): keep `priority` in the saved draft like the other fields.

A recurring task (`DAILY`, `EVERY_N_DAYS`, `WEEKLY`, `MONTHLY`) keeps its priority on every next instance.

The priority cannot be changed after the task is sent; there is no endpoint for it.

---

## 3. Showing it

Both `GET /api/v1/tasks` (list items) and `GET /api/v1/tasks/{id}` (card, also the response of `POST /tasks`) have:

```json
"priority": "HIGH"
```

or `"priority": null`.

- **List** (`task-list.tsx`): a small pill next to the number or summary. Show nothing for `null`.
- **Card** (`task-card.tsx`): a pill in the header near the status / deadline, and a row «Муҳимлиги» in the details. Show nothing for `null`.

---

## 4. Filtering

Query parameter `priority` on:

- `GET /api/v1/tasks` (task list);
- the dashboard (`/dashboard/*`);
- the svod (`/reports/svod`);
- the Excel export.

| Value | Matches |
|---|---|
| `HIGH` / `MEDIUM` / `LOW` | tasks with that priority |
| `NONE` | tasks without a priority |
| empty or missing | no filter |
| anything else | 400 `ERR-VALIDATION` «priority must be HIGH, MEDIUM, LOW or NONE» |

Example: `GET /api/v1/tasks?priority=HIGH&page=0&size=20`.

Filter bar: a select «Муҳимлиги» with «Барчаси» (no parameter), «Юқори», «Ўрта», «Паст», «Белгиланмаган» (`NONE`). Keep it in the URL like the other filters, so links from the dashboard keep it.

The svod's `filters` text (the description of the filter in words) does not mention priority yet.

---

## 5. Not the same as a custom field

Admins can still create a custom field with the code `priority`. Its value would be in `custom.priority`, which is a different field from the built-in `priority`. Staging has no custom fields. Use the built-in `priority` field.
