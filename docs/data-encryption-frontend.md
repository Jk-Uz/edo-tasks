# Encryption release — notes for the frontend team

For: the team that owns the EDO frontend. Background: [data-encryption.md](data-encryption.md).

**Short version: the API does not change.** Same endpoints, same parameters, same response fields. Nothing breaks if you do nothing. One behaviour changes (task search), and we suggest one small text change in the UI.

---

## 1. What the release does

The backend now stores task texts, results, comments, custom field values, drafts, history comments, file names and file contents encrypted. The browser still receives normal readable values: decryption happens in the backend for users who have the right to see the data. You will never receive an `enc:…` string in a response. If you ever do, that's a backend bug: please report it to us.

## 2. What changes: task search (`q`)

Affected: the `q` parameter wherever the task filter is accepted: the task list (`GET /api/v1/tasks`), the Excel export (`tasks.xlsx`), and the svod and dashboard endpoints when they are given `q`.

| | Before | After |
|---|---|---|
| Task number | any part of the number | **unchanged**: any part of the number |
| Task text | any part of the text, even from the middle of a word | **whole words or the beginning of words** |
| Several words | treated as one piece of text | **every** word must be found, in any order |
| Uzbek Cyrillic vs Latin | a query finds only text in the same alphabet | **either alphabet finds both**: `шартнома` finds `shartnoma` and vice versa |
| `oʻ`, `gʻ` apostrophes | `'`, `‘`, `ʻ`, `’` were different characters | all treated as the same |
| Basis document number | not searched | **searched** (as words) |
| Results and comments | not searched | not searched (unchanged) |

Examples, for a task whose text is *"Toshkent shahridagi shartnomasi bo'yicha hisobot"*:

| Query | Before | After |
|---|---|---|
| `shartnoma` | found | found (beginning of `shartnomasi`) |
| `Тошкент шаҳр` | not found | found (`shahr` begins `shahridagi`; `шаҳар` would not) |
| `hisobot toshkent` | not found (not one piece of text) | found (both words, any order) |
| `artnom` | found | **not found** (middle of a word) |
| `sh` | found | only tasks with the whole word `sh` (word beginnings count from 3 letters) |

## 3. Suggested UI change

Add a hint under or inside the task search box (placeholder or helper text) so users aren't surprised. Suggested texts, to be checked by your translator:

| Locale | Text |
|---|---|
| `uz` | Raqam yoki matndagi so‘zlar bo‘yicha qidiruv. So‘z boshini yozish kifoya (kamida 3 harf). |
| `uz-Cyrl` | Рақам ёки матндаги сўзлар бўйича қидирув. Сўз бошини ёзиш кифоя (камида 3 ҳарф). |
| `ru` | Поиск по номеру или словам текста. Достаточно начала слова (не меньше 3 букв). |

Optional: don't send `q` while the user has typed only one or two letters of a word, since that only matches a whole one- or two-letter word.

Users will also be told about the new search by our team directly.

**Telegram detail level (administrator settings).** Telegram messages now carry only the notice and a link to the task, never the task text. The setting `telegram.detail_level` (`MINIMAL` / `FULL`) is still accepted and returned, so nothing breaks, but `FULL` no longer adds anything. Please remove the choice from the settings screen, or label it as having no effect. The setting may be removed from the API in a later release; we will tell you before.

## 4. Nothing else changes

- Task list preview (first 200 characters of the text, with `🖼` for images): same field, same content.
- Task card, entries, history, attachments, downloads, export to Excel, svod, dashboard: same.
- Custom field filters (`cf.<code>=…`): same parameters, same results.
- Speed: list, search and export stay within 1.5× of today's time, usually unnoticeable.

## 5. The release day

Production gets a planned outage of up to about 15 minutes for this release; the exact time is announced by our team. During it the API is unavailable; your usual "server unavailable" handling covers it.

## 6. Contact

Questions or anything that looks wrong after the release: the backend team (EDO).
