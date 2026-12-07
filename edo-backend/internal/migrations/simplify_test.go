package migrations_test

// Migration 00012: subordinate organisations become bo'lims, the tree becomes blok -> bo'lim,
// and every active person ends up with one of the four roles (docs/employee-roles-spec.md §7).

import (
	"context"
	"encoding/json"
	"testing"

	"edo-backend/internal/migrations"
)

func TestSimplifiedStructureMigration(t *testing.T) {
	pool, schema := open(t)
	ctx := context.Background()
	r, err := migrations.New(ctx, pool, schema)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.UpTo(ctx, 11); err != nil {
		t.Fatal(err)
	}

	q := func(sql string, args ...any) (id int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, sql, args...).Scan(&id); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	ref := func(kind, code string) int64 {
		return q(`insert into reference_item (kind, code, name) values ($1, $2, jsonb_build_object('uz', $2::text)) returning id`, kind, code)
	}
	gov, ut := ref("ORG_TYPE", "GOV"), ref("UNIT_TYPE", "U")
	pos := q(`insert into job_position (code, name, category) values ('BOSH', '{"uz": "Bosh"}', 'SPECIALIST') returning id`)

	// The structure as the Committee workbook loaded it.
	qomita := q(`insert into organization (code, name, type_id) values ('QOMITA', '{"uz": "Qo''mita"}', $1) returning id`, gov)
	unit := func(org int64, parent *int64, name string) int64 {
		return q(`insert into org_unit (organization_id, parent_id, name, type_id) values ($1, $2, jsonb_build_object('uz', $3::text), $4) returning id`,
			org, parent, name, ut)
	}
	rais := unit(qomita, nil, "Rais")
	blok1 := unit(qomita, &rais, "Blok 1")
	blok2 := unit(qomita, &rais, "Blok 2")
	mustaqil := unit(qomita, &rais, "Mustaqil")
	u01 := unit(qomita, &blok1, "U01")
	u02 := unit(qomita, &blok1, "U02")
	u02a := unit(qomita, &u02, "U02 sektor") // a third level, folded into U02
	u08 := unit(qomita, &blok2, "U08")
	u28 := unit(qomita, &mustaqil, "U28")
	sub := func(code, name string, curator int64) int64 {
		return q(`insert into organization (code, name, type_id, parent_id, curator_unit_id, in_staff)
		          values ($1, jsonb_build_object('uz', $2::text), $3, $4, $5, false) returning id`, code, name, gov, qomita, curator)
	}
	kadastr := sub("ORG05", "Kadastr agentligi", blok1)
	kadastrRah := unit(kadastr, nil, "Rahbariyat")
	markaz := sub("ORG12", "Respublika markazi", u08) // curated by a bo'lim: goes to its block
	markazRah := unit(markaz, nil, "Rahbariyat")
	markazSek := unit(markaz, &markazRah, "Sektor")
	exec(`insert into org_unit_closure (ancestor_id, descendant_id, depth)
	      with recursive t as (select id a, id d, 0 n from org_unit
	                           union all select t.a, x.id, t.n + 1 from t join org_unit x on x.parent_id = t.d)
	      select a, d, n from t`)

	type person struct {
		login, pinfl string
		unit         int64
		roles        [][2]any // role, scope (nil or unit id)
	}
	people := []person{
		{"admin", "", 0, [][2]any{{"ADMIN", nil}}},
		{"rais", "10000000000001", rais, [][2]any{{"HEAD", nil}}},
		{"fayziyev", "10000000000002", blok1, [][2]any{{"HEAD", blok1}}},
		{"rustambekov", "10000000000003", blok2, [][2]any{{"HEAD", nil}}}, // unscoped, sits in a block
		{"latifjonov", "10000000000004", u01, [][2]any{{"HEAD", u01}}},
		{"xoldorov", "10000000000005", u02a, [][2]any{{"EXECUTOR", nil}}},
		{"turdiyev", "10000000000006", kadastrRah, [][2]any{{"HEAD", kadastrRah}}},
		{"fayzullayev", "10000000000007", kadastrRah, [][2]any{{"EXECUTOR", nil}}},
		{"atadjanov", "", markazSek, [][2]any{{"EXECUTOR", nil}}},
		{"sultanov", "10000000000009", u28, [][2]any{{"GIVER", nil}, {"HEAD", u28}, {"EXECUTOR", nil}}},
		{"nobody", "10000000000010", u28, nil},
	}
	emp := map[string]int64{}
	for _, p := range people {
		var pinfl *string
		if p.pinfl != "" {
			pinfl = &p.pinfl
		}
		id := q(`insert into employee (full_name, login, pinfl) values ($1, $1, $2) returning id`, p.login, pinfl)
		emp[p.login] = id
		if p.unit != 0 {
			exec(`insert into employment (employee_id, unit_id, position_id, start_date) values ($1, $2, $3, edo_today() - 30)`, id, p.unit, pos)
		}
		for _, r := range p.roles {
			exec(`insert into role_assignment (employee_id, role, scope_unit_id) values ($1, $2, $3)`, id, r[0], r[1])
		}
	}
	// An open task whose executor is sultanov, who becomes a nazoratchi and can no longer execute.
	x := seed(t, pool)
	task := q(`insert into task (number, doc_type_id, task_type_id, form_id, text, giver_id, distribution, recurrence, due_date)
	           values ('T-1', $1, $2, $3, 'x', $4, 'EQUAL', 'ONCE', edo_today() + 5) returning id`, x.doc, x.typ, x.form, emp["rais"])
	exec(`insert into task_executor (task_id, employee_id, role, status) values ($1, $2, 'EQUAL', 'IN_PROGRESS')`, task, emp["sultanov"])

	if err := r.Up(ctx); err != nil {
		t.Fatal(err)
	}

	// One active organisation; no unit deeper than a bo'lim.
	if n := q(`select count(*) from organization where active`); n != 1 {
		t.Errorf("%d active organisations, want 1", n)
	}
	if n := q(`select count(*) from org_unit where organization_id <> $1`, qomita); n != 0 {
		t.Errorf("%d units outside the main organisation", n)
	}
	if n := q(`select count(*) from org_unit_closure where depth > 1`); n != 0 {
		t.Errorf("%d closure rows deeper than blok -> bo'lim", n)
	}
	parent := func(u int64) int64 {
		return q(`select coalesce(parent_id, 0) from org_unit where id = $1`, u)
	}
	active := func(u int64) bool {
		var a bool
		pool.QueryRow(ctx, `select active from org_unit where id = $1`, u).Scan(&a)
		return a
	}
	for name, u := range map[string]int64{"rais": rais, "blok1": blok1, "blok2": blok2, "mustaqil": mustaqil} {
		if p := parent(u); p != 0 || !active(u) {
			t.Errorf("%s: parent %d active %v, want an active block", name, p, active(u))
		}
	}
	if parent(kadastrRah) != blok1 || parent(markazRah) != blok2 {
		t.Errorf("subordinate organisations: kadastr under %d (want %d), markaz under %d (want %d)",
			parent(kadastrRah), blok1, parent(markazRah), blok2)
	}
	var name string
	pool.QueryRow(ctx, `select name ->> 'uz' from org_unit where id = $1`, kadastrRah).Scan(&name)
	if name != "Kadastr agentligi" {
		t.Errorf("the agency's bo'lim is called %q", name)
	}
	if active(u02a) || active(markazSek) || parent(u02a) != blok1 {
		t.Errorf("folded units must be inactive bo'lims: u02a active=%v parent=%d, sektor active=%v", active(u02a), parent(u02a), active(markazSek))
	}
	unitOf := func(login string) int64 {
		return q(`select coalesce((select unit_id from employment where employee_id = $1 and is_primary and end_date is null), 0)`, emp[login])
	}
	if unitOf("xoldorov") != u02 || unitOf("atadjanov") != markazRah {
		t.Errorf("people of folded units: xoldorov in %d (want %d), atadjanov in %d (want %d)",
			unitOf("xoldorov"), u02, unitOf("atadjanov"), markazRah)
	}
	if n := q(`select count(*) from employment where employee_id = $1`, emp["xoldorov"]); n != 2 {
		t.Errorf("xoldorov has %d workplaces, want the old one closed and a new one", n)
	}

	// Roles.
	roleOf := func(login string) string {
		var s string
		pool.QueryRow(ctx, `select coalesce(string_agg(role || coalesce(':' || scope_unit_id, ''), ',' order by role), '')
		                      from role_assignment where employee_id = $1`, emp[login]).Scan(&s)
		return s
	}
	want := map[string]string{
		"admin":       "ADMIN",
		"rais":        "GIVER",
		"fayziyev":    "EXECUTOR,HEAD:" + itoa(blok1),
		"rustambekov": "EXECUTOR,HEAD:" + itoa(blok2),
		"latifjonov":  "EXECUTOR",
		"xoldorov":    "EXECUTOR",
		"turdiyev":    "EXECUTOR",
		"fayzullayev": "EXECUTOR",
		"atadjanov":   "EXECUTOR",
		"sultanov":    "GIVER",
		"nobody":      "EXECUTOR",
	}
	for login, w := range want {
		if got := roleOf(login); got != w {
			t.Errorf("%s: roles %q, want %q", login, got, w)
		}
	}

	// Positions, logins, tasks and the report.
	if n := q(`select count(*) from employment e join job_position j on j.id = e.position_id where e.end_date is null and j.code <> 'XODIM'`); n != 0 {
		t.Errorf("%d open workplaces without the XODIM position", n)
	}
	var login string
	pool.QueryRow(ctx, `select login from employee where id = $1`, emp["fayziyev"]).Scan(&login)
	if login != "10000000000002" {
		t.Errorf("fayziyev's login is %q, want the PINFL", login)
	}
	pool.QueryRow(ctx, `select login from employee where id = $1`, emp["atadjanov"]).Scan(&login)
	if login != "atadjanov" {
		t.Errorf("without a PINFL the login stays: got %q", login)
	}
	var flagged bool
	pool.QueryRow(ctx, `select needs_reassign from task where id = $1`, task).Scan(&flagged)
	if !flagged {
		t.Error("the task of the new nazoratchi is not flagged for reassignment")
	}
	var details []byte
	pool.QueryRow(ctx, `select details from audit_log where details ->> 'op' = 'simplified structure migration'`).Scan(&details)
	var report struct {
		Folded      []any    `json:"foldedOrganizations"`
		WithoutPinf []string `json:"withoutPinfl"`
	}
	if err := json.Unmarshal(details, &report); err != nil {
		t.Fatalf("migration report: %v (%s)", err, details)
	}
	noPinfl := map[string]bool{}
	for _, l := range report.WithoutPinf {
		noPinfl[l] = true
	}
	if len(report.Folded) != 2 || !noPinfl["atadjanov"] || noPinfl["fayziyev"] {
		t.Errorf("migration report: %s", details)
	}

	// Scopes are subtrees only: a deputy of block 1 covers the agency's bo'lim.
	var in bool
	pool.QueryRow(ctx, `select edo_unit_in_scope($1, $2)`, kadastrRah, blok1).Scan(&in)
	if !in {
		t.Error("the agency's bo'lim is not in block 1's scope")
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
