# Name by PINFL — how to use it

EDO takes an employee's Ф.И.О. from the state population register (Аҳоли реестри), the same register urban-dashboard-api reads for `/api/exchange/fiz-own`. EDO asks the register itself; it does not call urban-dashboard-api.

## 1. Switch it on (once per installation)

Set two environment variables, the register account (the same one as `api.fizOwn` in urban-dashboard-api):

| Variable | Staging: GitLab CI/CD variable (masked) |
|---|---|
| `REESTR_USERNAME` | `EDO_STG_REESTR_USERNAME` |
| `REESTR_PASSWORD` | `EDO_STG_REESTR_PASSWORD` |

Redeploy after setting them. The addresses have defaults (`REESTR_LOGIN_URL`, `REESTR_SERVICE_URL` → `172.24.58.11:11765`); change them only if the register moves.

Without the two variables the register is **off**: the lookup answers 503 and the name typed in the form is used, as before.

## 2. Look a person up

```
GET /api/v1/employees/lookup?pinfl=31207850120012
```

Administrators only.

```json
{
  "success": true,
  "data": {
    "pinfl": "31207850120012",
    "fullName": "Abduraximov Muxammadyusuf Maxammatjon o'g'li",
    "fullNameRu": "Абдурахимов Мухаммадюсуф Махамматжон угли",
    "lastName": "ABDURAXIMOV",
    "firstName": "MUXAMMADYUSUF",
    "middleName": "MAXAMMATJON O'G'LI",
    "birthDate": "1985-07-12",
    "employee": null
  }
}
```

- `fullName` — what EDO will save as the employee's name.
- `employee` — `{ "id": 33, "fullName": "…" }` when an active employee already has this PINFL (adding another one will fail).

| Answer | Meaning |
|---|---|
| 200 | found |
| 400 `ERR-VALIDATION` | the PINFL is not 14 digits |
| 404 `PINFL-NOT-FOUND` | the register has nobody with this PINFL |
| 502 `PINFL-LOOKUP-FAILED` | the register does not answer or refused EDO's login |
| 503 `PINFL-LOOKUP-OFF` | the register is not switched on (step 1) |

## 3. Add an employee

```
POST /api/v1/employees
{ "pinfl": "31207850120012", "phone": "+998 90 123 45 67", "userRoles": ["EXECUTOR"], "unitId": 12 }
```

`phone` is optional (leave it out or send `""` for none).

With the register on, **`fullName` is not needed and is ignored if sent**: EDO reads the name for the PINFL and saves that. If the register has nobody with the PINFL (404) or does not answer (502), nobody is added.

With the register off, `fullName` is required and saved as sent.

## 4. Change an employee

```
PATCH /api/v1/employees/33
{ "pinfl": "50101950110033" }
```

With the register on:

- a new `pinfl` → the name is read again for it and replaces the old one;
- `fullName` is ignored, alone or with other fields — the name cannot be typed by hand;
- other fields (`phone`, `unitId`, roles) change as before.

With the register off, `fullName` changes the name as before.

## 5. In the staff form

1. Type the PINFL (first field, 14 digits).
2. On the 14th digit the form asks `/employees/lookup`:
   - «Аҳоли реестридан қидирилмоқда…» while it asks;
   - «Реестрда: Abduraximov …» — Ф.И.О. is filled in and locked, with «Ф.И.О. аҳоли реестридан олинади» under it;
   - «Бу ЖШШИР ходимга берилган: …» — the PINFL is already an employee's;
   - the server's message (not found / register down / off) — Ф.И.О. stays open; with the register off it is typed by hand.
3. Choose the bo'lim (phone is optional), save.

## 6. Good to know

- Names come back as EDO writes them: capitals turned into `Abduraximov Muxammadyusuf Maxammatjon o'g'li`; `o'g'li` and `qizi` in small letters.
- Only the name and birth date are used. Passport, address, contacts and TIN from the register are not returned, logged or stored.
- Every request to the register is in the audit log: action `PINFL_LOOKUP`, the PINFL masked (`3120******0012`), `{"found": true|false}`.
- EDO keeps the register's login token in memory and logs in again only when the register refuses it.

Full reference: [api-reference.md](api-reference.md) → `GET /api/v1/employees/lookup`, `POST /api/v1/employees`, `PATCH /api/v1/employees/{id}`.
