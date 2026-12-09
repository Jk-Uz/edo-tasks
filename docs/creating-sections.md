# Creating sections (bo'lims)

The structure has two levels:

- **Blocks** (блок): «Раис», each «Раис ўринбосари», «Мустақил тузилмалар».
- **Bo'lims** (бўлим, бошқарма, департамент): always inside one block.

A new section is a **bo'lim**. To create one, you say which block (rais o'rinbosari) it is under and give its name in three languages. Administrators only.

## 1. Get the blocks for the «Раис ўринбосари» dropdown

```
GET /api/v1/org-units
```

Every unit comes back. The blocks are the ones with `"depth": 0` and `"active": true`:

```json
[
  { "id": 2,  "parentId": null, "depth": 0, "active": true, "label": "Raisning birinchi o'rinbosari", "name": { "uz": "…", "uz-Cyrl": "…", "ru": "…" } },
  { "id": 3,  "parentId": 2,    "depth": 1, "active": true, "label": "Hududlarda kompleks qurilishni … departamenti" },
  { "id": 7,  "parentId": null, "depth": 0, "active": true, "label": "Rais o'rinbosari" }
]
```

- `label` is the name in the language of the request (`Accept-Language`).
- Two deputies' blocks can have the same name («Rais o'rinbosari»). To tell them apart, show the deputy's name next to the block. `GET /api/v1/employees?role=DEPUTY&size=100` lists the deputies; each one's `unitId` is their block.
- The list also has «Раис» and «Мустақил тузилмалар». They are blocks too, so a section can go there (for example «Котибият» under «Раис», «Хўжалик ишлари бўлими» under «Мустақил тузилмалар»).

## 2. Create the section

```
POST /api/v1/org-units
```

```json
{
  "parentId": 7,
  "name": {
    "uz": "Shaharsozlik hujjatlarini ishlab chiqish va ijrosi monitoringi bo'limi",
    "uz-Cyrl": "Шаҳарсозлик ҳужжатларини ишлаб чиқиш ва ижроси мониторинги бўлими",
    "ru": "Отдел мониторинга разработки и исполнения градостроительной документации"
  }
}
```

| Field | Required | Rule |
|---|---|---|
| `parentId` | **yes** | The block chosen in the dropdown: an active block, not a bo'lim |
| `name.uz` | **yes** | Uzbek, Latin script; not blank; up to 500 characters |
| `name.uz-Cyrl` | **yes** | Uzbek, Cyrillic script; same rules |
| `name.ru` | **yes** | Russian; same rules |
| `sortOrder` | no | Position among the block's bo'lims. Left out: the section goes last |

**Answer:** `200` with the new unit (`id`, `parentId`, `depth: 1`, `name`, `label`, `sortOrder`, `active: true`, `actualCount: 0`, …).

### Errors

All of them are `400 ERR-VALIDATION`; `reason` holds the text.

| When | `reason` (detail) |
|---|---|
| no `parentId` | `parentId is required: the block (rais o'rinbosari) the bo'lim is under; a block is created with "block": true` |
| `parentId` is a bo'lim, inactive or unknown | `parentId must be an active block: a bo'lim cannot contain another bo'lim` |
| a name language missing or blank | `name: uz, uz-Cyrl and ru are all required (ru is missing)` |
| a name longer than 500 characters | `name.ru is longer than 500 characters` |
| any other language key | `name: unknown language "en"` |

## 3. Rename a section

```
PATCH /api/v1/org-units/{id}
{ "name": { "uz": "…", "uz-Cyrl": "…", "ru": "…" } }
```

All three languages again: `name` replaces the whole object. `sortOrder` and `active` can be sent too. The block cannot be changed here.

## 4. Move a section to another rais o'rinbosari

```
POST /api/v1/org-units/{id}/move
{ "parentId": 12 }
```

`parentId` is the new block. Its people go with it, and deputies' scopes follow at once.

## 5. Close a section

```
PATCH /api/v1/org-units/{id}
{ "active": false }
```

Refused (`409 MSG-14`) while anyone works in it. Sections are never deleted.

## Blocks (rarely needed)

A new block (a new rais o'rinbosari) is created with `"block": true` and no `parentId`:

```json
{ "block": true, "name": { "uz": "Rais o'rinbosari", "uz-Cyrl": "Раис ўринбосари", "ru": "Заместитель председателя" } }
```

Sending `parentId` together with `"block": true` → `400` `a block has no parentId`.

## Form checklist (frontend)

- «Раис ўринбосари»: a **required** dropdown of active blocks (step 1). When the dialog is opened from a block's row, that block is preselected.
- «Номи (лотин)», «Номи (кирилл)», «Номи (рус)»: three **required** inputs.
- No order field in the add dialog: the server puts the section last.
- Show the server's `reason` under the form on a 400.

Full reference: [api-reference.md](api-reference.md) → `POST /api/v1/org-units`.
