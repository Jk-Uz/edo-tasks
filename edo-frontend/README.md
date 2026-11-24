# EDO Topshiriqlar — frontend

React 19 + Vite + TypeScript + TanStack Query + Tailwind 4 + i18next — the same stack as the team's other frontends. It talks to `edo-backend` on the same origin.

## What exists

| Screen | Path | Notes |
|---|---|---|
| Dashboard | `/` | Six figures, the three deadline lists, overdue by form; for givers and heads also executors and the structure, opened one level at a time. Every number opens the list behind it. Shared filters: period and classification. |
| Svod | `/svod` | Givers and heads: group by one or two fields, subtotals, grand total, Excel for printing. |
| Sign-in | `/login` | Login and password, plus a button per outside provider (SSO). Sign-in errors from SSO arrive as `?error=<code>`. |
| Task list | `/tasks` | Search, status, deadline group, "only mine", "needs reassignment"; under "More filters": document type, task type, form, due-date range, sort, and for givers, heads and administrators an executor and an organisation/unit (FR-054); filters live in the address, including ones the dashboard adds. Custom fields marked "show in list" are columns; those marked "filterable" get a filter (`cf.<code>` in the address). Excel export of what is shown. |
| Task card | `/tasks/:id` | Content, executors, results and comments, history. Buttons come from the backend's `actions`, so a button is shown only when the action is open to this person. |
| New task | `/new` | Task givers only. Executors are found by name, position, unit or organisation, or chosen through the structure (organisation → unit → person; a unit can be added whole, with everyone below it — FR-004, BR-013); the list stays editable, and a warning shows above the executor limit. Recurrence: six types, each with its own settings (start date, N, weekday, day of month, end date) and a preview of the first deadline. The backend checks every rule and its message is shown as is. "Save draft" keeps an unfinished form; `/new?draft=ID` reopens it, and sending it turns it into a task. |
| Drafts | `/drafts` | A giver's own drafts (only they see them): open, delete. |
| Recurring series | `/series` | Givers: active and stopped series, the rule in words, the latest instance; set or clear an end date, stop a series with a reason. |
| Profile | `/profile` | Name, roles, interface language, Telegram linking (a one-time bot link; the page notices when Start is pressed) and unlinking. Shows "not configured" when the installation has no bot. |
| Notifications | `/notifications` | Unread filter, mark all read; the header shows the unread count. |
| Administration | `/admin/...` | Administrators only: references, custom fields, structure (units, organisations, positions; on an empty installation also the one-time Excel load of the starting structure — template, check with errors by sheet/row/column and a tree preview, then load), employees (card with workplaces, roles, linked accounts, password, dismissal), settings, sign-in providers. |

Three interface languages (`uz`, `uz-Cyrl`, `ru`), switched in the header. The choice is kept on the device and saved to the person's profile; it is sent to the backend with every request, so labels and messages come back in the same language.

Custom fields defined by the administrator appear in the new-task form and on the task card.

Files: the new-task form, "send result" and "add comment" upload files as they are chosen (the backend's type, size and virus checks answer at once); the card lists basis files and each entry's files as downloads; a co-executor can take back a file of their own. Administration also has the logo (shown in the header and on the login page) and the audit log.

Not built yet: SAML2 sign-in, e-mail notifications, splitting the bundle per route.

## Run

The backend must be running (see `../edo-backend/README.md`), by default on `http://localhost:8080`.

```
npm install
npm run dev          # http://localhost:5173, /api is proxied to the backend
```

`EDO_API=http://host:port npm run dev` points the proxy elsewhere. On a plain-http local stand start the backend with `AUTH_COOKIE_SECURE=false`.

Demo data for an empty installation: `go run ./cmd/devseed` in `../edo-backend` (see the backend README).

```
npm run typecheck
npm run lint         # ESLint: TypeScript, React hooks rules
npm run build        # dist/, to be served by the backend on the same origin
```

Each page is its own chunk, loaded the first time it is opened (`src/app/lazy.tsx`); sign-in, the layout and shared code load at once. If a tab still open after a new deployment asks for a chunk that no longer exists, the page reloads once to pick up the new version.

## Layout

```
src/
  api/          client (one envelope, one error type), response types
  app/          layout shell
  components/   shared building blocks (ui.tsx)
  features/     auth, tasks, notifications, admin — one folder per area
  i18n/         setup and locales/{uz,uz-Cyrl,ru}.json
  index.css     colours and the grid table, after uy-joy.urban.uz
```

Conventions:
- Server state lives in TanStack Query; a mutation that changes a task puts the returned card into the cache.
- No rule from the requirements is re-implemented here: the backend decides and explains, the frontend shows.
- Every visible string comes from the locale files; add a key to all three.
