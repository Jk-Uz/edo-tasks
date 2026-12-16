# Encrypting EDO's data — design

Status: **design agreed, ready to build.** Every decision is numbered (D1, D2, …) so review comments can point at one. Section 14 lists the questions and their answers; section 15 records the answers taken before building.

---

## 1. Goal

Everything EDO stores about the work itself (task texts, results, comments, files, custom field values, drafts, history) is unreadable to anyone who reaches the data **without going through EDO with a proper sign-in**. That includes:

- people with access to the database: DBAs, other services using the same database user, anyone with a `psql` or DataGrip connection;
- anyone holding a database dump, a backup, a WAL archive or a copy of the disk;
- people with access to the file storage (RustFS) or its disks.

At the same time, search, filters, the svod table, the dashboard and the Excel exports keep working.

### 1.1 Not a goal

- **Protecting against someone who controls the running backend.** The backend must decrypt to show a task, so whoever takes over its process or its environment variables can read the data. This is protected by access to the servers and to GitLab CI variables, not by this design.
- **Hiding who the people are.** People's data (the employee table and what belongs to it) stays as it is, as asked (D3).
- **Hiding the shape of the work.** Who gave which task to whom, when, with which deadline and status stays readable to the database, because the reports are built from it (D4).

---

## 2. Why encryption and not hashing

**D1. Contents are encrypted (reversible), not hashed.** A hash cannot be turned back into the text, so a hashed task could never be shown again, not even to its executor. Hashing is used for only one job: a **keyed** hash (HMAC) of words and values, so the database can find matching rows without knowing what they say (section 7).

**D2. Encryption happens in the backend (Go), not in PostgreSQL.**

| Option | Stops a stolen disk | Stops a dump / backup | Stops a DBA or another service on the same DB user | Why not |
|---|---|---|---|---|
| Disk / volume encryption | ✅ | ❌ | ❌ | The database is readable as soon as it runs. |
| `pgcrypto` | ✅ | ✅ | ❌ | The key travels in the SQL text and shows up in `pg_stat_statements`, slow-query and error logs on the database server. |
| **Encryption in the backend, key never sent to the database** | ✅ | ✅ | ✅ | — chosen |

This matters especially in production: EDO lives in the shared database `qurilish_obj_db` and logs in as `qurilish_obj_user`, the **same user as urban-dashboard-api and other urban services**. Today all of those can read EDO's tables.

---

## 3. What is encrypted and what is not

**D3. People's data is not encrypted** (as asked): `employee` (name, login, e-mail, phone, PINFL), `employment`, `role_assignment`, `employee_identity`, `employee_channel` (Telegram chat id), `auth_session` (IP, browser). People search (`org/employee.go`) keeps working as today. Passwords, session tokens and link codes are already hashed, and SSO secrets already encrypted; that doesn't change.

**D4. The structure of the work stays plain**, because every report, dashboard card and access check is built from it in SQL: IDs (task, giver, executor, unit, series), roles, statuses, distribution, recurrence, priority, dates (sent, due, completed, released, removed), flags (`completed_late`, `needs_reassign`), counters, `version`.

**D5. The task number stays plain.** It is printed on paper, said over the phone and searched by substring. It is made from the number template and a counter, not from the task's content.

**D6. Configuration stays plain:** `organization`, `org_unit`, `job_position`, `reference_item`, `custom_field` (definitions, not values), `system_setting`. This is the organisation's own structure, which every user sees in the menus, and the svod groups and sorts by these names in SQL. *Accepted (section 14, Q1).* Encrypting it later is possible but moves the svod's grouping into Go.

**D7. Everything else that holds content is encrypted.** Full list:

| Table.column | Today | After | Searchable how |
|---|---|---|---|
| `task.text` | text | encrypted | word index (section 7.2) |
| `task.basis_doc_no` | text | encrypted | word index (exact number words) |
| `task.custom` | jsonb | encrypted (whole object) | filterable fields: value index (section 7.3) |
| `task_series.text`, `task_series.custom` | text, jsonb | encrypted | — (a series is found through its tasks) |
| `task_draft.payload` | jsonb | encrypted (whole object) | — (only its author opens it) |
| `task_entry.text` (results, additions, co-executor comments, returns, release notes, series decisions) | text | encrypted | — (not searched today) |
| `task_history.comment` | text | encrypted | — |
| `task_history.old_value` / `new_value` | jsonb | stays jsonb; **content fields inside are encrypted** (D8) | — |
| `attachment.file_name` | text | encrypted | — |
| `attachment.sha256` | sha-256 of the file | **HMAC-SHA256** with the index key (D21) | — |
| file contents in RustFS | plain object | encrypted object (section 9) | — |
| `data_change.old_row` / `new_row` | jsonb copy of the row | follows the row: holds ciphertext for encrypted columns (D9) | — |
| `notification.payload` | jsonb | stays jsonb; **`comment` and `reason` inside are encrypted** (found while building, section 16) | — |
| `audit_log.details` | jsonb | stays jsonb; **the file `name` of file actions is encrypted** (section 16) | — |

Not encrypted, with the reason:

| Table.column | Why it stays plain |
|---|---|
| `notification.payload` (other keys) | The task number, a person's name, counts and dates, which the i18n templates and the jobs read. **Rule:** task content goes into a payload only as a sealed key (checked by a test, section 12). |
| `audit_log.details` (other keys) | Administrative actions (users, roles, settings). **Same rule.** |
| `attachment.content_type`, `attachment.size` | Needed for the download and for limits. They reveal the kind and size of a file, not its contents. Accepted. |
| `notification_delivery.error` | Telegram API errors. |

**D8. History values: the shape stays, the content is sealed.** The overdue job (`job/job.go`) writes history and looks it up in pure SQL (`new_value ->> 'dueDate'`), and the database has no key. So `old_value`/`new_value` stay jsonb, and only fields that carry content (`text`, `basisDocNo`, `custom`, comments, file names) hold a sealed string, e.g. `{"text": "enc:v2:…"}`. Statuses, dates and IDs stay readable. The writer (`task/send.go`, `task/update.go`) seals those fields before inserting.

**D9. The change log (`data_change`) needs no change of its own.** Its trigger copies the row as it is stored, so once a column holds ciphertext, the log holds ciphertext too, and `edo_data_change_undo` still works (it puts back the same stored value). Old log lines written before the switch hold plaintext and are rewritten once (section 11, step 5).

---

## 4. Cipher and stored format

**D10. AES-256-GCM**, the same as the existing `internal/secret` package, with a random 96-bit nonce per value. GCM also detects any change to the ciphertext.

**D11. Format of a stored value:** `enc:v2:<key-id>:<base64url(nonce ‖ ciphertext ‖ tag)>`

- `v2` marks the new format; the existing `enc:v1:` values (SSO secrets, provider tokens, cookies) stay on their own key and are not touched.
- `<key-id>` says which data key sealed it, so keys can be rotated without a flag day (section 8.4).
- Text rather than bytea: the same as `enc:v1`, readable in the change log JSON, and the `enc:` prefix lets the code and a `CHECK` constraint tell sealed from plain.

**D12. Associated data = `"<table>.<column>"`.** A value sealed for `task.text` won't open as `task_entry.text`, so ciphertext can't be moved between columns unnoticed. It is not bound to the row ID, because IDs come from `identity` only after the insert, and `edo_data_change_undo` restores whole rows. Someone with write access to the database could still swap texts between two tasks; the change log records who did it.

**D13. Encrypted columns are replaced in place, not added alongside.** `task.text` keeps its name and holds `enc:v2:…`. jsonb columns that are encrypted whole (`task.custom`, `task_series.custom`, `task_draft.payload`) change type to `text`. The one-time conversion (section 11) seals what is there and adds `CHECK (col is null or col = '' or col like 'enc:v2:%')`, which forbids plaintext for good; after it, readers accept sealed values only.

**D14. Empty stays empty.** `NULL` stays `NULL` and is not sealed, so "has a text or not" checks keep working. This reveals only whether a field is filled in.

---

## 5. A crypto package

**D15. New package `internal/crypt`** (next to `internal/secret`, which stays for login secrets):

```go
type Vault interface {
    Seal(field Field, plain string) (string, error)   // "" stays ""
    Open(field Field, sealed string) (string, error)  // plain input is an error (D13)
    SealJSON(field Field, v any) (string, error)
    OpenJSON(field Field, sealed string, v any) error
    Words(text string) []int64                         // section 7.2
    Value(code, value string) int64                    // section 7.3
    FileWriter(w io.Writer) (io.WriteCloser, FileKey, error)  // section 9
    FileReader(r io.Reader, k FileKey) (io.Reader, error)
}
type Field string // "task.text", "task_entry.text", …: the associated data, one constant per column
```

Every repository that reads or writes a column from the D7 list goes through it. There is one place to look for "is it sealed", and a test lists the columns (section 12).

---

## 6. What changes in reads and writes

| Place | Today | After |
|---|---|---|
| Task list preview (`task/read.go`, `task/recur.go`) | `left(plainSQL(t.text), 200)` in SQL | Load the sealed text for the page's rows (≤ 100), open in Go, replace `[[img:N]]` and cut to 200 characters in Go. |
| Task card, entries, history | read columns | open after `Scan`. |
| Excel export (`report/report.go`) | text and result text in the SQL result | same query; open text, result text and custom fields per row in Go before writing the cell. Up to `maxExportRows` rows, each well under a millisecond. |
| Svod and dashboard | counts by status, unit, executor, date, reference names | **no change**: they use only D4/D6 columns. |
| Custom field columns in the list (`show_in_list`) | from `t.custom` jsonb | open `t.custom` in Go. |
| Search and filters | `ilike`, `custom ->>` | section 7. |
| Sorting | by number, dates, names | no change; nothing sorts by an encrypted column today. **Rule:** no sort by an encrypted column; if ever needed, sort in Go within the filtered set. |

---

## 7. Search

### 7.1 What changes for users

Today the search box finds a substring of the number or the text (`ilike '%q%'`).

**D16. Number: unchanged** (plain, substring).

**D17. Text: words and word beginnings instead of any substring.** "shartnoma", "shartn" and "Toshkent shahr" find a task containing "shartnomasi … Toshkent shahridagi" ("shahar" does not: it is not the beginning of "shahridagi"); "artnom" (from the middle of a word) does not. Several words mean all of them (AND), as today's single substring roughly did. *Accepted (section 14, Q2).*

Why not keep substring search:
- Substring matching over ciphertext needs an index of every 3-letter piece (trigram blind index). In a single-language corpus the frequency of pieces is enough to guess much of the text back, which defeats the purpose.
- Decrypting everything the user may see and filtering in Go breaks paging and the total count, and gets slower as the archive grows.

### 7.2 Word index

**D18.** A column `task.search_words bigint[]` with a GIN index, filled by the backend on every insert and update of `text` or `basis_doc_no`:

1. **Normalise:** Unicode NFKC; lowercase; Uzbek Cyrillic transliterated to Latin (so a query in either alphabet finds a text in either: today it doesn't); the apostrophe variants of oʻ/gʻ/ʼ (`'`, `‘`, `ʻ`, `’`, `` ` ``) unified; `[[img:N]]` markers dropped.
2. **Split** on anything that is not a letter or digit.
3. **For each word**, take its beginnings of 3 to 20 characters (a word shorter than 3 gives itself), so "shartnoma" gives `sha`, `shar`, …, `shartnoma`.
4. **Each beginning → `HMAC-SHA256(index_key, piece)`**, first 8 bytes as a `bigint`. Duplicates removed.

Query: the same normalisation of the search box; each word → its own token (cut to 20 characters); `where t.search_words @> $tokens`, combined with the number condition by `or` as today. A 64-bit token gives a false match about once in 10¹⁰ pairs. A false match is harmless: one extra row in the list.

What the index reveals to someone with the database but no key: which tasks share a word beginning, and how often a token occurs. Not the words themselves: without the index key a token can't be computed from a dictionary. The key is per installation (D24), so tokens can't be compared between buyers.

**D19. Results, comments and file names are not indexed**, the same as today: only the task text and, newly, the basis document number.

Entries (`task_entry`: results, additions, co-executor comments, returns, release notes, series decisions) **must not be added to `task.search_words`.** Each entry has its own readers (`task/entries.go`, BR-055, BR-057): a co-executor may not read the main executor's result, an equal executor not the others' results, a head with a scope only entries of executors inside it. A word from an entry in the task's index would let a reader find the task by a result they may not read, which reveals that result's content through search.

If entries become searchable (Q3), it is done as:
- `task_entry.search_words bigint[]` (GIN), filled the same way as D18, one array per entry;
- the search adds `or exists (select 1 from task_entry n where n.task_id = t.id and n.search_words @> $tokens and <the reader's entry condition>)`, using the same `EntryCondition` that `Entries` uses, so search and reading can never disagree;
- withdrawn entries match only for the readers who may still see them (their author and the giver), as in `Entries`;
- a test for each role checks that a word found only in an entry they can't read does not find the task.

This is a separate piece of work of its own, not a small addition.

### 7.3 Custom field filters

**D20.** Fields marked `filterable` are filtered by equality today (`t.custom ->> code = v`, `?` for multi-select). Replaced by `task.custom_index bigint[]` (GIN): for each filterable field with a value, `HMAC(index_key, code ‖ 0x00 ‖ normalised value)` (one per option for multi-select). The filter is `custom_index @> array[token]`.

- When an admin makes a field filterable (or stops), `custom_index` is recomputed for all tasks in the same request. With a few hundred tasks this takes well under a second, so there is no background job and nothing for the admin screen to explain (D56).
- Range filters on NUMBER/DATE fields don't exist today and would not work on this index; adding them means keeping that field plain, a decision per field.

**D21. `attachment.sha256` becomes `HMAC-SHA256(index_key, file bytes)`.** A plain sha-256 lets anyone with the database confirm "this known document is attached to task X". The keyed hash keeps its uses (integrity, finding the same file) without that.

---

## 8. Keys

### 8.1 Hierarchy

**D22. Envelope encryption, two levels:**

```
master key (KEK)   — 32 random bytes, outside the database, never written to it
   └─ wraps data keys (DEK), stored in table data_key:
        id, purpose ('DATA' | 'INDEX'), wrapped (AES-256-GCM under the KEK), created_at, retired_at
           ├─ DATA  key: seals the D7 columns and the file keys
           └─ INDEX key: the HMAC key for search_words, custom_index and attachment hashes
```

**D23. Separate keys per purpose.** The index key, the data key and the existing `auth.secret-key` (login secrets) are different keys. Leaking one doesn't open the others, and each rotates on its own.

**D24. One set of keys per installation.** EDO already runs one installation (own database or schema) per buyer, so the installation is the boundary; there is no need for a key per organisation inside an installation.

### 8.2 Where the master key lives

**D25. `EDO_DATA_MASTER_KEY`, a GitLab CI/CD variable (masked, protected), per environment**, passed to the container the way `EDO_SECRET_KEY` is today. Never a default in `configs/*.yml`, never in the repository, never in the database, never in a log line. There is no KMS or Vault in this infrastructure today. The master key is read behind a small interface (`KeySource`), so Vault or an HSM can replace the variable later without touching anything else.

**D26. The backend refuses to start** when the master key is missing or does not open the stored data keys. Running without the key would mean writing plaintext again.

**D27. On first start with a master key and an empty `data_key` table**, the backend makes the DATA and INDEX keys and stores them wrapped. Staging and production get **different master keys**; a staging dump is useless in production and vice versa.

### 8.3 Backup of the master key

**D28. Losing the master key loses all encrypted data, permanently.** So:

- The production master key is written down once (printed, or on two encrypted USB sticks) and kept sealed by **two named people**, in two places, off the servers (section 14, Q4).
- The database backup and the master key are **never kept together**; a backup is useless without the key, which is the point.
- The restore runbook (section 13) starts with "get the master key".

### 8.4 Rotation

**D29. Data key rotation:** a new DATA key is made and used for all new writes (its id goes into the `enc:v2:<key-id>:` prefix). A background job re-seals old values in batches, then the old key gets `retired_at`. When: yearly, and at once if a key may have leaked.

**D30. Master key rotation:** re-wrap the few rows of `data_key` under the new master key in one transaction. No data is touched. When: whenever someone who knew it leaves, or yearly.

**D31. Index key rotation** (only if it leaks): a new INDEX key; a job recomputes `search_words`, `custom_index` and attachment hashes from the opened values into new columns, then switches over. Search answers from the old index until the switch.

---

## 9. Files

**D32. Files are encrypted by the backend before they reach RustFS**, not with RustFS's own server-side encryption, which would let anyone with the RustFS root key read them.

- Each file gets its own random 256-bit file key. The file key is sealed with the DATA key and stored in `attachment.file_key` (new column).
- The file is encrypted in **64 KiB chunks**, each AES-256-GCM with a nonce made from a per-file random prefix and the chunk number, and the last chunk marked as last. A download streams and decrypts chunk by chunk, so a 50 MB file is never held in memory and a cut or reordered file is detected.
- Several attachment rows can share one stored object (copying a draft's files to the task, `task/files.go`); they share its `file_key` too.

**D33. Downloads always go through the backend.** That is already so (no presigned URLs today) and must stay so: the browser can't decrypt.

**D34. ClamAV scans the plaintext.** The scan job (`file/file.go`) reads the object through `FileReader` and streams the decrypted bytes to clamd. Clamd must run next to the backend, never on another host over a plain network. ClamAV is **not enabled** on staging or production today (`CLAMAV_ADDR` is empty, and nothing in the deploy sets it), so uploads are not virus-scanned; the scan path is still built to read encrypted files, so turning it on later needs no change here.

**D35. Image previews inside the text (`[[img:N]]`)** are attachments and follow the same path.

---

## 10. Where plaintext still leaks, and the rules for each

| Where | Decision |
|---|---|
| **Telegram** | **D36.** Messages carry **only the notice (task number, names, dates) and a link**, whatever `telegram.detail_level` says. Before this work `FULL` added the first 300 characters of the task text; that is removed (decided 16 December 2026, section 16). The setting is still accepted so the settings screen keeps working, but has no effect. The Telegram service has no data key at all, so it cannot send content by mistake. Comments and reasons in the payload are sealed and no template uses them. |
| **Application logs** | **D37.** No request or response bodies are logged; errors never include a field's value. Values from D7 columns are never put into a log line. Reviewed once at implementation, then by the column test. |
| **Database server logs** | **D38.** Values reach the database only sealed, so `log_statement`, slow-query logs and `pg_stat_statements` see ciphertext and tokens. Nothing to configure. |
| **Old row versions** | **D39.** An `UPDATE` leaves the old plaintext row version on disk until vacuum. After the backfill: `VACUUM FULL` on every table in D7 and on `data_change`, `task_history`. |
| **Backups and WAL archives taken before the switch** | **D40.** They hold plaintext for as long as they are kept. Ask the owners of the shared database for their retention, and say in the go-live note on which date the last plaintext backup expires. Delete earlier staging dumps on our side. |
| **Excel files people download** | **D41.** Out of scope: once a user with rights exports, the file is theirs to protect. Exports are already in `audit_log`. |
| **Browser** | Out of scope: the user is signed in and allowed to see it. |

---

## 11. Migration

**D47. One release, converted in one planned outage.** Production holds fewer than 200 tasks and an outage is acceptable, so there is no long period where plain and sealed values live side by side, no "search both ways", and no manual backfill command. (An earlier draft had six separate releases; that was for a large archive that can't stop.)

The new version converts the data **by itself, at its first start**, after the goose migrations and before it opens its port. It is safe to start again at any point: every step skips what is already done.

1. **Schema** (goose SQL, as usual): `data_key` table; new columns `task.search_words`, `task.custom_index`, `attachment.file_key`; jsonb columns that become text (D13) change type (`using col::text`); the GIN index `task_custom` is dropped.
2. **Keys:** open or create the DATA and INDEX keys with `EDO_DATA_MASTER_KEY` (D26, D27).
3. **Files:** each attachment without `file_key` is read from RustFS, written back encrypted under a new storage key, the row is pointed at the new object, then the old object is deleted. A crash in between leaves at worst an orphan object, which the existing cleanup removes.
4. **Rows, in one transaction** that first takes `lock table … in exclusive mode` on every D7 table, so nothing can write plaintext meanwhile: seal every plain value, fill `search_words` and `custom_index`, replace `attachment.sha256` (D21), then add `CHECK (col is null or col = '' or col like 'enc:v2:%')` on every D7 column. From this moment the database itself refuses plaintext, also from an old container still running during the deploy (the deploy uses `start-first`), which would get errors for those few seconds: acceptable inside the outage.
5. **Append-only tables (D42).** In the same transaction, `task_history`, `data_change` and, only if a check finds task content in it, `audit_log` have their content fields sealed once, with their `*_append_only` trigger disabled for that transaction only, and an `audit_log` line saying what was done and why. This is the single documented exception to "kept forever, never changed": the values keep their meaning, only their storage changes.
6. **`VACUUM FULL`** on the D7 tables, `task_history` and `data_change` (D39), outside the transaction. Seconds at this size.
7. **Marker:** a row in `system_setting` (`crypt.converted_at`) so later starts skip steps 3–6 at once.

The code contains no "read plain or sealed" path after this release: readers expect sealed values only, and the conversion is the one place that handles plaintext.

**D43. Staging first.** The same release goes to staging, is checked (section 12), and only then to production, in the outage, following [data-encryption-devops.md](data-encryption-devops.md).

**D44. Rollback:** after step 4, the previous version would show `enc:v2:…` instead of texts. The way back is the **database backup and RustFS copy taken right before the deploy** (the DevOps instructions make it a required step); after go-live, problems are fixed forward. That backup holds plaintext: it is deleted once production has been checked (D53).

---

## 12. Tests and checks

- **Unit:** seal/open round trip; tampered, foreign-key and wrong-field values fail; key rotation reads old and new; the file stream catches cut, reordered and changed chunks; normalisation (Cyrillic ↔ Latin, apostrophes, case) gives equal tokens.
- **Column list test:** a table in the test lists every D7 column; the test creates a task with every field filled, then reads the raw rows and fails if any listed column holds a value without `enc:v2:`. Whoever adds a new content column adds it to this list.
- **Payload test:** renders every notification type and audit action with a task whose text contains a marker word; fails if the marker appears in a payload, a Telegram message or `audit_log.details`.
- **Plaintext detector:** the `CHECK` constraints are the detector for the database: no plaintext can be stored. For files, the backend logs at every start how many attachments have no `file_key`; anything but 0 after the conversion is an error. (`cmd/stafftool` has been deleted, see D59.)
- **Conversion test:** a test database filled with plaintext rows of every D7 column, history, change log lines and files in a local directory; the conversion runs; every value opens to the original, search finds the expected tasks, and a second run changes nothing.
- **Search:** the existing search tests rewritten for word semantics, plus Cyrillic/Latin cases.
- **Speed:** list page, search and export on staging, before and after; acceptable if each stays under 1.5× today's time (accepted).

---

## 13. Operations

- **New installation:** generate the master key (`openssl rand -base64 32`), put it in the CI variable, make its sealed copies (D28), deploy.
- **Restore from backup:** 1) get the master key of *that* installation; 2) restore the database; 3) start: the backend opens `data_key` with the master key, or refuses (D26).
- **Someone with the master key leaves:** master key rotation (D30), new sealed copies.
- **Suspected leak of the database:** data key rotation (D29); if the index key may be out too, D31.
- **Reading data outside the app** (support, legal request): only through the backend's own API with an account that has the rights, which leaves the usual audit trail. There is deliberately no "decrypt this column" tool.

### 13.1 Before any of this: secrets in the repository

**D45. This design is worthless while the keys sit in Git.** `edo-backend/configs/application-Production.yml` currently holds, as defaults, the production database password, `auth.secret-key`, the RustFS key, the population register password, the SSO client secret and the first admin's password. Anyone who can read the repository can read the production database.

*Postponed (D49): the DevOps team does this after the encryption release; until then the defaults stay. The master key is the exception and never gets a default.*

What has to be done:
- remove every secret default from `configs/*.yml` (keep only the variable names), so a missing variable fails the start instead of silently using the committed value;
- **change** each of those secrets (they are in the Git history forever), and set the new values only as GitLab CI variables;
- **D46.** ask for an EDO-only database user in production with rights only on schema `urbanlab_edo`, instead of sharing `qurilish_obj_user` with the other urban services.

---

## 14. Open questions

| # | Question | Answer |
|---|---|---|
| Q1 | Do org units, organisations, positions and references stay plain (D6)? | **Decided: yes.** They're the visible structure and the svod groups by them. |
| Q2 | Is "words and word beginnings" acceptable instead of any substring (D17)? | **Decided: yes**, with Cyrillic ↔ Latin matching as a gain. |
| Q3 | Should results and comments become searchable too (D19)? | **Decided: not now.** Possible later as a separate piece of work: an index on each entry, filtered by the same visibility rules as reading entries (D19). |
| Q4 | Who are the two keepers of the production master key (D28)? | **Decided:** the DevOps team and the team lead (D52). |
| Q5 | Can we get an EDO-only database user in production (D46), and what is the shared database's backup retention (D40)? | **Open.** No information yet; DevOps to find out (D53). |
| Q6 | Any custom field that needs range filters (D20)? | **Decided: none.** Custom fields may be removed altogether one day (D56). |
| Q7 | What happens to the uncommitted `cmd/stafftool`? | **Deleted** (D59). |

---

## 15. Answers taken before building (16 December 2026)

**D47.** Production is live, with real tasks and users, and holds **fewer than 200 tasks**; outages are acceptable. Hence the single-release conversion of section 11.

**D48. Delivery:** all of this work on **one branch, one merge request**, staging first, docs updated in the same merge request.

**D49. Secret defaults stay in `configs/*.yml` for now** (D45 is not done in this work). The DevOps team moves them into GitLab variables and replaces them later; until then the existing defaults are used. One exception, not negotiable: **`EDO_DATA_MASTER_KEY` never has a default in the repository**: with it in Git the encryption protects nothing. Note that encryption already reduces the damage of the committed database password: whoever uses it now sees only ciphertext of the work.

**D50. Keys are set by the DevOps team** together with our team, following [data-encryption-devops.md](data-encryption-devops.md): `EDO_STG_DATA_MASTER_KEY` and `EDO_PROD_DATA_MASTER_KEY` in GitLab, passed to the container as `EDO_DATA_MASTER_KEY` by `.gitlab/scripts/service-deploy.sh`.

**D51. Frontend:** owned by another team, in another repository. Nothing in the frontend is changed by us; they get [data-encryption-frontend.md](data-encryption-frontend.md). The API's shape does not change.

**D52. Master key keepers:** the DevOps team and the team lead (D28).

**D53. Backups:** nobody knows the retention of the shared database's backups and WAL archives. Until DevOps finds out, assume **every backup taken before go-live holds plaintext for an unknown time**: an accepted, recorded risk. The backup taken right before the deploy (D44) is deleted by DevOps once production has been checked.

**D54. Installations:** only staging and production.

**D55. ClamAV:** not enabled anywhere (D34); not part of this work.

**D56. Custom fields:** may be removed one day, so they get the simplest treatment: the whole object sealed, the equality index for filterable fields recomputed synchronously (D20), no further investment.

**D57. Users are told about the new search** (words and word beginnings, Cyrillic ↔ Latin) by the team, by hand; nothing in the code announces it.

**D58. Speed:** at most 1.5× today's time for list, search and export, as proposed.

**D59. `cmd/stafftool`** (Q7) is an untracked, never-committed helper in the working copy: it checks PINFLs against the population register, creates units and employees from a plan file, imports tasks from a plan file, deactivates units, sets roles, and moves the database to a given migration version. This work neither uses nor changes it. After encryption its task import still sends tasks through `task.Service`, so they get encrypted, but its duplicate check (`where basis_doc_no = $1 and text = $2`) can no longer match anything, so a re-run would import the same tasks twice. **Decision: deleted.** It was never committed, so nothing in the repository depends on it.

---

## 16. What building found (16 December 2026)

Where the code differs from the text above, the code and this section are right.

- **Notification payloads held content.** Returns, releases, series decisions, deadline changes and reopening put the giver's `comment` or `reason` into `notification.payload`. These two keys are sealed (`notification.payload` as associated data); everything else in the payload stays readable for the templates and jobs. The notification list opens them.
- **Audit details held file names.** `FILE_DOWNLOADED` and `FILE_REJECTED` wrote the file name. It is sealed (`audit_log.details`); the audit log viewer opens it. The change log viewer (`/data-changes`) shows stored values as they are, i.e. ciphertext.
- **Telegram sent the task text** with the `FULL` detail level, which an earlier draft missed. **Decided: number and link only** (D36); `FULL` no longer adds the text.
- **Empty strings** are stored as they are, like `NULL` (D14); the `CHECK` constraints accept `''` too.
- **Word splitting:** letters and digits also split words, so `№45-B` gives `45` and `b` (NFKC turns `№` into `No`). Word beginnings start at 3 characters, except whole short words, which are indexed too.
- **The D17 example** was wrong and is corrected: "shahar" does not find "shahridagi".
- **The conversion** also seals the change log (`data_change`) copies of the rows it changes, since its own updates write the plain old row into the log; that rewrite runs last, in the same transaction. A file whose object is missing from storage is left without `file_key` and logged, not a reason to stop.
- **Custom field deletion** checked `custom ? code` in SQL; it now opens the values in Go, inside a transaction that locks `task` and `task_series` for writes.
- **Not built in this release:** key rotation jobs and commands (D29–D31). The format and the key table already carry key ids, and old keys are read, so rotation can be added without touching stored data. Entry search (Q3) is not built, as decided.

