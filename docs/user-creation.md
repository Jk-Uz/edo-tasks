# EDO — how people are added and how they sign in

As of 8 December 2026. The full rules are in `docs/api-reference.md`: `POST /api/v1/employees` and the endpoints after it. The sign-in itself is in `docs/staging-host-and-auth.md`.

## 1. The short version

1. An **administrator adds the person** in Boshqaruv → Xodimlar with four fields: F.I.O., phone, PINFL, bo'lim.
2. The **SSO administrator gives them `EDO_*` roles in urban.uz** (§4). Roles come **only** from there.
3. The person **signs in through urban.uz** (E-imzo). EDO finds them **by PINFL** and copies their `EDO_*` roles.

Nobody is created automatically at sign-in. Two refusals are possible:
- `403 AUTH-NOT-REGISTERED`: no active EDO employee has that PINFL.
- `403 AUTH-NO-ROLE`: the employee exists, but the urban.uz account has no `EDO_*` role.

**Until a person has signed in once, they have no roles in EDO.** They don't appear in the executor picker and can't be given tasks yet.

This is how it works whenever the urban.uz sign-in is on (staging). An installation without it (local tests, a stand with no SSO) still sets roles in the staff form, as described in the API reference.

## 2. Adding a person

**Screen:** Boshqaruv → Xodimlar → Qo'shish.
**API:** `POST /api/v1/employees` (administrators only).

```json
{ "fullName": "Karimov Aziz Botirovich", "phone": "+998 90 123-45-67", "pinfl": "12345678901234", "unitId": 12 }
```

| Field | Required | Rules |
|---|---|---|
| `fullName` | yes | 1–200 characters, trimmed |
| `phone` | yes | `+998` and 9 digits, or 9 digits alone. Spaces, `-`, `(`, `)` are ignored. Stored as `+998XXXXXXXXX`. Need not be unique. |
| `pinfl` | yes | Exactly 14 digits, unique. It is how urban.uz sign-in finds the person, and it also becomes their login. |
| `unitId` | yes | An active unit: a block, a department or a bo'lim. List: `GET /api/v1/org-units` |

**Fields ignored if sent:** `role`, `userRoles`, `login`, `email`, `locale` and `password`. Roles come from urban.uz. The login is the PINFL, the language starts as `uz`, and nobody gets a password here (see §5).

**What is written,** in one transaction:
- the `employee` row, with `login = pinfl`;
- a primary workplace in `unitId` from today, with position `XODIM`;
- no role rows: they are written at the first sign-in;
- an audit entry: `employee`, `{"op": "created", "unitId"}`.

**Errors:**

| HTTP | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | A field is missing: `fullName, phone, pinfl and unitId are required` |
| 400 | `ERR-VALIDATION` | Bad phone, PINFL not 14 digits, or no such active unit |
| 400 | `ERR-VALIDATION` | `pinfl is already used by another employee` |
| 400 | `MSG-17` | The PINFL is already an administrator's own login |
| 403 | `AUTH-FORBIDDEN` | The caller is not an administrator |

A frontend that still sends the old form (login, email, password and no unitId) gets the first error.

## 3. Roles

A person may hold **several roles at once**, for example Nazoratchi and Ijrochi: they give tasks and can be given them. The employee object lists them in `userRoles`, strongest first. `role` is still there and gives the strongest one. A deputy already executes, so Ijrochi next to Rais o'rinbosari is folded into it. The staff form shows the roles read-only.

| Role (API) | In the UI | Stored in `role_assignment` | Sees | Gives tasks | Does tasks |
|---|---|---|---|---|---|
| `ADMIN` | Administrator | `ADMIN` | administration only, no tasks | no | no |
| `CONTROLLER` | Nazoratchi | `GIVER` | all tasks | yes | no |
| `DEPUTY` | Rais o'rinbosari | `EXECUTOR` + `HEAD` of their own bo'lim | own tasks, plus those of people in their bo'lim and below | no | yes |
| `EXECUTOR` | Ijrochi | `EXECUTOR` | own tasks | no | yes |

Every role a person has is stored in `role_assignment`. The task pickers, the dashboard, the background jobs and the executor checks all read it from there.

## 4. Roles from urban.uz

The SSO administrator gives a person one or more of these roles in user-api (client 2865):

| urban.uz role | EDO role |
|---|---|
| `EDO_ADMIN` | `ADMIN` |
| `EDO_NAZORATCHI` | `CONTROLLER` |
| `EDO_RAIS_ORINBOSARI` | `DEPUTY`, head of their current bo'lim |
| `EDO_IJROCHI` | `EXECUTOR` |

- **When:** the role is copied when EDO reads the account from user-api: at sign-in, then at most once every 30 s.
- **Several roles:** every `EDO_*` role of the account is copied (for example `EDO_NAZORATCHI` + `EDO_IJROCHI` → Nazoratchi and Ijrochi).
- **None:** every role in EDO is removed, and the person is refused with `403 AUTH-NO-ROLE`.
- **Not edited in EDO:** `role` / `userRoles` sent to `POST`/`PATCH /employees` are ignored. Name, phone, PINFL and bo'lim are still edited in EDO. Someone synced from urban.uz has `roleSource: "URBAN"`.
- **Side effects of a change:**
  - a non-administrator loses any password, and their login becomes their PINFL;
  - someone who loses every executing role (Ijrochi and Rais o'rinbosari) has their open tasks flagged for the giver to reassign (NTF-13);
  - the change is written to the audit log (`ORG_CHANGED`, `source: "urban"`).
- **Last administrator:** never demoted this way.
- **`admin` (password login):** has no urban.uz account; its ADMIN role is set when the server creates it (§5) and stays.

## 5. Signing in

| Who | How |
|---|---|
| Everyone | **urban.uz**. EDO accepts any of: the shared `urban_at` cookie, `Authorization: Bearer <token>`, or the code from `GET /api/v1/auth/ticket/{code}`. Matched by PINFL. |
| Administrators, in addition | **Login and password** (`POST /api/v1/auth/login`). The password is set by another administrator with `POST /api/v1/employees/{id}/password` (at least 10 characters). Anyone else is refused with `401 AUTH-INVALID-CREDENTIALS`, even with the right password. |

The first administrator (`admin`) is created when the server starts and finds no active administrator. Its login and password come from `auth.bootstrap-admin` in the profile's config (`EDO_ADMIN_LOGIN` / `EDO_ADMIN_PASSWORD`).

## 6. Changing and removing

| What | How |
|---|---|
| Edit | `PATCH /api/v1/employees/{id}` with name, phone, PINFL or `unitId`. A new `unitId` is a transfer from today; a deputy's head scope follows it. Roles are changed in urban.uz only. |
| Dismiss | `POST /api/v1/employees/{id}/dismiss`. The status becomes `LEFT`, sessions end, and open tasks are flagged for reassignment. The record and history stay. |
| Sign out everywhere | `POST /api/v1/employees/{id}/sessions/revoke` |

## 7. Checklist for a new person

1. Get their **PINFL** (JShShIR, 14 digits). Without it they cannot sign in.
2. Add them with their bo'lim (§2).
3. Ask the SSO administrator to give them their `EDO_*` roles in urban.uz (§4).
4. They sign in through urban.uz once. Only then can they be given tasks.
5. Refused? Check the audit log for `LOGIN_REFUSED`. It shows the urban.uz name and user id of the account that tried, and the reason: no employee with that PINFL, or no `EDO_*` role.

## 8. Code

| File | What |
|---|---|
| `edo-backend/internal/org/employee.go` | add, edit, dismiss; role → `role_assignment` |
| `edo-backend/internal/auth/urban.go` | urban.uz account, matching by PINFL |
| `edo-backend/internal/auth/urban_roles.go` | `EDO_*` roles → `role_assignment`, `role_source` |
| `edo-backend/internal/migrations/sql/00012_simplified_structure.sql`, `00013_role_source.sql` | the four roles; `employee.role_source` |
| `edo-frontend/src/features/admin/employees.tsx` | the add/edit form |
