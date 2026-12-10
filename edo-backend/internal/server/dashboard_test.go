package server_test

// Dashboard, Excel export and svod report.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// reportWorld adds six tasks in known states to the usual world:
//
//	t1 Karimov + Saidov (equal), deadline in 10 days, sent 10 days ago
//	t2 Karimov, 2 days left (near)                    t3 Saidov, due today
//	t4 Qodirov (subordinate org), overdue by 3 days
//	t5 1-tur: Karimov main, Saidov co-executor, done on time
//	t6 Karimov, done 2 days after the deadline
type reportWorld struct {
	*world
	t1, t2, t3, t4, t5, t6 int64
}

func newReportWorld(t *testing.T) *reportWorld {
	w := &reportWorld{world: newWorld(t)}
	ctx := context.Background()
	w.t1 = w.send(with(w.base(w.karimovID, w.saidovID), "text", "Birinchi")).ID
	w.t2 = w.send(with(w.base(w.karimovID), "dueDate", day(2))).ID
	w.t3 = w.send(with(w.base(w.saidovID), "dueDate", day(0))).ID
	w.t4 = w.send(w.base(w.qodirovID)).ID
	w.t5 = w.send(with(w.base(), "distribution", "MAIN_WITH_CO", "executors", []any{
		map[string]any{"employeeId": w.karimovID, "role": "MAIN"}, map[string]any{"employeeId": w.saidovID, "role": "CO"}})).ID
	w.t6 = w.send(w.base(w.karimovID)).ID

	w.karimov.ok("POST", fmt.Sprintf("/tasks/%d/result", w.t1), map[string]any{"text": "Karimov natijasi"}, nil)
	w.saidov.ok("POST", fmt.Sprintf("/tasks/%d/result", w.t1), map[string]any{"text": "Saidov natijasi"}, nil)
	w.finish(w.t5, w.karimov, w.karimovID)
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() - 3 where id = $1`, w.t4)
	w.e.pool.Exec(ctx, `update task set due_date = edo_today() - 2 where id = $1`, w.t6)
	w.finish(w.t6, w.karimov, w.karimovID)
	w.e.pool.Exec(ctx, `update task set sent_at = now() - interval '10 days' where id = $1`, w.t1)
	return w
}

type countsT struct {
	Total, Done, DoneLate, InProgress, Overdue int64
	Percent                                    float64
}

type summaryT struct {
	countsT
	Near, Today int64
}

func (s *summaryT) UnmarshalJSON(b []byte) error {
	type plain struct {
		Total, Done, DoneLate, InProgress, Overdue, Near, Today int64
		Percent                                                 float64
	}
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return err
	}
	*s = summaryT{countsT{p.Total, p.Done, p.DoneLate, p.InProgress, p.Overdue, p.Percent}, p.Near, p.Today}
	return nil
}

func listTotal(a api, query string) int64 {
	a.t.Helper()
	resp, err := a.c.Get(a.base + "/tasks?size=1&" + query)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	var env struct{ Paging struct{ Total int64 } }
	json.NewDecoder(resp.Body).Decode(&env)
	return env.Paging.Total
}

func TestDashboard(t *testing.T) {
	w := newReportWorld(t)
	g := w.giver

	var s summaryT
	g.ok("GET", "/dashboard/summary", nil, &s)
	// A task counts once for its main executor and once for each equal executor: t1 has two
	// equal executors, so it counts twice; t5's co-executor is not counted.
	want := summaryT{countsT{Total: 7, Done: 2, DoneLate: 1, InProgress: 4, Overdue: 1, Percent: 28.6}, 1, 1}
	if s != want {
		t.Fatalf("summary:\n got  %+v\n want %+v", s, want)
	}
	// The list shows each task once: t1 is one row there.
	for query, n := range map[string]int64{"": s.Total - 1, "status=DONE": s.Done, "status=IN_PROGRESS": s.InProgress - 1,
		"status=OVERDUE": s.Overdue, "deadlineGroup=NEAR": s.Near, "deadlineGroup=TODAY": s.Today} {
		if got := listTotal(g, query); got != n {
			t.Errorf("list %q has %d rows, the dashboard says %d", query, got, n)
		}
	}
	// The period is the sending date.
	g.ok("GET", "/dashboard/summary?sentFrom="+day(-1), nil, &s)
	if s.Total != 5 || listTotal(g, "sentFrom="+day(-1)) != 5 {
		t.Errorf("tasks sent since yesterday: dashboard %d, list %d, want 5", s.Total, listTotal(g, "sentFrom="+day(-1)))
	}
	g.ok("GET", "/dashboard/summary?sentTo="+day(-5), nil, &s)
	if s.Total != 2 {
		t.Errorf("tasks sent five or more days ago: %d, want 2 (t1, once for each equal executor)", s.Total)
	}
	g.fails("bad period", "GET", "/dashboard/summary?sentFrom=yesterday", nil, 400, "ERR-VALIDATION")

	// Each person sees figures within their own visibility.
	for _, c := range []struct {
		who   string
		a     api
		total int64
	}{{"head of vertical A", w.headA, 4}, {"head of vertical B", w.headB, 3}, {"executor Karimov", w.karimov, 4}, {"administrator", w.admin, 0}} {
		c.a.ok("GET", "/dashboard/summary", nil, &s)
		if s.Total != c.total {
			t.Errorf("%s sees %d tasks on the dashboard, want %d", c.who, s.Total, c.total)
		}
	}

	// Overdue by form.
	var forms []struct {
		FormID int64
		Count  int64
	}
	g.ok("GET", "/dashboard/overdue-by-form", nil, &forms)
	if len(forms) != 1 || forms[0].Count != 1 || listTotal(g, fmt.Sprintf("status=OVERDUE&form=%d", forms[0].FormID)) != 1 {
		t.Errorf("overdue by form: %+v", forms)
	}

	// By executor: task–executor pairs, co-executors left out (BR-068, BR-027).
	var ex []struct {
		EmployeeID int64
		FullName   string
		countsT
	}
	g.ok("GET", "/dashboard/by-executor", nil, &ex)
	got := map[string]countsT{}
	for _, e := range ex {
		got[e.FullName] = e.countsT
	}
	if len(ex) != 3 || ex[0].FullName != "Karimov" ||
		got["Karimov"] != (countsT{Total: 4, Done: 2, DoneLate: 1, InProgress: 2, Percent: 50}) ||
		got["Saidov"] != (countsT{Total: 2, InProgress: 2}) ||
		got["Qodirov"] != (countsT{Total: 1, Overdue: 1}) {
		t.Fatalf("by executor: %+v", ex)
	}
	if n := listTotal(g, fmt.Sprintf("executorId=%d&responsible=true", w.saidovID)); n != 2 {
		t.Errorf("Saidov's tasks as a responsible executor: list has %d, want 2", n)
	}
	if n := listTotal(g, fmt.Sprintf("executorId=%d", w.saidovID)); n != 3 {
		t.Errorf("Saidov's tasks in any role: %d, want 3 (with the co-executor task)", n)
	}
	var top []struct{ FullName string }
	g.ok("GET", "/dashboard/by-executor?size=1", nil, &top)
	if len(top) != 1 || top[0].FullName != "Karimov" {
		t.Errorf("top 1 executor: %+v", top)
	}

	// By unit: top units of each organisation, then one level down with the people (BR-090).
	type unitT struct {
		UnitID      int64
		Label       string
		HasChildren bool
		countsT
	}
	var lvl struct {
		Units  []unitT
		People []struct {
			FullName string
			countsT
		}
	}
	// The top level is the blocks; the Rais block has no tasks and is left out.
	g.ok("GET", "/dashboard/by-unit", nil, &lvl)
	if len(lvl.Units) != 2 || lvl.Units[0].UnitID != w.depA || lvl.Units[0].Total != 4 || !lvl.Units[0].HasChildren ||
		lvl.Units[1].UnitID != w.depB || lvl.Units[1].Total != 3 {
		t.Fatalf("top units: %+v", lvl.Units)
	}
	for _, u := range lvl.Units {
		// Here every task has one counted executor in the unit, so the list of its tasks with
		// a responsible executor there has as many rows (t5's co-executor Saidov is not counted).
		if n := listTotal(g, fmt.Sprintf("unitId=%d&responsible=true", u.UnitID)); n != u.Total {
			t.Errorf("unit %s: list has %d, dashboard %d", u.Label, n, u.Total)
		}
	}
	// Under Deputy B: its bo'lims, the former agency among them.
	g.ok("GET", fmt.Sprintf("/dashboard/by-unit?parentId=%d", w.depB), nil, &lvl)
	if len(lvl.Units) != 2 || lvl.Units[0].UnitID != w.deptB || lvl.Units[0].Total != 2 || lvl.Units[1].UnitID != w.kadUnit || lvl.Units[1].Total != 1 {
		t.Fatalf("under Deputy B: %+v", lvl.Units)
	}
	g.ok("GET", fmt.Sprintf("/dashboard/by-unit?parentId=%d", w.sectionA1), nil, &lvl)
	if len(lvl.People) != 1 || lvl.People[0].FullName != "Karimov" || lvl.People[0].Total != 4 {
		t.Fatalf("people in Section A1: %+v", lvl.People)
	}
	// A closed task stays with the unit its executor had then (BR-064): Karimov moves to Dept B today.
	if _, err := w.e.pool.Exec(context.Background(),
		`update employment set start_date = edo_today() - 30, end_date = edo_today() - 1 where employee_id = $1`, w.karimovID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.e.pool.Exec(context.Background(),
		`insert into employment (employee_id, unit_id, position_id, start_date) values ($1, $2, (select id from job_position where code = 'XODIM'), edo_today())`, w.karimovID, w.deptB); err != nil {
		t.Fatal(err)
	}
	g.ok("GET", "/dashboard/by-unit", nil, &lvl)
	// Deputy A keeps the two closed tasks; the two open ones move to Deputy B with him
	// (Deputy B: t1 twice, once for each equal executor, now both there; t2, t3, t4).
	if lvl.Units[0].Total != 2 || lvl.Units[0].Done != 2 || lvl.Units[1].Total != 5 {
		t.Fatalf("after Karimov's transfer: %+v", lvl.Units)
	}
}

// download fetches a file; returns its bytes and the response.
func download(a api, path, lang string) ([]byte, *http.Response) {
	a.t.Helper()
	req, _ := http.NewRequest("GET", a.base+path, nil)
	req.Header.Set("Accept-Language", lang)
	resp, err := a.c.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return b, resp
}

func sheetRows(t *testing.T, b []byte) [][]string {
	t.Helper()
	x, err := excelize.OpenReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("not an Excel file: %v", err)
	}
	rows, err := x.GetRows(x.GetSheetList()[0])
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestExcelExport(t *testing.T) {
	w := newReportWorld(t)

	b, resp := download(w.giver, "/reports/tasks.xlsx", "ru")
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "spreadsheetml") ||
		!strings.Contains(resp.Header.Get("Content-Disposition"), "filename*=UTF-8''") {
		t.Fatalf("export: %d %v", resp.StatusCode, resp.Header)
	}
	rows := sheetRows(t, b)
	head := strings.Join(rows[0], "|")
	if !strings.HasPrefix(head, "Номер|Вид документа|Тип поручения|Форма поручения|Содержание") || !strings.Contains(head, "Комментарий исполнителя") {
		t.Fatalf("header: %s", head)
	}
	// One row per executor: t1 ×2, t5 ×2 (main and co-executor), the rest ×1.
	if len(rows) != 1+8 {
		t.Fatalf("%d data rows, want 8", len(rows)-1)
	}
	find := func(rows [][]string, text, executor string) []string {
		for _, r := range rows[1:] {
			if len(r) > 6 && r[6] == executor && strings.Contains(strings.Join(r, "|"), text) {
				return r
			}
		}
		return nil
	}
	if r := find(rows, "Birinchi", "Saidov"); r == nil || r[12] != "Saidov natijasi" || r[10] != "Исполняется" || r[11] != "Результат внесён" {
		t.Fatalf("Saidov's row of the first task, as the giver: %v", r)
	}
	var co []string
	for _, r := range rows[1:] {
		if r[6] == "Saidov" && r[7] == "Соисполнитель" {
			co = r
		}
	}
	if co == nil || co[11] != "—" {
		t.Fatalf("co-executor row: %v", co)
	}
	late := 0
	for _, r := range rows[1:] {
		if len(r) > 14 && r[14] == "Да" {
			late++
		}
	}
	if late != 1 {
		t.Errorf("%d rows marked late, want 1", late)
	}

	// The executor gets their own tasks, and not the other executors' results (FR-035).
	b, _ = download(w.karimov, "/reports/tasks.xlsx", "uz")
	rows = sheetRows(t, b)
	r := find(rows, "Birinchi", "Saidov")
	if r == nil || len(r) > 12 && r[12] != "" {
		t.Fatalf("Saidov's result leaked into Karimov's export: %v", r)
	}
	if r := find(rows, "Birinchi", "Karimov"); r == nil || r[12] != "Karimov natijasi" {
		t.Fatalf("Karimov's own result: %v", r)
	}
	for _, r := range rows[1:] {
		if r[6] == "Qodirov" {
			t.Fatal("a task outside Karimov's visibility was exported")
		}
	}
	// The filter applies.
	b, _ = download(w.giver, "/reports/tasks.xlsx?status=OVERDUE", "uz")
	if rows = sheetRows(t, b); len(rows) != 2 || rows[1][6] != "Qodirov" {
		t.Fatalf("overdue export: %v", rows)
	}
}

func TestSvod(t *testing.T) {
	w := newReportWorld(t)
	g := w.giver

	type svodT struct {
		GroupNames []string
		Rows       []struct {
			Keys     []string
			Subtotal bool
			countsT
		}
		Total   countsT
		Filters string
	}
	var s svodT
	_, env := call(t, g.c, "GET", g.base+"/reports/svod?groupBy=status", "ru", nil)
	json.Unmarshal(env.Data, &s)
	byKey := map[string]int64{}
	for _, r := range s.Rows {
		byKey[r.Keys[0]] = r.Total
	}
	if s.GroupNames[0] != "Статус" || byKey["Исполнено"] != 2 || byKey["Исполняется"] != 4 || byKey["Не исполнено"] != 1 ||
		s.Total.Total != 7 || s.Filters != "все поручения" {
		t.Fatalf("svod by status: %+v", s)
	}

	// By executor: the rows add up to the grand total, as in every grouping.
	g.ok("GET", "/reports/svod?groupBy=executor", nil, &s)
	var sum int64
	for _, r := range s.Rows {
		sum += r.Total
	}
	if sum != 7 || s.Total.Total != 7 {
		t.Fatalf("by executor: rows add up to %d, total %d (want 7 and 7)", sum, s.Total.Total)
	}

	// Two levels: unit, then form — with a subtotal per unit.
	g.ok("GET", "/reports/svod?groupBy=organization,status&status=IN_PROGRESS", nil, &s)
	if len(s.Rows) != 2 || !s.Rows[0].Subtotal || s.Rows[0].Total != 4 || s.Rows[1].Keys[1] != "Bajarilmoqda" ||
		!strings.Contains(s.Filters, "Holat: Bajarilmoqda") {
		t.Fatalf("two-level svod: %+v", s)
	}

	g.fails("no grouping", "GET", "/reports/svod", nil, 400, "ERR-VALIDATION")
	g.fails("three groupings", "GET", "/reports/svod?groupBy=unit,form,status", nil, 400, "ERR-VALIDATION")
	g.fails("unknown grouping", "GET", "/reports/svod?groupBy=salary", nil, 400, "ERR-VALIDATION")
	g.fails("same field twice", "GET", "/reports/svod?groupBy=form,form", nil, 400, "ERR-VALIDATION")
	w.karimov.fails("an executor asks for the svod", "GET", "/reports/svod?groupBy=status", nil, 403, "AUTH-FORBIDDEN")
	w.headA.ok("GET", "/reports/svod?groupBy=status", nil, &s)
	if s.Total.Total != 4 {
		t.Errorf("head of vertical A's svod covers %d tasks, want 4", s.Total.Total)
	}

	// The printable file: title, date, conditions, header, rows, grand total; A4 with the header repeated.
	b, resp := download(g, "/reports/svod.xlsx?groupBy=unit,form", "uz")
	if resp.StatusCode != 200 {
		t.Fatalf("svod file: %d %s", resp.StatusCode, b)
	}
	x, err := excelize.OpenReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := x.GetRows("Svod")
	last := rows[len(rows)-1]
	if rows[0][0] != "Topshiriqlar ijrosi bo'yicha svod hisobot" || !strings.HasPrefix(rows[1][0], "Sana: ") ||
		rows[2][0] != "Shartlar: barcha topshiriqlar" || rows[4][0] != "Bo'lim" || rows[4][2] != "Jami" ||
		last[0] != "JAMI" || last[2] != "7" || last[7] != "28.6" {
		t.Fatalf("svod sheet:\n%v", rows)
	}
	layout, _ := x.GetPageLayout("Svod")
	if layout.Size == nil || *layout.Size != 9 || layout.Orientation == nil || *layout.Orientation != "landscape" {
		t.Errorf("page layout: %+v", layout)
	}
	names := x.GetDefinedName()
	if len(names) != 1 || names[0].Name != "_xlnm.Print_Titles" || names[0].RefersTo != "'Svod'!$5:$5" {
		t.Errorf("print titles: %+v", names)
	}
}
