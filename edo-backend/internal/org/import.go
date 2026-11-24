package org

// One-time load of the starting structure from an Excel workbook (FR-045, BR-091):
// organisation and unit types, positions, organisations and the unit tree. It is allowed
// only while no organisation exists; after that the structure is changed in the interface.
// The whole file is checked first and every problem is reported with its sheet, row and
// column; nothing is written unless the file has no problems, and then all of it is written
// in one transaction.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"

	"edo-backend/internal/db"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
)

// Sheet names and column headers are fixed technical names, the same in every language,
// so a file prepared in one interface language loads in any other.
const (
	SheetTypes     = "types"
	SheetPositions = "positions"
	SheetOrgs      = "organizations"
	SheetUnits     = "units"

	maxImportRows = 5000
	maxUnitKey    = 100
)

var importColumns = map[string][]string{
	SheetTypes:     {"kind", "code", "name_uz", "name_uz_cyrl", "name_ru"},
	SheetPositions: {"code", "name_uz", "name_uz_cyrl", "name_ru", "category", "rank", "default_role"},
	SheetOrgs:      {"code", "name_uz", "name_uz_cyrl", "name_ru", "type", "parent", "curator_unit", "in_staff"},
	SheetUnits:     {"key", "organization", "parent", "name_uz", "name_uz_cyrl", "name_ru", "type", "head_position", "staff", "sort"},
}

// ImportProblem is one thing wrong with the file. Row is the spreadsheet row number
// (the header is row 1); 0 means the problem is with the sheet or the file as a whole.
type ImportProblem struct {
	Sheet   string `json:"sheet"`
	Row     int    `json:"row"`
	Column  string `json:"column"`
	Message string `json:"message"`
}

type ImportCounts struct {
	Types             int `json:"types"`
	TypesExisting     int `json:"typesExisting"`
	Positions         int `json:"positions"`
	PositionsExisting int `json:"positionsExisting"`
	Organizations     int `json:"organizations"`
	Units             int `json:"units"`
}

// PreviewUnit is one line of the tree the file describes, in display order.
type PreviewUnit struct {
	Organization string `json:"organization"`
	Name         string `json:"name"`
	Type         string `json:"type"`
	Depth        int    `json:"depth"`
	Staff        *int   `json:"staff"`
}

type ImportResult struct {
	Applied  bool            `json:"applied"`
	Counts   ImportCounts    `json:"counts"`
	Problems []ImportProblem `json:"problems"`
	Preview  []PreviewUnit   `json:"preview"`
}

type importType struct {
	row        int
	kind, code string
	name       i18n.Text
	id         int64 // set when it already exists
}

type importPosition struct {
	row            int
	code, category string
	name           i18n.Text
	rank           int
	defaultRole    *string
	id             int64 // set when it already exists
}

type importOrg struct {
	row                    int
	code, typeCode, parent string
	curatorKey             string
	name                   i18n.Text
	inStaff                bool
	id                     int64
}

type importUnit struct {
	row                              int
	key, org, parent, typeCode, head string
	name                             i18n.Text
	staff                            *int
	sort                             int
	id                               int64
}

type importPlan struct {
	types     []*importType
	positions []*importPosition
	orgs      []*importOrg
	units     []*importUnit // parents before children
	problems  []ImportProblem
	lang      string
}

func (p *importPlan) fail(sheet string, row int, column, code string, params map[string]string) {
	p.problems = append(p.problems, ImportProblem{Sheet: sheet, Row: row, Column: column, Message: i18n.T(p.lang, code, params)})
}

// StructureImportAllowed reports whether the one-time load may still run: no organisation exists yet.
func (s *Service) StructureImportAllowed(ctx context.Context) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `select exists (select 1 from organization)`).Scan(&exists)
	return !exists, err
}

// ImportStructure checks the workbook and, unless dryRun, loads it.
func (s *Service) ImportStructure(ctx context.Context, actor int64, lang string, file io.Reader, dryRun bool) (*ImportResult, error) {
	allowed, err := s.StructureImportAllowed(ctx)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, httpx.Conflict("%s", i18n.T(lang, "IMP-ALREADY", nil))
	}
	x, err := excelize.OpenReader(file)
	if err != nil {
		return nil, httpx.Invalid("%s", i18n.T(lang, "IMP-NOT-XLSX", nil))
	}
	defer x.Close()

	plan := &importPlan{lang: lang}
	if err := s.readPlan(ctx, x, plan); err != nil {
		return nil, err
	}
	res := &ImportResult{Problems: plan.problems, Counts: plan.counts(), Preview: plan.preview(lang)}
	if res.Problems == nil {
		res.Problems = []ImportProblem{}
	}
	if dryRun || len(plan.problems) > 0 {
		return res, nil
	}

	created := map[string][]int64{}
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from organization)`).Scan(&exists); err != nil {
			return err
		}
		if exists { // someone else loaded or created the structure meanwhile
			return httpx.Conflict("%s", i18n.T(lang, "IMP-ALREADY", nil))
		}
		return plan.apply(ctx, tx, created)
	})
	if err != nil {
		return nil, err
	}
	for objectType, ids := range created {
		for _, id := range ids {
			s.log(ctx, actor, objectType, id, "created", map[string]any{"source": "import"})
		}
	}
	s.log(ctx, actor, "structure", 0, "imported", map[string]any{
		"types": res.Counts.Types, "positions": res.Counts.Positions,
		"organizations": res.Counts.Organizations, "units": res.Counts.Units,
	})
	res.Applied = true
	return res, nil
}

// ---------- reading ----------

type sheetRow struct {
	n      int
	values map[string]string
}

// readSheet returns the sheet's data rows by column name. A missing optional sheet gives
// no rows; a missing required sheet or column is a problem.
func (p *importPlan) readSheet(x *excelize.File, sheet string, required bool) []sheetRow {
	idx, _ := x.GetSheetIndex(sheet)
	if idx < 0 {
		if required {
			p.fail(sheet, 0, "", "IMP-NO-SHEET", map[string]string{"sheet": sheet})
		}
		return nil
	}
	rows, err := x.GetRows(sheet)
	if err != nil || len(rows) == 0 {
		if required {
			p.fail(sheet, 0, "", "IMP-NO-SHEET", map[string]string{"sheet": sheet})
		}
		return nil
	}
	pos := map[string]int{}
	for i, h := range rows[0] {
		pos[strings.ToLower(strings.TrimSpace(h))] = i
	}
	for _, c := range importColumns[sheet] {
		if _, ok := pos[c]; !ok {
			p.fail(sheet, 1, c, "IMP-NO-COLUMN", map[string]string{"column": c})
		}
	}
	if len(rows)-1 > maxImportRows {
		p.fail(sheet, 0, "", "IMP-TOO-MANY", map[string]string{"max": strconv.Itoa(maxImportRows)})
		return nil
	}
	var out []sheetRow
	for i, r := range rows[1:] {
		v := map[string]string{}
		empty := true
		for _, c := range importColumns[sheet] {
			if j, ok := pos[c]; ok && j < len(r) {
				v[c] = strings.TrimSpace(r[j])
				if v[c] != "" {
					empty = false
				}
			}
		}
		if !empty {
			out = append(out, sheetRow{n: i + 2, values: v})
		}
	}
	return out
}

func names(v map[string]string) i18n.Text {
	t := i18n.Text{}
	for col, lang := range map[string]string{"name_uz": i18n.Uz, "name_uz_cyrl": "uz-Cyrl", "name_ru": "ru"} {
		if v[col] != "" {
			t[lang] = v[col]
		}
	}
	return t
}

func (p *importPlan) checkName(sheet string, r sheetRow) i18n.Text {
	t := names(r.values)
	if t[i18n.Uz] == "" {
		p.fail(sheet, r.n, "name_uz", "IMP-REQUIRED", nil)
	}
	for lang, v := range t {
		if len([]rune(v)) > 500 {
			p.fail(sheet, r.n, "name_"+strings.ReplaceAll(strings.ToLower(lang), "-", "_"), "IMP-TOO-LONG", nil)
		}
	}
	return t
}

func (p *importPlan) checkCode(sheet string, r sheetRow, col string) string {
	c := r.values[col]
	if c == "" {
		p.fail(sheet, r.n, col, "IMP-REQUIRED", nil)
	} else if !codeRe.MatchString(c) {
		p.fail(sheet, r.n, col, "IMP-BAD-CODE", nil)
	}
	return c
}

func (p *importPlan) checkInt(sheet string, r sheetRow, col string) *int {
	v := r.values[col]
	if v == "" {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSuffix(v, ".0"))
	if err != nil || n < 0 {
		p.fail(sheet, r.n, col, "IMP-BAD-NUMBER", nil)
		return nil
	}
	return &n
}

func parseYesNo(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "ha", "yes", "да", "ҳа", "1", "true", "+":
		return true, true
	case "yo'q", "yo‘q", "yoq", "no", "нет", "йўқ", "0", "false", "-":
		return false, true
	}
	return false, false
}

func (s *Service) readPlan(ctx context.Context, x *excelize.File, p *importPlan) error {
	// What already exists: types and positions in the file may name them and are then reused.
	existingTypes := map[string]int64{} // kind/code → id (active only)
	rows, err := s.pool.Query(ctx, `select kind, code, id from reference_item where kind in ('ORG_TYPE', 'UNIT_TYPE') and active`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var kind, code string
		var id int64
		if err := rows.Scan(&kind, &code, &id); err != nil {
			return err
		}
		existingTypes[kind+"/"+code] = id
	}
	if err := rows.Err(); err != nil {
		return err
	}
	existingPositions := map[string]int64{}
	rows, err = s.pool.Query(ctx, `select code, id from job_position where active`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var code string
		var id int64
		if err := rows.Scan(&code, &id); err != nil {
			return err
		}
		existingPositions[code] = id
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// types
	types := map[string]bool{} // kind/code known after this file
	for k := range existingTypes {
		types[k] = true
	}
	seen := map[string]bool{}
	for _, r := range p.readSheet(x, SheetTypes, false) {
		kind := strings.ToUpper(r.values["kind"])
		if kind != "ORG_TYPE" && kind != "UNIT_TYPE" {
			p.fail(SheetTypes, r.n, "kind", "IMP-BAD-KIND", nil)
		}
		code := p.checkCode(SheetTypes, r, "code")
		name := p.checkName(SheetTypes, r)
		k := kind + "/" + code
		if seen[k] {
			p.fail(SheetTypes, r.n, "code", "IMP-DUPLICATE", map[string]string{"value": code})
			continue
		}
		seen[k] = true
		types[k] = true
		p.types = append(p.types, &importType{row: r.n, kind: kind, code: code, name: name, id: existingTypes[k]})
	}

	// positions
	positions := map[string]bool{}
	for c := range existingPositions {
		positions[c] = true
	}
	seen = map[string]bool{}
	for _, r := range p.readSheet(x, SheetPositions, false) {
		code := p.checkCode(SheetPositions, r, "code")
		name := p.checkName(SheetPositions, r)
		cat := strings.ToUpper(r.values["category"])
		if !validCategory(cat) {
			p.fail(SheetPositions, r.n, "category", "IMP-BAD-CATEGORY", nil)
		}
		rank := 0
		if n := p.checkInt(SheetPositions, r, "rank"); n != nil {
			rank = *n
		}
		var role *string
		if v := strings.ToUpper(r.values["default_role"]); v != "" {
			if !validRole(v) {
				p.fail(SheetPositions, r.n, "default_role", "IMP-BAD-ROLE", nil)
			}
			role = &v
		}
		if seen[code] {
			p.fail(SheetPositions, r.n, "code", "IMP-DUPLICATE", map[string]string{"value": code})
			continue
		}
		seen[code] = true
		positions[code] = true
		p.positions = append(p.positions, &importPosition{row: r.n, code: code, category: cat, name: name, rank: rank, defaultRole: role, id: existingPositions[code]})
	}

	// organisations
	orgs := map[string]*importOrg{}
	for _, r := range p.readSheet(x, SheetOrgs, true) {
		code := p.checkCode(SheetOrgs, r, "code")
		o := &importOrg{row: r.n, code: code, name: p.checkName(SheetOrgs, r), typeCode: r.values["type"],
			parent: r.values["parent"], curatorKey: r.values["curator_unit"]}
		if o.typeCode == "" {
			p.fail(SheetOrgs, r.n, "type", "IMP-REQUIRED", nil)
		} else if !types["ORG_TYPE/"+o.typeCode] {
			p.fail(SheetOrgs, r.n, "type", "IMP-UNKNOWN-TYPE", map[string]string{"value": o.typeCode})
		}
		var ok bool
		if o.inStaff, ok = parseYesNo(r.values["in_staff"]); !ok {
			p.fail(SheetOrgs, r.n, "in_staff", "IMP-BAD-YESNO", nil)
		}
		if code != "" && orgs[code] != nil {
			p.fail(SheetOrgs, r.n, "code", "IMP-DUPLICATE", map[string]string{"value": code})
			continue
		}
		orgs[code] = o
		p.orgs = append(p.orgs, o)
	}
	var root *importOrg
	for _, o := range p.orgs {
		if o.parent == "" {
			if root != nil {
				p.fail(SheetOrgs, o.row, "parent", "IMP-TWO-ROOTS", map[string]string{"value": root.code})
				continue
			}
			root = o
			if o.curatorKey != "" {
				p.fail(SheetOrgs, o.row, "curator_unit", "IMP-ROOT-CURATOR", nil)
			}
			continue
		}
		if orgs[o.parent] == nil || o.parent == o.code {
			p.fail(SheetOrgs, o.row, "parent", "IMP-UNKNOWN-ORG", map[string]string{"value": o.parent})
		}
		if o.curatorKey == "" {
			p.fail(SheetOrgs, o.row, "curator_unit", "IMP-REQUIRED", nil)
		}
	}
	if len(p.orgs) > 0 && root == nil {
		p.fail(SheetOrgs, 0, "parent", "IMP-NO-ROOT", nil)
	}
	// An organisation chain that never reaches the main organisation is a cycle.
	for _, o := range p.orgs {
		cur, steps := o, 0
		for cur != nil && cur.parent != "" && steps <= len(p.orgs) {
			cur, steps = orgs[cur.parent], steps+1
		}
		if steps > len(p.orgs) {
			p.fail(SheetOrgs, o.row, "parent", "IMP-CYCLE", nil)
		}
	}

	// units
	units := map[string]*importUnit{}
	var all []*importUnit
	for _, r := range p.readSheet(x, SheetUnits, true) {
		u := &importUnit{row: r.n, key: r.values["key"], org: r.values["organization"], parent: r.values["parent"],
			typeCode: r.values["type"], head: r.values["head_position"], name: p.checkName(SheetUnits, r)}
		if u.key == "" {
			p.fail(SheetUnits, r.n, "key", "IMP-REQUIRED", nil)
			continue
		} else if len([]rune(u.key)) > maxUnitKey {
			p.fail(SheetUnits, r.n, "key", "IMP-TOO-LONG", nil)
		}
		if u.org == "" {
			p.fail(SheetUnits, r.n, "organization", "IMP-REQUIRED", nil)
		} else if orgs[u.org] == nil {
			p.fail(SheetUnits, r.n, "organization", "IMP-UNKNOWN-ORG", map[string]string{"value": u.org})
		}
		if u.typeCode == "" {
			p.fail(SheetUnits, r.n, "type", "IMP-REQUIRED", nil)
		} else if !types["UNIT_TYPE/"+u.typeCode] {
			p.fail(SheetUnits, r.n, "type", "IMP-UNKNOWN-TYPE", map[string]string{"value": u.typeCode})
		}
		if u.head != "" && !positions[u.head] {
			p.fail(SheetUnits, r.n, "head_position", "IMP-UNKNOWN-POSITION", map[string]string{"value": u.head})
		}
		u.staff = p.checkInt(SheetUnits, r, "staff")
		if n := p.checkInt(SheetUnits, r, "sort"); n != nil {
			u.sort = *n
		}
		if units[u.key] != nil {
			p.fail(SheetUnits, r.n, "key", "IMP-DUPLICATE", map[string]string{"value": u.key})
			continue
		}
		units[u.key] = u
		all = append(all, u)
	}
	for _, u := range all {
		if u.parent == "" {
			continue
		}
		parent := units[u.parent]
		switch {
		case parent == nil || u.parent == u.key:
			p.fail(SheetUnits, u.row, "parent", "IMP-UNKNOWN-UNIT", map[string]string{"value": u.parent})
		case parent.org != u.org:
			p.fail(SheetUnits, u.row, "parent", "IMP-PARENT-OTHER-ORG", map[string]string{"value": u.parent})
		}
	}
	// Order parents before children; whatever is left over sits on a cycle.
	placed := map[string]bool{}
	children := map[string][]*importUnit{}
	for _, u := range all {
		children[u.parent] = append(children[u.parent], u)
	}
	var walk func(parent string)
	walk = func(parent string) {
		for _, u := range children[parent] {
			if placed[u.key] {
				continue
			}
			placed[u.key] = true
			p.units = append(p.units, u)
			walk(u.key)
		}
	}
	walk("")
	for _, u := range all {
		if !placed[u.key] && units[u.parent] != nil && u.parent != u.key {
			p.fail(SheetUnits, u.row, "parent", "IMP-CYCLE", nil)
		}
	}
	for _, o := range p.orgs {
		if o.curatorKey == "" || o == root {
			continue
		}
		cu := units[o.curatorKey]
		if cu == nil {
			p.fail(SheetOrgs, o.row, "curator_unit", "IMP-UNKNOWN-UNIT", map[string]string{"value": o.curatorKey})
		} else if root != nil && cu.org != root.code {
			p.fail(SheetOrgs, o.row, "curator_unit", "IMP-CURATOR-NOT-MAIN", nil)
		}
	}
	return nil
}

func (p *importPlan) counts() ImportCounts {
	var c ImportCounts
	for _, t := range p.types {
		if t.id != 0 {
			c.TypesExisting++
		} else {
			c.Types++
		}
	}
	for _, x := range p.positions {
		if x.id != 0 {
			c.PositionsExisting++
		} else {
			c.Positions++
		}
	}
	c.Organizations, c.Units = len(p.orgs), len(p.units)
	return c
}

// preview lists the units as a tree, organisation by organisation, in file order.
func (p *importPlan) preview(lang string) []PreviewUnit {
	typeName := map[string]string{}
	for _, t := range p.types {
		typeName[t.code] = t.name.In(lang)
	}
	depth := map[string]int{}
	byOrg := map[string][]*importUnit{}
	for _, u := range p.units { // parents come first
		if u.parent != "" {
			depth[u.key] = depth[u.parent] + 1
		}
		byOrg[u.org] = append(byOrg[u.org], u)
	}
	out := []PreviewUnit{}
	for _, o := range p.orgs {
		for _, u := range byOrg[o.code] {
			tn := typeName[u.typeCode]
			if tn == "" {
				tn = u.typeCode
			}
			out = append(out, PreviewUnit{Organization: o.name.In(lang), Name: u.name.In(lang), Type: tn, Depth: depth[u.key], Staff: u.staff})
		}
	}
	return out
}

// ---------- writing ----------

func (p *importPlan) apply(ctx context.Context, tx pgx.Tx, created map[string][]int64) error {
	typeID := map[string]int64{}
	if rows, err := tx.Query(ctx, `select kind || '/' || code, id from reference_item where kind in ('ORG_TYPE', 'UNIT_TYPE') and active`); err != nil {
		return err
	} else {
		for rows.Next() {
			var k string
			var id int64
			if err := rows.Scan(&k, &id); err != nil {
				return err
			}
			typeID[k] = id
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for i, t := range p.types {
		if t.id != 0 {
			continue
		}
		name, _ := json.Marshal(t.name)
		if err := tx.QueryRow(ctx, `insert into reference_item (kind, code, name, sort_order) values ($1, $2, $3, $4) returning id`,
			t.kind, t.code, name, i+1).Scan(&t.id); err != nil {
			return err
		}
		typeID[t.kind+"/"+t.code] = t.id
		created["reference_item"] = append(created["reference_item"], t.id)
	}

	positionID := map[string]int64{}
	if rows, err := tx.Query(ctx, `select code, id from job_position where active`); err != nil {
		return err
	} else {
		for rows.Next() {
			var c string
			var id int64
			if err := rows.Scan(&c, &id); err != nil {
				return err
			}
			positionID[c] = id
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	for _, x := range p.positions {
		if x.id != 0 {
			continue
		}
		name, _ := json.Marshal(x.name)
		if err := tx.QueryRow(ctx, `insert into job_position (code, name, category, rank, default_role) values ($1, $2, $3, $4, $5) returning id`,
			x.code, name, x.category, x.rank, x.defaultRole).Scan(&x.id); err != nil {
			return err
		}
		positionID[x.code] = x.id
		created["job_position"] = append(created["job_position"], x.id)
	}

	// Organisations parents first; curators are set once the units exist.
	orgID := map[string]int64{}
	pending := append([]*importOrg{}, p.orgs...)
	for len(pending) > 0 {
		var next []*importOrg
		for _, o := range pending {
			var parent *int64
			if o.parent != "" {
				id, ok := orgID[o.parent]
				if !ok {
					next = append(next, o)
					continue
				}
				parent = &id
			}
			name, _ := json.Marshal(o.name)
			if err := tx.QueryRow(ctx,
				`insert into organization (code, name, type_id, parent_id, in_staff) values ($1, $2, $3, $4, $5) returning id`,
				o.code, name, typeID["ORG_TYPE/"+o.typeCode], parent, o.inStaff).Scan(&o.id); err != nil {
				return err
			}
			orgID[o.code] = o.id
			created["organization"] = append(created["organization"], o.id)
		}
		if len(next) == len(pending) {
			return fmt.Errorf("import: organisation parents do not resolve") // checked before; cannot happen
		}
		pending = next
	}

	unitID := map[string]int64{}
	for _, u := range p.units { // parents first
		name, _ := json.Marshal(u.name)
		var parent, head *int64
		if u.parent != "" {
			id := unitID[u.parent]
			parent = &id
		}
		if u.head != "" {
			id := positionID[u.head]
			head = &id
		}
		key := u.key
		if err := tx.QueryRow(ctx,
			`insert into org_unit (organization_id, parent_id, name, type_id, head_position_id, staff_count, sort_order, external_id)
			 values ($1, $2, $3, $4, $5, $6, $7, $8) returning id`,
			orgID[u.org], parent, name, typeID["UNIT_TYPE/"+u.typeCode], head, u.staff, u.sort, key).Scan(&u.id); err != nil {
			return err
		}
		unitID[u.key] = u.id
		if _, err := tx.Exec(ctx, `insert into org_unit_closure (ancestor_id, descendant_id, depth) values ($1, $1, 0)`, u.id); err != nil {
			return err
		}
		if parent != nil {
			if _, err := tx.Exec(ctx,
				`insert into org_unit_closure (ancestor_id, descendant_id, depth)
				 select ancestor_id, $1, depth + 1 from org_unit_closure where descendant_id = $2`, u.id, *parent); err != nil {
				return err
			}
		}
		created["org_unit"] = append(created["org_unit"], u.id)
	}
	for _, o := range p.orgs {
		if o.curatorKey == "" || o.parent == "" {
			continue
		}
		if _, err := tx.Exec(ctx, `update organization set curator_unit_id = $2 where id = $1`, o.id, unitID[o.curatorKey]); err != nil {
			return err
		}
	}
	return nil
}

// ---------- template ----------

// StructureTemplate is an empty workbook to fill in: an instructions sheet in the reader's
// language, then the four data sheets. Types and positions that already exist are listed,
// since the file may use them.
func (s *Service) StructureTemplate(ctx context.Context, lang string) (*excelize.File, error) {
	x := excelize.NewFile()
	guide := i18n.T(lang, "IMP-GUIDE-SHEET", nil)
	if err := x.SetSheetName("Sheet1", guide); err != nil {
		return nil, err
	}
	head, _ := x.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Family: "Arial", Size: 10}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"E2EFDA"}}})
	wrap, _ := x.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Arial", Size: 10}, Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}})
	for i := 1; ; i++ {
		code := fmt.Sprintf("IMP-GUIDE-%d", i)
		line := i18n.T(lang, code, nil)
		if line == code {
			break
		}
		cell := fmt.Sprintf("A%d", i)
		x.SetCellStr(guide, cell, line)
		x.SetCellStyle(guide, cell, cell, wrap)
	}
	x.SetColWidth(guide, "A", "A", 120)

	rowsOf := map[string][][]any{}
	rows, err := s.pool.Query(ctx, `select kind, code, name from reference_item where kind in ('ORG_TYPE', 'UNIT_TYPE') and active order by kind, sort_order, id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind, code string
		var raw []byte
		var t i18n.Text
		if err := rows.Scan(&kind, &code, &raw); err != nil {
			return nil, err
		}
		json.Unmarshal(raw, &t)
		rowsOf[SheetTypes] = append(rowsOf[SheetTypes], []any{kind, code, t["uz"], t["uz-Cyrl"], t["ru"]})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.pool.Query(ctx, `select code, name, category, rank, coalesce(default_role, '') from job_position where active order by rank, id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var code, cat, role string
		var rank int
		var raw []byte
		var t i18n.Text
		if err := rows.Scan(&code, &raw, &cat, &rank, &role); err != nil {
			return nil, err
		}
		json.Unmarshal(raw, &t)
		rowsOf[SheetPositions] = append(rowsOf[SheetPositions], []any{code, t["uz"], t["uz-Cyrl"], t["ru"], cat, rank, role})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	lists := map[string]map[string]string{ // column → allowed values, offered as a drop-down
		SheetTypes:     {"kind": "ORG_TYPE,UNIT_TYPE"},
		SheetPositions: {"category": "HEAD,SPECIALIST,ASSISTANT", "default_role": "GIVER,EXECUTOR,HEAD,ADMIN"},
		SheetOrgs:      {"in_staff": "ha,yo'q"},
	}
	for _, sheet := range []string{SheetTypes, SheetPositions, SheetOrgs, SheetUnits} {
		if _, err := x.NewSheet(sheet); err != nil {
			return nil, err
		}
		cols := importColumns[sheet]
		for i, c := range cols {
			cell, _ := excelize.CoordinatesToCellName(i+1, 1)
			x.SetCellStr(sheet, cell, c)
			x.SetCellStyle(sheet, cell, cell, head)
			col, _ := excelize.ColumnNumberToName(i + 1)
			width := 16.0
			if strings.HasPrefix(c, "name_") {
				width = 40
			}
			x.SetColWidth(sheet, col, col, width)
			if allowed, ok := lists[sheet][c]; ok {
				dv := excelize.NewDataValidation(true)
				dv.SetSqref(fmt.Sprintf("%s2:%s%d", col, col, maxImportRows+1))
				dv.SetDropList(strings.Split(allowed, ","))
				x.AddDataValidation(sheet, dv)
			}
		}
		for r, values := range rowsOf[sheet] {
			cell, _ := excelize.CoordinatesToCellName(1, r+2)
			x.SetSheetRow(sheet, cell, &values)
		}
		x.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	}
	x.SetActiveSheet(0)
	return x, nil
}
