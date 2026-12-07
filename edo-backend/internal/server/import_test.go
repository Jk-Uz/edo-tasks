package server_test

// One-time structure import (FR-045).

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// workbook builds an import file from sheet → rows (the first row is the header).
func workbook(t *testing.T, sheets map[string][][]any) []byte {
	t.Helper()
	x := excelize.NewFile()
	defer x.Close()
	for name, rows := range sheets {
		x.NewSheet(name)
		for i, r := range rows {
			cell, _ := excelize.CoordinatesToCellName(1, i+1)
			if err := x.SetSheetRow(name, cell, &r); err != nil {
				t.Fatal(err)
			}
		}
	}
	x.DeleteSheet("Sheet1")
	var buf bytes.Buffer
	if err := x.Write(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

var (
	typesHead     = []any{"kind", "code", "name_uz", "name_uz_cyrl", "name_ru"}
	positionsHead = []any{"code", "name_uz", "name_uz_cyrl", "name_ru", "category", "rank", "default_role"}
	orgsHead      = []any{"code", "name_uz", "name_uz_cyrl", "name_ru", "type", "parent", "curator_unit", "in_staff"}
	unitsHead     = []any{"key", "organization", "parent", "name_uz", "name_uz_cyrl", "name_ru", "type", "head_position", "staff", "sort"}
)

// committee is a small but complete structure: the committee with a chairman, a deputy
// and two departments under the deputy, and a subordinate agency curated by the deputy.
func committee() map[string][][]any {
	return map[string][][]any{
		"types": {typesHead,
			{"ORG_TYPE", "GOV", "Davlat organi", "", "Государственный орган"},
			{"ORG_TYPE", "AGENCY", "Agentlik", "", ""},
			{"UNIT_TYPE", "CHAIR", "Rais", "", "Председатель"},
			{"UNIT_TYPE", "DEPUTY", "Rais o'rinbosari", "", ""},
			{"UNIT_TYPE", "DEPT", "Departament", "", "Департамент"},
		},
		"positions": {positionsHead,
			{"RAIS", "Rais", "", "Председатель", "HEAD", 1, "HEAD"},
			{"DIR", "Departament direktori", "", "", "head", 5, ""},
			{"SPEC", "Mutaxassis", "", "", "SPECIALIST", 10, "EXECUTOR"},
		},
		"organizations": {orgsHead,
			{"QOMITA", "Qo'mita", "Қўмита", "Комитет", "GOV", "", "", "ha"},
			{"KADASTR", "Kadastr agentligi", "", "", "AGENCY", "QOMITA", "DEPUTY-1", "yo'q"},
		},
		"units": {unitsHead,
			// children may come before their parents in the file
			{"DEP-2", "QOMITA", "DEPUTY-1", "Ikkinchi departament", "", "", "DEPT", "DIR", 4, 2},
			{"RAIS", "QOMITA", "", "Rais", "", "Председатель", "CHAIR", "RAIS", 1, 1},
			{"DEPUTY-1", "QOMITA", "RAIS", "Rais o'rinbosari", "", "", "DEPUTY", "", "", 1},
			{"DEP-1", "QOMITA", "DEPUTY-1", "Birinchi departament", "", "", "DEPT", "DIR", 12, 1},
			{"KAD-HEAD", "KADASTR", "", "Agentlik rahbariyati", "", "", "DEPT", "", "", ""},
			{"", "", "", "", "", "", "", "", "", ""}, // blank rows are skipped
		},
	}
}

type importResultT struct {
	Applied bool
	Counts  struct {
		Types, TypesExisting, Positions, PositionsExisting, Organizations, Units int
	}
	Problems []struct {
		Sheet   string
		Row     int
		Column  string
		Message string
	}
	Preview []struct {
		Organization, Name string
		Depth              int
	}
}

func importFile(t *testing.T, a api, content []byte, dryRun bool) (int, envelope, importResultT) {
	t.Helper()
	path := "/structure-import"
	if dryRun {
		path += "?dryRun=true"
	}
	status, env, _ := upload(a, path, "structure.xlsx", content)
	var res importResultT
	if status == 200 {
		if err := json.Unmarshal(env.Data, &res); err != nil {
			t.Fatal(err)
		}
	}
	return status, env, res
}

func TestStructureImport(t *testing.T) {
	e := setup(t)
	admin := asAdmin(t, e)
	ctx := context.Background()
	var st struct{ Allowed bool }
	admin.ok("GET", "/structure-import", nil, &st)
	if !st.Allowed {
		t.Fatal("import should be allowed on an empty installation")
	}

	// The template has the instructions and the four sheets with their headers.
	b, resp := download(admin, "/structure-import/template.xlsx", "ru")
	if resp.StatusCode != 200 {
		t.Fatalf("template: %d", resp.StatusCode)
	}
	x, err := excelize.OpenReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(x.GetSheetList(), ","); got != "Инструкция,types,positions,organizations,units" {
		t.Errorf("template sheets: %s", got)
	}
	head, _ := x.GetRows("units")
	if len(head) == 0 || strings.Join(head[0], ",") != "key,organization,parent,name_uz,name_uz_cyrl,name_ru,type,head_position,staff,sort" {
		t.Errorf("units header: %v", head)
	}
	x.Close()

	// A file with mistakes: every one is reported with its place, and nothing is written.
	bad := committee()
	bad["organizations"] = append(bad["organizations"],
		[]any{"QOMITA2", "Ikkinchi ildiz", "", "", "GOV", "", "", ""},                // a second root
		[]any{"URBAN", "Urban Lab", "", "", "LLC", "QOMITA", "DEP-9", "balki"},       // unknown type and curator, bad yes/no
		[]any{"KAD2", "Kadastr filiali", "", "", "AGENCY", "QOMITA", "KAD-HEAD", ""}) // curator outside the main organisation
	bad["units"] = append(bad["units"],
		[]any{"DEP-1", "QOMITA", "RAIS", "Takror", "", "", "DEPT", "", "", ""},   // duplicate key
		[]any{"X", "KADASTR", "DEP-1", "Begona ota", "", "", "DEPT", "", "", ""}, // parent in another organisation
		[]any{"C1", "QOMITA", "C2", "Aylana 1", "", "", "DEPT", "", "", ""},      // a cycle
		[]any{"C2", "QOMITA", "C1", "Aylana 2", "", "", "DEPT", "", "", ""},
		[]any{"Y", "QOMITA", "", "", "", "", "DEPT", "BOSS", "-3", ""}) // no name, unknown position, bad number
	for _, dry := range []bool{true, false} {
		status, env, res := importFile(t, admin, workbook(t, bad), dry)
		if status != 200 || res.Applied {
			t.Fatalf("bad file (dry=%v): %d %s %+v", dry, status, env.Reason, res)
		}
		got := map[string]bool{}
		for _, p := range res.Problems {
			got[fmt.Sprintf("%s:%d:%s", p.Sheet, p.Row, p.Column)] = true
			if p.Message == "" || strings.HasPrefix(p.Message, "IMP-") {
				t.Errorf("untranslated problem: %+v", p)
			}
		}
		for _, want := range []string{
			"organizations:4:parent", "organizations:5:type", "organizations:5:curator_unit",
			"organizations:5:in_staff", "organizations:6:curator_unit",
			"units:8:key", "units:9:parent", "units:10:parent", "units:11:parent",
			"units:12:name_uz", "units:12:head_position", "units:12:staff",
		} {
			if !got[want] {
				t.Errorf("dry=%v: problem %s not reported; got %v", dry, want, got)
			}
		}
	}
	var orgs int
	e.pool.QueryRow(ctx, `select count(*) from organization`).Scan(&orgs)
	if orgs != 0 {
		t.Fatalf("a file with problems wrote %d organisations", orgs)
	}

	// Missing sheets and columns.
	status, _, res := importFile(t, admin, workbook(t, map[string][][]any{"units": {{"key", "name_uz"}}}), true)
	if status != 200 || len(res.Problems) == 0 || res.Problems[0].Sheet != "organizations" {
		t.Errorf("missing sheet: %d %+v", status, res.Problems)
	}
	if status, env, _ := importFile(t, admin, []byte("not a workbook"), true); status != 400 || env.Code != "ERR-VALIDATION" {
		t.Errorf("not a workbook: %d %s", status, env.Code)
	}

	// A good file: the check shows what will be created and the tree, and writes nothing.
	good := workbook(t, committee())
	status, env, res := importFile(t, admin, good, true)
	if status != 200 || len(res.Problems) != 0 || res.Applied {
		t.Fatalf("good file check: %d %s %+v", status, env.Reason, res.Problems)
	}
	if c := res.Counts; c.Types != 5 || c.Positions != 3 || c.Organizations != 2 || c.Units != 5 {
		t.Errorf("counts: %+v", c)
	}
	var tree []string
	for _, p := range res.Preview {
		tree = append(tree, fmt.Sprintf("%s%s", strings.Repeat(".", p.Depth), p.Name))
	}
	if got := strings.Join(tree, "|"); got != "Rais|.Rais o'rinbosari|..Ikkinchi departament|..Birinchi departament|Agentlik rahbariyati" {
		t.Errorf("preview: %s", got)
	}
	e.pool.QueryRow(ctx, `select count(*) from organization`).Scan(&orgs)
	if orgs != 0 {
		t.Fatal("the check wrote organisations")
	}

	// Load it.
	status, env, res = importFile(t, admin, good, false)
	if status != 200 || !res.Applied {
		t.Fatalf("import: %d %s %+v", status, env.Reason, res)
	}
	var units []struct {
		Label      string
		ParentID   *int64
		Depth      int
		StaffCount *int
	}
	var qomita, kadastr struct {
		ID            int64
		CuratorUnitID *int64
		InStaff       bool
	}
	var list []struct {
		ID            int64
		Code          string
		CuratorUnitID *int64
		InStaff       bool
	}
	admin.ok("GET", "/organizations", nil, &list)
	for _, o := range list {
		switch o.Code {
		case "QOMITA":
			qomita.ID, qomita.InStaff = o.ID, o.InStaff
		case "KADASTR":
			kadastr.ID, kadastr.CuratorUnitID, kadastr.InStaff = o.ID, o.CuratorUnitID, o.InStaff
		}
	}
	if len(list) != 2 || !qomita.InStaff || kadastr.InStaff || kadastr.CuratorUnitID == nil {
		t.Fatalf("organisations: %+v", list)
	}
	admin.ok("GET", fmt.Sprintf("/org-units?organizationId=%d", qomita.ID), nil, &units)
	depth := map[string]int{}
	for _, u := range units {
		depth[u.Label] = u.Depth
	}
	if len(units) != 4 || depth["Birinchi departament"] != 2 || depth["Rais"] != 0 {
		t.Errorf("committee units: %+v", units)
	}
	// The closure table is complete: the chairman's unit contains both departments,
	// and the agency is curated by the deputy's unit.
	var inside int
	e.pool.QueryRow(ctx, `select count(*) from org_unit_closure c join org_unit a on a.id = c.ancestor_id
		where a.external_id = 'RAIS' and c.depth > 0`).Scan(&inside)
	if inside != 3 {
		t.Errorf("units under the chairman: %d", inside)
	}
	var curator string
	e.pool.QueryRow(ctx, `select external_id from org_unit where id = $1`, *kadastr.CuratorUnitID).Scan(&curator)
	if curator != "DEPUTY-1" {
		t.Errorf("curator: %s", curator)
	}
	var headCode string
	e.pool.QueryRow(ctx, `select p.code from org_unit u join job_position p on p.id = u.head_position_id where u.external_id = 'DEP-1'`).Scan(&headCode)
	if headCode != "DIR" {
		t.Errorf("head position: %q", headCode)
	}
	if a := auditActions(t, e); !strings.Contains(a, "ORG_CHANGED") {
		t.Errorf("audit: %s", a)
	}
	var imported int
	e.pool.QueryRow(ctx, `select count(*) from audit_log where object_type = 'structure' and details ->> 'op' = 'imported'`).Scan(&imported)
	if imported != 1 {
		t.Errorf("import audit entries: %d", imported)
	}

	// Only once: afterwards the structure is changed in the interface.
	admin.ok("GET", "/structure-import", nil, &st)
	if st.Allowed {
		t.Error("import still allowed after loading")
	}
	if status, env, _ := importFile(t, admin, good, false); status != 409 || env.Code != "ERR-CONFLICT" {
		t.Errorf("second import: %d %s", status, env.Code)
	}
	if status, env, _ := importFile(t, admin, good, true); status != 409 {
		t.Errorf("second check: %d %s", status, env.Code)
	}

	// Only administrators.
	var anyUnit int64
	e.pool.QueryRow(ctx, `select min(id) from org_unit where active`).Scan(&anyUnit)
	_, giver := (&world{t: t, e: e, admin: admin}).person("importgiver", anyUnit, map[string]any{"role": "GIVER"})
	giver.fails("giver", "GET", "/structure-import", nil, 403, "AUTH-FORBIDDEN")
}
