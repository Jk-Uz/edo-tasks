# Svod table: «Topshiriqlar — ijrochilar kesimida»

How to get the paper report «ТОПШИРИҚЛАР — ИЖРОЧИЛАР КЕСИМИДА» (the Excel `topshiriqlar_hisoboti.xlsx`) from the API, and how each Excel cell maps to a JSON field. All paths are under the API prefix (`/api/v1`; on staging `https://stg-operator.urban.uz/api/edo-api/api/v1`).

## 1. The request

```http
GET /api/v1/reports/svod?groupBy=organization
```

- **Who:** a task giver or a head (`GIVER` or `HEAD` role; in urban.uz roles `EDO_NAZORATCHI` / the heads' roles). Others get `403 AUTH-FORBIDDEN`.
- **`groupBy=organization`, alone**, is what adds the table. Any other grouping (`executor`, `unit,status`, …) returns the plain svod without `table`.
- **Filters:** every filter of the task list works here too (`sentFrom`, `sentTo`, `from`, `to`, `status`, `deadlineGroup`, `docType`, `taskType`, `form`, `executorId`, `unitId`, `giverId`, `mine`, `q`, …; see «Shared filter parameters» in `api-reference.md`). The table counts only the tasks they pick.
- **Language:** labels (units, columns) follow `Accept-Language` (`uz`, `uz-Cyrl`, `ru`), falling back to `uz`.

The response is the usual svod (`groupBy`, `groupNames`, `rows`, `total`, `filters`, `generatedAt`) **plus `table`**. For the Excel use only `table`; the old fields stay for the existing svod page.

## 2. Nothing is null

- Every count is a number; `0` when there is nothing.
- `byDocType` and `byForm` have a key for **every** column in `table.columns`, in every row and for every person, also when it is `0`.
- **Everyone is listed**, also with no tasks: every block, every bo'lim the reader may see, every active person in them. The Rais (who never gets tasks) and a block with no rows are not.
- A deputy (scoped `HEAD`) sees only his own block; an unscoped giver sees all.

When a filter picks people (`executorId`, `unitId`, `mine`), only rows with matching tasks are listed.

## 3. The shape

```json
{
  "table": {
    "columns": {
      "docTypes": [{ "id": 11, "code": "RT", "label": "Rais topshirig'i" },
                   { "id": 12, "code": "IF", "label": "Ichki faoliyat" }],
      "forms": [{ "id": 16, "code": "TAQDIMOT", "label": "Taqdimot" },
                { "id": 17, "code": "AXBOROT", "label": "Axborot" },
                { "id": 18, "code": "HISOBOT", "label": "Hisobot" },
                { "id": 19, "code": "CHORA", "label": "Amaliy chora-tadbir" }]
    },
    "total": CELLS,
    "groups": [
      {
        "unitId": 2,
        "label": "Raisning birinchi o'rinbosari",
        "headName": "Fayziyev O.O.",
        "cells": CELLS,
        "rows": [
          { "kind": "direct", "no": null, "unitId": 2, "label": "", "external": false,
            "cells": CELLS,
            "people": [{ "id": 2, "fullName": "Fayziyev O.O.", "cells": CELLS }] },
          { "kind": "unit", "no": 1, "unitId": 3, "label": "Hududlarda kompleks qurilishni ... departamenti", "external": false,
            "cells": CELLS,
            "people": [{ "id": 3, "fullName": "Latifjonov A.", "cells": CELLS }] },
          { "kind": "unit", "no": 2, "unitId": 31, "label": "Kadastr agentligi", "external": false,
            "cells": CELLS,
            "people": [{ "id": 8, "fullName": "Fayzullayev M.", "cells": CELLS }, …] }
        ]
      }
    ]
  }
}
```

`CELLS` is always the same object:

```json
{
  "total": 3,
  "done": { "total": 0, "onTime": 0, "late": 0 },
  "inProgress": {
    "total": 3,
    "byDeadline": { "withTime": 2, "near": 1, "overdue": 0 },
    "byDocType": { "11": 0, "12": 0 },
    "byForm": { "16": 0, "17": 0, "18": 0, "19": 0 }
  }
}
```

(Column ids are the staging ones; people and counts are illustrative.)

## 4. Excel rows → JSON

| Excel row | JSON |
|---|---|
| **Жами:** | `table.total` |
| Block heading, e.g. «Раиснинг биринчи ўринбосари — O. Fayziyev» | `groups[i]`: text `label + " — " + headName` (just `label` when `headName` is `null`), figures `groups[i].cells` |
| The block's own people, right under the heading, no number (e.g. «Fayziyev O.O.») | `groups[i].rows[]` with `kind: "direct"` → its `people[]` |
| Numbered unit, e.g. «1 · Худудларда … департаменти», «2 · Кадастр агентлиги» | `groups[i].rows[]` with `kind: "unit"`; the number is `no` (1, 2, … within the block), text `label`, figures `cells` |
| People under a unit (e.g. «Fayzullayev M.») | that row's `people[]`: `fullName`, `cells` |

Order is as it comes: blocks, then in each block the direct row first and the units by their structure order; people with most tasks first, then by name. A `direct` row with nobody in it is left out.

## 5. Excel columns → JSON

| Col | Excel heading | Field in `cells` |
|---|---|---|
| A | № | row's `no` (unit rows only) |
| B | Масъул ижрочилар | `label` / `fullName` |
| C | Жами топшириқлар | `total` |
| D | Бажарилган — Жами | `done.total` |
| E | Бажарилган — Муддатида | `done.onTime` |
| F | Бажарилган — Кечиктириб | `done.late` |
| G | Ижро этилмоқда — Жами | `inProgress.total` |
| H | Муддати бўйича — Муддати бор | `inProgress.byDeadline.withTime` |
| I | Муддати бўйича — Муддати 1–3 кун | `inProgress.byDeadline.near` |
| J | Муддати бўйича — Муддати ўтган | `inProgress.byDeadline.overdue` |
| K, L | Шакллар бўйича — RT, IF | `inProgress.byDocType["<id>"]` for each of `columns.docTypes` (heading = its `code`): **overdue only** |
| M–P | Шакллар бўйича — Тақдимот, Ахборот, Ҳисобот, Амалий чора-тадбир | `inProgress.byForm["<id>"]` for each of `columns.forms` (heading = its `label`): **overdue only** |

Build the K… columns from `columns`, not by hard-coding ids: an administrator may add a document type or form, and it then appears as one more column with a value everywhere.

## 6. What the figures mean

- **Counted per task–executor pair:** a 1-tur task once, for its main executor (co-executors are not counted); a 2-tur task once for each equal executor. People add up to their row, rows to their block, blocks to `table.total`, which equals the svod's top-level `total` and the dashboard cards' `total`.
- **Done:** the task is completed, or that executor was released from it. **On time / late** is the task's own lateness (`completed_late`); `onTime + late = done.total`.
- **In progress (Ijro etilmoqda):** not done yet, **overdue included**. By deadline it splits into `withTime` (more than 3 days left or no due date), `near` (0–3 days left, due today included) and `overdue` (past the due date), adding up to `inProgress.total`.
- **By document type (`byDocType`) and by form (`byForm`):** **overdue only**. The doc-type columns add up to `byDeadline.overdue`, and so do the form columns.
- `total = done.total + inProgress.total`.
- A person's tasks are under the unit they worked in when they were released, else the unit they work in now.

## 7. Errors

| HTTP | Code | When |
|---|---|---|
| 400 | `ERR-VALIDATION` | `groupBy` missing, unknown, or the same field twice; a bad filter value |
| 401 | `AUTH-NO-SESSION` | not signed in |
| 403 | `AUTH-FORBIDDEN` | no `GIVER` or `HEAD` role |

## 8. Where it lives

| What | File |
|---|---|
| The table (shape, cells, conversion) | `edo-backend/internal/dashboard/table.go` |
| Pairs, people, blocks and units (shared with the dashboard overview) | `edo-backend/internal/dashboard/dashboard.go` (`overviewData`, `overviewGroups`) |
| Adding `table` to the svod | `edo-backend/internal/report/report.go` (`MakeSvod`) |
| Test | `edo-backend/internal/server/svod_table_test.go` |
| Full API reference | `docs/api-reference.md`, section `GET /api/v1/reports/svod` |
