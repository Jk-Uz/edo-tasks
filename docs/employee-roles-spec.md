# Simplified employees, roles and structure — spec

Status: **agreed decisions, not implemented.** Date: 2026-12-07.
Scope: EDO "Topshiriqlar" backend (`edo-backend`) and frontend (`edo-frontend`).

## 1. Summary

The administrator adds a person with five fields: **F.I.O., Telefon, JShShIR, Rol, Bo'lim**.
There are four roles. The structure is one organisation with a two-level tree,
**blok → bo'lim**. The former subordinate organisations (Кадастр агентлиги, «Урбан Лаб» МЧЖ,
«Урбан Комунитй» МЧЖ, the Республика маркази, the техникум and the креатив парк) become
ordinary bo'lims inside their block. Everyone signs in through urban.uz SSO, which matches by
JShShIR. Administrators can also sign in with a local password.

## 2. Decisions

| # | Topic | Decision |
|---|---|---|
| D1 | Roles | Four roles: **ADMIN**, **NAZORATCHI**, **RAIS O'RINBOSARI**, **IJROCHI**. They map onto the existing backend roles (§3). |
| D2 | Roles per person | **Exactly one** role per person, picked from a single dropdown. |
| D3 | Nazoratchi | Gives tasks and sees all tasks. **Never an executor.** |
| D4 | Rais o'rinbosari | Executes tasks like an ijrochi. Also sees every task that has an executor in their own unit (block) or below it. Does **not** give tasks. |
| D5 | Rais (chairman) | Gets **NAZORATCHI**. He sits in the "Rahbariyat" top-level item. |
| D6 | Sign-in | **urban.uz SSO only**, so **JShShIR is required** in the form. There is no password field. The login is generated and hidden. |
| D7 | Admin sign-in | The local login+password form stays, but **only accounts with the ADMIN role** may use it. The bootstrap admin from the profile defaults keeps working. |
| D8 | Positions | Removed from the UI. The `job_position` table stays with one built-in row, `XODIM`, so `employment.position_id` stays valid. |
| D9 | Tree | One organisation. Exactly **two levels**: blok → bo'lim. **Both levels can be selected** as a person's bo'lim. |
| D10 | Existing data | **In-place goose migration** on the dev/staging DB. Ids, tasks and history survive. |

## 3. Roles

| UI role (uz) | API value | Stored `role_assignment` rows | Sees tasks | Gives tasks | Executes | Admin pages |
|---|---|---|---|---|---|---|
| Administrator | `ADMIN` | `ADMIN` | none (unchanged, BR-059) | no | no | yes |
| Nazoratchi | `CONTROLLER` | `GIVER` (no scope) | all | yes | no | no |
| Rais o'rinbosari | `DEPUTY` | `EXECUTOR` + `HEAD` scoped to the person's own unit | own tasks + tasks with an executor in their unit or below | no | yes | no |
| Ijrochi | `EXECUTOR` | `EXECUTOR` | own tasks | no | yes | no |

- The four internal roles and `access.TaskCondition` / `ExecutorInView` **stay as they are**. The simplification happens in how roles are assigned, not in how they are checked.
- The `HEAD` scope of a DEPUTY always equals their current primary unit. When the bo'lim of a DEPUTY changes, the API moves the scope in the same transaction. When the role changes away from DEPUTY, the API deletes the `HEAD` row.
- A unit-scoped `GIVER` is no longer created. Unscoped `HEAD` (the old "Rais read-only") is no longer created. Existing rows of either kind are converted by the migration (§7).
- Translations of the role labels: uz `Administrator / Nazoratchi / Rais o'rinbosari / Ijrochi`; uz-Cyrl `Администратор / Назоратчи / Раис ўринбосари / Ижрочи`; ru `Администратор / Контролёр / Заместитель председателя / Исполнитель`.

## 4. UI

### 4.1 Employees list (`src/features/admin/employees.tsx`)

- Columns: **F.I.O., Bo'lim, Rol, Telefon, Holat**. Remove Login and Lavozim.
- Search keeps working on name, JShShIR and bo'lim name.
- Add a **Rol filter** (all / 4 roles) next to the status filter.
- Show a warning badge on rows with no JShShIR ("SSO orqali kira olmaydi"). Show another on rows with no bo'lim. Only migrated people can be in these states.

### 4.2 Add / edit dialog

```
Xodimlar — Qo'shish
  F.I.O.            [                                   ]  required, 1–200 chars
  Telefon           [ +998 __ ___ __ __ ]  JShShIR [              ]
                      required                       required, 14 digits
  Rol               [ Ijrochi ▾ ]          Bo'lim  [ tree select ▾ ]
                      default Ijrochi                  required
                                           [Bekor qilish] [Saqlash]
```

- The same dialog is used for **edit**. On edit, all five fields can be changed. JShShIR cannot be cleared.
- **Bo'lim** is a two-level tree select. Block rows are selectable too, shown in bold. There is no organisation selector.
- Removed from the dialog: Login, E-mail, Til, Parol. Til is chosen by the person in their profile (`PATCH /me`).
- The **employee detail page** keeps: the data above, the "Ish joyi tarixi" read-only history, the dismiss action and "Sessiyalarni tugatish". It loses: the add-workplace form, the add-role form with scope and dates, the Lavozim fields and the linked-identities editor. Identities are created automatically by SSO.
- **Parol o'rnatish** is shown only when the person's role is ADMIN (D7).

### 4.3 Structure page (`src/features/admin/structure.tsx`)

- One tree, two levels, with no organisation selector and no Organisations or Positions tabs.
- Block row: name (uz / uz-Cyrl / ru), order, active, and a button to add a bo'lim under it.
- Bo'lim row: name, order, active, and "move to another block".
- A bo'lim row shows its **member count**. Clicking it opens the members list (`GET /org-units/{id}/employees`).
- Removed fields: type, head position, staff count. Removed actions: moving a block under another block (it would make 3 levels).
- The one-time Excel import (`structure-import.tsx`) is **hidden**. The endpoint stays for fresh installs, but see §5.5.

### 4.4 Task screens

- The executor picker and "Tuzilma bo'yicha tanlash" (`src/features/tasks/structure-picker.tsx`, `structure-filter.tsx`) drop the organisation select. They load the single tree.
- The picker lists **only people who can execute**: EXECUTOR and DEPUTY. Nazoratchi and Admin are not listed.
- "New task" and the other giver buttons are shown only to NAZORATCHI. This is already the case through `GIVER`.

## 5. API changes

All changes keep the response envelope and error conventions of `docs/api-reference.md` §1.

### 5.1 `POST /api/v1/employees` — reshaped

One call creates the person, their workplace and their role, in one transaction under the structure lock.

```json
{ "fullName": "Каюмов Қ.", "phone": "+998901234567", "pinfl": "12345678901234",
  "role": "EXECUTOR", "unitId": 41 }
```

| field | rules |
|---|---|
| `fullName` | required, trimmed, 1–200 chars |
| `phone` | required. Spaces, `-`, `(`, `)` are stripped. It must then be `+998` followed by 9 digits; `998…` and a bare 9-digit number are accepted and normalised to `+998…`. Not unique. |
| `pinfl` | required, 14 digits, unique (`"pinfl is already used by another employee"`) |
| `role` | required: `ADMIN` \| `CONTROLLER` \| `DEPUTY` \| `EXECUTOR` |
| `unitId` | required, an active unit of the tree, block or bo'lim |
| `login`, `email`, `locale`, `password` | **no longer accepted from this form.** `login` is set to the PINFL. `locale` defaults to `uz`. `password` stays null. |

Effects:
1. Insert `employee` with `login = pinfl`.
2. Insert a primary `employment(unit_id, position_id = XODIM, start_date = today)`.
3. Insert the role rows from §3.
4. Write one audit entry `{"op":"created","role":…,"unitId":…}`.

Response: the Employee detail object.

### 5.2 `PATCH /api/v1/employees/{id}` — extended

Accepts any of `fullName`, `phone`, `pinfl`, `role`, `unitId`. Omitted fields are unchanged. `pinfl` cannot be `""` (`"pinfl is required"`). When `pinfl` changes, `login` follows it, unless the person is ADMIN (their login stays fixed for the local form).

- **`unitId` changed** → a transfer as today: close the open primary employment on `today − 1`, open a new one from today with position `XODIM`. If the person is a DEPUTY, move the `HEAD` scope to the new unit. A transfer to the same unit is a no-op.
- **`role` changed** → delete the person's current role rows and insert the rows for the new role. Rules:
  - The last-admin guard (`MSG-18`) applies when an ADMIN becomes something else.
  - Changing a person who is an executor on open tasks to `CONTROLLER` or `ADMIN` flags those tasks `needs_reassign` and notifies the giver with `NTF-13`, as on dismiss.

  Response: Employee detail. Audit `{"op":"updated", "role":…, "unitId":…}` with only the changed keys.

### 5.3 Employee objects

- List item and detail gain `role`: one of the four API values. It is derived from the role rows with precedence ADMIN > CONTROLLER > DEPUTY > EXECUTOR, and is `null` if the person has none.
- They also keep `unitId` and `unitName`. They also gain `blockId` and `blockName`: the top-level ancestor, equal to the unit itself for a block.
- `positionId`, `positionName` and `organizationName` are removed from the list item. The detail keeps `employments[]` as read-only history without position fields.
- `GET /employees` gains a `role` filter.

### 5.4 Endpoints that are removed or restricted

| Endpoint | Change |
|---|---|
| `POST /employees/{id}/employments`, `PATCH /employments/{id}` | **Removed.** Transfers go through `PATCH /employees/{id}`; dismiss closes employments as today. |
| `POST /employees/{id}/roles`, `DELETE /role-assignments/{id}` | **Removed.** Roles go through `POST`/`PATCH /employees`. |
| `POST /employees/{id}/password` | Allowed only when the target is ADMIN (`409 ERR-CONFLICT "only administrators have a password"`). |
| `POST /employees/{id}/identities`, `DELETE /identities/{id}` | Kept in the API, removed from the UI. |
| `/positions` (all) | **Removed** from the router. `XODIM` is seeded by migration. |
| `POST /organizations`, `PATCH /organizations/{id}` | **Removed.** `GET /organizations` stays and returns the single organisation, for older clients during the switch. |

### 5.5 Units

- `GET /api/v1/org-units` — `organizationId` becomes optional and is ignored. The endpoint returns the one tree with `parentId`, `depth` (0 = block, 1 = bo'lim), `sortOrder`, `active`, and a new `memberCount` (current primary employments).
- `POST /api/v1/org-units` — body `{ "name": {…}, "parentId": null | <blockId>, "sortOrder": 0 }`.
  - `parentId` must be null or an active **block** (`"a bo'lim cannot contain another bo'lim"`).
  - `typeId` and `headPositionId` are dropped. The server uses the existing reference types `BLOCK` / `DEPARTMENT` by depth; create them in the migration if they are missing.
  - `staffCount` is dropped.
- `PATCH /api/v1/org-units/{id}` — `name`, `sortOrder`, `active`. Making a unit inactive is refused while it has current members (`409 "move the members first"`) or, for a block, active bo'lims.
- `POST /api/v1/org-units/{id}/move` — only a bo'lim can be moved, and only to another block.
- `POST /structure-import` — refused (409) once any unit exists. That is already the case, since it requires no organisation. Its workbook is not changed by this work. A fresh install creates blocks and bo'lims on the Structure page.

### 5.6 Sign-in (`internal/auth`) — coordinate with the SSO session

- `POST /auth/login` (local password): after the password check succeeds, refuse with the generic bad-credentials error unless the person holds a valid `ADMIN` role. Do not reveal that the account exists.
- The urban.uz callback is unchanged: it matches by `pinfl` and an ACTIVE status. Any role may sign in through SSO, including ADMIN if they have a JShShIR.
- `/auth/dev/*` stays dev-only and is unchanged.

> `internal/auth/` and `internal/server/` are being changed by the parallel SSO work. Implement §5.6 only after that work is merged, or in agreement with it.

## 6. DB changes

New goose migration `00012_simplified_structure.sql`. No tables are dropped.

1. **Seed** `job_position` `XODIM` (`name: {"uz":"Xodim","uz-Cyrl":"Ходим","ru":"Сотрудник"}`, `category = SPECIALIST`, `default_role = EXECUTOR`) if missing.
2. **Seed** unit types `BLOCK`, `DEPARTMENT` in `reference_item` if missing.
3. **`edo_unit_in_scope`** — replace it with the closure-only version. The curator-organisation branch is dropped:
   ```sql
   select exists (select 1 from org_unit_closure where ancestor_id = p_scope and descendant_id = p_unit)
   ```
4. **Constraint** (optional, recommended): a trigger on `org_unit` that refuses a unit at depth > 1. Alternatively enforce it in the service only. The service check is required either way.
5. The data migration in §7.

Columns that stay but are no longer used by the UI: `organization.curator_unit_id`, `in_staff`; `org_unit.head_position_id`, `staff_count`, `type_id` (set by the server); `employee.email`, `password_hash` (ADMIN only); `job_position.*`.

## 7. Migration of existing data

This is the same goose migration as §6. It runs in one transaction and is safe on dev and staging (`council_applications_db`, schema `edo`).

**Target tree** (from sheet "Умумий ҳисобот"). Top-level blocks, in order:

1. Rahbariyat (Rais and anyone attached to him)
2. Раиснинг биринчи ўринбосари — bo'lims 1–7
3. Раис ўринбосари (Рустамбеков) — bo'lims 8–12
4. Раис ўринбосари (вакант) — bo'lims 13–16
5. Комплаенс бўйича ўринбосар (вакант) — bo'lims 17–19
6. Мустақил тузилмалар — bo'lims 20–30

Steps:

1. **Find the root organisation** (`parent_id is null`).
2. **Fold each subordinate organisation into a bo'lim.**
   - Its top unit gets `organization_id = root` and `parent_id = organization.curator_unit_id`.
   - If the curator unit is itself a bo'lim (depth 1), use that bo'lim's block instead.
   - Any units below the top unit are **flattened**: current employments there are moved to the top unit (close + reopen on the migration date), then those units are made inactive.
   - The organisation row gets `active = false, curator_unit_id = null`.
3. **Flatten the root organisation's tree to two levels.**
   - If there is a single committee unit above the blocks, its children become top-level (`parent_id = null`). The committee unit becomes the "Rahbariyat" block if people work in it; otherwise it is made inactive.
   - Any unit deeper than level 1 is flattened into its level-1 ancestor, the same way as in step 2.
4. **Rebuild `org_unit_closure`** for the whole tree. **Set `type_id`** to BLOCK or DEPARTMENT by depth.
5. **Positions**: set every open employment's `position_id = XODIM`. Closed employments keep their history.
6. **Roles** — collapse each ACTIVE person to one role, by precedence:

   | Person had (valid today) | Becomes |
   |---|---|
   | `ADMIN` | ADMIN (other rows deleted) |
   | `GIVER` (any scope) | CONTROLLER: one unscoped `GIVER` |
   | `HEAD` with no scope (Rais) | CONTROLLER (D5) |
   | `HEAD` scoped to a **block** | DEPUTY: `EXECUTOR` + `HEAD` scoped to their own primary unit |
   | `HEAD` scoped to a **bo'lim** (old department heads) | EXECUTOR |
   | `EXECUTOR` only, or no role | EXECUTOR |

   For a DEPUTY whose primary unit is not their old scope block, move them into that block, so the scope = own unit rule holds.

   Expired and future-dated role rows are deleted. LEFT people keep their rows untouched.
7. **Logins**: for non-ADMIN people with a `pinfl`, set `login = pinfl`. People with no `pinfl` keep their login until an admin fills in the JShShIR.
8. **Report**: the migration writes one `audit_log` row (`action = "ORG_CHANGED"`, `details.op = "simplified structure migration"`). Its details list:
   - folded organisations
   - flattened units
   - people whose roles collapsed (old → new)
   - people without `pinfl`
   - people without a unit

**Expected result on the current dev data:** 1 active organisation, 6 blocks, 30 bo'lims, 29 people. `sultanov` is CONTROLLER. The others are DEPUTY or EXECUTOR per the table. Before running it on staging, do a dry run against a copy and compare the report with the sheet.

**Demo seed** (`cmd/devseed`): rebuild it on the new model. One organisation; blocks and bo'lims; Cadastre Agency and Urban Lab as bo'lims; one role per demo user. Update `demo-users.md` to match.

## 8. Effect on task visibility and assignment

- **Nazoratchi**: sees all tasks, as an unscoped GIVER does today. No change for `sultanov`.
- **Rais o'rinbosari**: sees own tasks plus every task with an executor in their block and its bo'lims. This now **includes the former subordinate organisations**, because they are bo'lims of the block. A closed task stays with the unit the executor had at release (BR-064). Tasks released before the migration point to the old top unit of the subordinate organisation, which is now a bo'lim in the block, so they stay visible.
- **Ijrochi**: own tasks only (unchanged).
- **Admin**: no tasks (unchanged).
- **Old department heads** become ijrochi and **lose** the view of their bo'lim's tasks. This is intended (D1).
- **Dashboard and svod** (`internal/dashboard`, `internal/report`): the grouping by `organization.curator_unit_id` (dashboard.go "curated" rows) goes away. Breakdowns are block → bo'lim → person. Remove the curator branches from `ByUnit` and the svod group query.
- **Assignment**: task creation and replace/add-executor endpoints refuse a person without a valid `EXECUTOR` role (`400 ERR-VALIDATION "<name> cannot be an executor"`). Existing tasks whose executor became CONTROLLER or ADMIN in the migration are flagged `needs_reassign`, with no notification during the migration.
- **Late-task notifications to heads** (`internal/job`, `HEAD` recipients) keep working through the DEPUTY's scoped `HEAD` row.

## 9. Acceptance criteria

1. The add dialog shows exactly F.I.O., Telefon, JShShIR, Rol, Bo'lim. Saving creates the person, a primary workplace in the chosen unit and the role rows from §3 in one request. A missing field is refused with a field error.
2. A person added with JShShIR X can sign in through urban.uz with PINFL X and lands with the chosen role.
3. A non-admin cannot sign in with the local login form, even with a correct password. The bootstrap admin can.
4. Changing Rol in the edit dialog replaces the role. For DEPUTY, the HEAD scope equals the person's unit. Changing Bo'lim moves the scope too. The workplace history shows the transfer.
5. Making the last ADMIN something else is refused with `MSG-18`.
6. The Structure page shows one two-level tree. Adding a bo'lim under a bo'lim is refused. Deactivating a bo'lim with members is refused.
7. After the migration on dev: 1 active organisation; Кадастр агентлиги, «Урбан Лаб» and «Урбан Комунитй» are bo'lims of the first-deputy block with their members. No unit is deeper than level 1. Every ACTIVE person has exactly one of the 4 roles. `sultanov` is NAZORATCHI.
8. A DEPUTY placed in the first-deputy block sees a task whose only executor is in Кадастр агентлиги, and does not see a task whose only executor is in another block.
9. The executor picker does not list NAZORATCHI or ADMIN people, and the API refuses them as executors.
10. The dashboard and svod show block → bo'lim breakdowns with no "subordinate organisation" rows.
11. `docs/api-reference.md` is updated for every change in §5, and the existing server tests are updated or replaced accordingly.

## 10. Out of scope

- Changes to task workflow, distribution types or the task card.
- Self-service profile editing beyond `PATCH /me` (language).
- Deleting the unused columns and tables. That can be a later cleanup migration once this has run on staging.
