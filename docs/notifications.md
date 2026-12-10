# Notifications — frontend guide

In-app notifications (the bell). The same events also go to Telegram for users who linked it; the frontend does not handle that.

Every path below is under the API base: `/api/v1/...` (on staging `https://stg-operator.urban.uz/api/edo-api/api/v1/...`). All need a signed-in user and return the usual envelope `{ success, timestamp, data, ... }`.

## Endpoints

| Method and path | What | `data` |
|---|---|---|
| `GET /notifications?unread=true&page=0&size=20` | The user's notifications, newest first. `unread` optional; `size` default 20, max 200. The envelope also has `paging {page, size, total}` and `totalCount`. Listing does **not** mark anything read. | array of notifications |
| `GET /notifications/unread-count` | Number for the bell badge | `{ "count": 3 }` |
| `POST /notifications/{id}/read` | Mark one as read (idempotent). 404 `ERR-NOT-FOUND` if it is not the user's. | `true` |
| `POST /notifications/read-all` | Mark all as read | `{ "marked": 3 }` |

There is no push or websocket: poll `unread-count` (e.g. every 30–60 s and when the tab regains focus).

## A notification

```json
{
  "id": 412,
  "type": "NTF-03",
  "taskId": 87,
  "text": "Karimov A. natija kiritdi — ko'rib chiqing: RT-044",
  "payload": { "number": "RT-044", "executor": "Karimov A." },
  "createdAt": "2026-12-09T10:15:00+05:00",
  "read": false
}
```

| Field | Notes |
|---|---|
| `type` | Code from the table below. Use it for the icon/colour; do not parse `text`. |
| `taskId` | The task to open on click (`/tasks/{taskId}`). `null` only for the daily digest. |
| `text` | Ready-to-show message in the request language (`Accept-Language`: `uz`, `uz-Cyrl`, `ru`). Show this. |
| `payload` | Raw values; keys depend on the type. Only needed for extra UI (e.g. the old and new deadline). |
| `read` | Show unread ones in bold / with a dot. |

Suggested click: mark it read (`POST /notifications/{id}/read`), then open the task; for the digest open the task list filtered to overdue.

## Types

All task notifications have `payload.number` (the task number, e.g. `RT-044`); the column lists the extra keys.

### When someone acts on a task

| Type | Text (uz) | Recipient | Extra `payload` |
|---|---|---|---|
| `NTF-01` | Sizga yangi topshiriq yuborildi: {number} | Executors of a new task | `role` (`MAIN`, `CO` or `EQUAL`) |
| `NTF-02` | Davriy topshiriqning yangi nusxasi yaratildi: {number} | Executors, when a recurring task creates its next copy | `dueDate` |
| `NTF-03` | {executor} natija kiritdi — ko'rib chiqing: {number} | Controller, an executor submitted a result | `executor` (name) |
| `NTF-04` | Natija izoh bilan qaytarildi — qayta bajaring: {number} | Executor whose result was returned | `comment` |
| `NTF-05` | Siz {number} topshirig'i bo'yicha nazoratdan yechildingiz | Executor released (alone, or when the giver takes the whole task off control) | `comment` (the giver's note, only if written) |
| `NTF-06` | Topshiriq to'liq bajarildi: {number} | Controller, the task is fully done | `late` (bool, done after the deadline) |
| `NTF-07` | {number} topshirig'i muddati o'zgartirildi: {old} → {new} | Executors, the deadline changed | `old`, `new`, `reason` |
| `NTF-12` | {number} topshirig'i ijrochilari o'zgartirildi | Executors added, removed or whose role changed | `role` or `removed: true` |
| `NTF-13` | {employee} faol emas — {number} topshirig'ini qayta taqsimlash kerak | Controller, an executor was deactivated | `employee` (name) |
| `NTF-14` | Topshiriq qayta ochildi: {number} | Executors, the task was reopened | `reason` |
| `NTF-15` | {executor} {number} topshirig'ini butunlay nazoratdan olishni so'radi — rozilik kerak | Controller, an executor asks to stop a recurring task | `executor` |
| `NTF-16` | {number}: butunlay nazoratdan olish bo'yicha qaror qabul qilindi | The executor who asked, after the decision | `approved` (bool), `comment` |
| `NTF-18` | {number} topshirig'i tahrirlandi | Executors, the task was edited | `fields` (names of the changed fields) |

### Deadline reminders (daily job, in the morning)

| Type | Text (uz) | When | Recipient |
|---|---|---|---|
| `NTF-08` | {number} topshirig'i muddatiga 3 kun qoldi | 3 days before the deadline, once | Executors |
| `NTF-09` | {number} topshirig'i muddatiga 1 kun qoldi | 1 day before, once | Executors |
| `NTF-17` | {number} topshirig'i muddati bugun tugaydi | On the deadline day, once | Executors |
| `NTF-10` | {number} topshirig'i muddati o'tdi — holat «Bajarilmagan» | The day after the deadline, once | Executors and controller |
| `NTF-11` | {number} topshirig'i hali bajarilmagan | While overdue, repeated every few days (setting `reminder.late_interval_days`) | Executors |
| `NTF-11-DIGEST` | Muddati o'tgan topshiriqlar soni: {count} | Daily while the user has overdue tasks | Controllers and heads (for the tasks they control / their units) |

`NTF-11-DIGEST` has `taskId: null` and `payload {count, date}` — no `number`.

## Suggested grouping for icons

| Group | Types |
|---|---|
| New work | `NTF-01`, `NTF-02`, `NTF-14` |
| Needs my action (controller) | `NTF-03`, `NTF-13`, `NTF-15` |
| Result / decision | `NTF-04`, `NTF-05`, `NTF-06`, `NTF-16` |
| Changed | `NTF-07`, `NTF-12`, `NTF-18` |
| Deadline (warning) | `NTF-08`, `NTF-09`, `NTF-17` |
| Overdue (danger) | `NTF-10`, `NTF-11`, `NTF-11-DIGEST` |

Unknown future types: show `text` with a default icon.
