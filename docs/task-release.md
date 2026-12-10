# «Nazoratdan olish» — frontend guide

The giver (EDO nazoratchi) takes a task off control **at any time**, with an optional note and files. Before this change it was possible only after the main executor sent a result, and not at all for 2-tur tasks.

What happens:
- Every executor still working is released, whatever their state (working, returned, result sent). Co-executors have no status and are not released.
- The task becomes `DONE`.
- **One-time task:** that's it.
- **Recurring task:** only the current instance is closed. The next instance is created as usual and its executors get `NTF-02`. To stop the whole series, use `POST /series/{id}/stop` (unchanged).

## When to show the button

Show «Nazoratdan olish» when the task card (`GET /tasks/{id}`) has `"release"` in `actions`. The server offers it to a nazoratchi while the task is open, unless an executor's request to stop the series is waiting for an answer. In that case the executor's row offers `seriesDecision` first.

The per-executor button on a row (`executors[].actions` contains `"release"`, i.e. `POST /tasks/{id}/executors/{executorId}/release`) is unchanged: it releases one executor whose result is in.

## Request

1. Upload each file first: `POST /api/v1/files` (multipart, as for task files) → `id`.
2. Send:

```
POST /api/v1/tasks/{id}/release
Content-Type: application/json

{ "text": "Masala hal qilindi, xat yuborildi", "fileIds": [812, 813] }
```

| Field | Required | Notes |
|---|---|---|
| `text` | no | The note, up to 20000 characters |
| `fileIds` | no | Files the user uploaded and that are not attached anywhere else |

Both are optional: an empty body `{}` (or no body) releases without a note.

**Response:** the updated task card, as `GET /tasks/{id}` returns it, with `status: "DONE"`, every executor `RELEASED`, and `actions` now containing `reopen` instead of `release`. Replace the card with it.

## Errors

| Status | Code | Message | Show |
|---|---|---|---|
| 403 | `AUTH-FORBIDDEN` | | The user may not do this (hide the button) |
| 400 | `ERR-VALIDATION` | a file is not yours / already attached / not found | Re-upload the file |
| 409 | `ERR-CONFLICT` | the task is completed | Reload the card |
| 409 | `ERR-CONFLICT` | an executor asked to stop the series; approve or reject that first | Point to the executor's «series decision» |

## Suggested dialog

- Title: «Nazoratdan olish».
- Textarea «Izoh» (optional) and a file picker (optional, several files).
- For a recurring task (`card.series` is not null), a hint: «Faqat joriy topshiriq nazoratdan olinadi; keyingisi muddatida yaratiladi».
- Buttons: «Bekor qilish», «Nazoratdan olish».

## Where the note shows up

The note and files are a new entry in `GET /tasks/{id}/entries`:

```json
{
  "id": 905,
  "kind": "RELEASE",
  "executorId": null,
  "executor": null,
  "author": { "id": 116, "name": "Sultanov Boburjon Kamoljon o‘g‘li" },
  "text": "Masala hal qilindi, xat yuborildi",
  "stopSeries": false,
  "createdAt": "2026-12-10T10:20:00+05:00",
  "withdrawn": false,
  "files": [{ "id": 812, "name": "xat.pdf", "...": "..." }]
}
```

- `kind: "RELEASE"` is new. Label it e.g. «Nazoratdan olindi» and show it as the giver's entry, not tied to an executor (`executorId` is null).
- Everyone who can see the task gets it, executors and co-executors included.
- It cannot be withdrawn.

## Notifications and history

- Each released executor gets `NTF-05` («… nazoratdan yechildingiz»). When a note was written, `payload.comment` holds it, and you may show it under the notification text.
- The giver and co-executors get `NTF-06` (task done).
- Task history (`GET /tasks/{id}/history`): `ENTRY_ADDED` (only if there was a note or files), then `RELEASED` per executor (`comment` = the note), then `COMPLETED`.

## Reopen

`POST /tasks/{id}/reopen` works as before on a task closed this way. The `RELEASE` entry stays in the history of the work.
