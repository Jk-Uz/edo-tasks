// Package report builds the Excel files: the task list export (section 7.2, FR-034,
// FR-035) and the svod report for the Chairman (section 7.3, BR-062, FR-036). Both take
// the same filter as the task list and stay within the reader's visibility (BR-063).
package report

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/xuri/excelize/v2"

	"edo-backend/internal/access"
	"edo-backend/internal/auth"
	"edo-backend/internal/customfield"
	"edo-backend/internal/dashboard"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
	"edo-backend/internal/task"
)

// maxExportRows protects the server from a runaway export; the requirement is 5000 rows.
const maxExportRows = 50000

type Service struct {
	pool   *pgxpool.Pool
	tasks  *task.Service
	fields *customfield.Service
	dash   *dashboard.Service
}

func NewService(pool *pgxpool.Pool, tasks *task.Service, fields *customfield.Service, dash *dashboard.Service) *Service {
	return &Service{pool: pool, tasks: tasks, fields: fields, dash: dash}
}

func tr(lang, code string) string { return i18n.T(lang, code, nil) }

// ---------- task list export ----------

// resultsVisible is a SQL condition on the executor row x: may the reader see that
// executor's result text? The same rule as on the task card (BR-055, BR-057).
func resultsVisible(p *auth.Principal, args *[]any) string {
	if access.CanManage(p) {
		return "true"
	}
	*args = append(*args, p.EmployeeID)
	conds := []string{fmt.Sprintf("x.employee_id = $%d", len(*args))}
	for _, r := range p.Roles {
		if r.Role != auth.RoleHead {
			continue
		}
		if r.ScopeUnitID == nil {
			return "true"
		}
		*args = append(*args, *r.ScopeUnitID)
		conds = append(conds, fmt.Sprintf(
			"edo_unit_in_scope(coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id)), $%d)", len(*args)))
	}
	return "(" + strings.Join(conds, " or ") + ")"
}

// ExportTasks writes the tasks matching f as an Excel sheet: one row per executor, so
// every executor's role, unit, status and comment can be read (section 7.2).
func (s *Service) ExportTasks(ctx context.Context, p *auth.Principal, f task.Filter, lang string) (*excelize.File, error) {
	args := []any{lang}
	cond, err := s.tasks.Where(ctx, p, f, &args)
	if err != nil {
		return nil, err
	}
	see := resultsVisible(p, &args)
	args = append(args, maxExportRows+1)
	rows, err := s.pool.Query(ctx, `
		select t.number,
		       coalesce(nullif(d.name ->> $1, ''), d.name ->> 'uz'),
		       coalesce(nullif(y.name ->> $1, ''), y.name ->> 'uz'),
		       coalesce(nullif(fm.name ->> $1, ''), fm.name ->> 'uz'),
		       coalesce(t.text, ''), g.full_name, e.full_name, x.role,
		       (select coalesce(nullif(u.name ->> $1, ''), u.name ->> 'uz') from org_unit u
		         where u.id = coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id))),
		       t.due_date, t.status, x.status,
		       case when `+see+` then (select n.text from task_entry n
		                                where n.executor_id = x.id and n.kind = 'RESULT' and n.withdrawn_at is null
		                                order by n.id desc limit 1) end,
		       (t.completed_at at time zone coalesce((select value #>> '{}' from system_setting where key = 'app.timezone'), 'Asia/Tashkent'))::date,
		       t.completed_late, t.custom
		  from task_v t
		  join reference_item d on d.id = t.doc_type_id
		  join reference_item y on y.id = t.task_type_id
		  join reference_item fm on fm.id = t.form_id
		  join employee g on g.id = t.giver_id
		  join task_executor x on x.task_id = t.id and x.removed_at is null
		  join employee e on e.id = x.employee_id
		 where `+cond+`
		 order by t.due_date nulls last, t.id, case x.role when 'MAIN' then 0 when 'EQUAL' then 1 else 2 end, x.id
		 limit $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	defs, err := s.fields.List(ctx, true)
	if err != nil {
		return nil, err
	}
	var extra []*customfield.Field
	for _, d := range defs {
		if d.ShowInExport {
			extra = append(extra, d)
		}
	}

	x := excelize.NewFile()
	sheet := tr(lang, "XLS-TASKS-TITLE")
	if len([]rune(sheet)) > 31 {
		sheet = string([]rune(sheet)[:31])
	}
	must(x.SetSheetName("Sheet1", sheet))
	head := []any{}
	for _, c := range []string{"XLS-NUMBER", "XLS-DOC-TYPE", "XLS-TASK-TYPE", "XLS-FORM", "XLS-SUMMARY", "XLS-GIVER",
		"XLS-EXECUTOR", "XLS-ROLE", "XLS-UNIT", "XLS-DUE", "XLS-STATUS", "XLS-EX-STATUS", "XLS-COMMENT", "XLS-DONE-DATE", "XLS-LATE"} {
		head = append(head, tr(lang, c))
	}
	for _, d := range extra {
		head = append(head, d.Label.In(lang))
	}
	sw, err := x.NewStreamWriter(sheet)
	if err != nil {
		return nil, err
	}
	st := newStyles(x)
	widths := []float64{16, 18, 14, 16, 60, 22, 24, 20, 30, 12, 14, 18, 50, 14, 12}
	for i, w := range widths {
		must(sw.SetColWidth(i+1, i+1, w))
	}
	if len(extra) > 0 {
		must(sw.SetColWidth(len(widths)+1, len(widths)+len(extra), 18))
	}
	must(sw.SetPanes(&excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}))
	must(sw.SetRow("A1", cells(head, st.header), excelize.RowOpts{Height: 30}))

	n := 1
	for rows.Next() {
		var (
			number, doc, typ, form, text, giver, executor, role string
			unit, exStatus, comment                             *string
			due, doneDate                                       *time.Time
			status                                              string
			late                                                bool
			custom                                              []byte
		)
		if err := rows.Scan(&number, &doc, &typ, &form, &text, &giver, &executor, &role, &unit,
			&due, &status, &exStatus, &comment, &doneDate, &late, &custom); err != nil {
			return nil, err
		}
		n++
		if n > maxExportRows+1 {
			return nil, httpx.Invalid("more than %d rows; narrow the filter", maxExportRows)
		}
		lateText := ""
		if status == "DONE" {
			lateText = tr(lang, "NO")
			if late {
				lateText = tr(lang, "YES")
			}
		}
		row := []any{number, doc, typ, form, task.PlainText(text), giver, executor, tr(lang, "ROLE-"+role), deref(unit),
			dateCell(due), tr(lang, "ST-"+status), statusText(lang, exStatus), deref(comment), dateCell(doneDate), lateText}
		values := map[string]any{}
		json.Unmarshal(custom, &values)
		for _, d := range extra {
			row = append(row, customText(d, values[d.Code], lang))
		}
		must(sw.SetRow(fmt.Sprintf("A%d", n), cells(row, st.body)))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	last, _ := excelize.CoordinatesToCellName(len(head), max(n, 2))
	if err := sw.Flush(); err != nil {
		return nil, err
	}
	if err := x.AutoFilter(sheet, "A1:"+last, nil); err != nil {
		return nil, err
	}
	landscape(x, sheet, 1)
	return x, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func dateCell(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("02.01.2006") // KK.OO.YYYY (BR-073)
}

func statusText(lang string, s *string) string {
	if s == nil {
		return "—" // a co-executor has no status
	}
	return tr(lang, "EX-"+*s)
}

// customText shows a stored custom value as a person reads it.
func customText(d *customfield.Field, v any, lang string) string {
	label := func(code any) string {
		for _, o := range d.Options {
			if o.Code == code {
				return o.Label.In(lang)
			}
		}
		return fmt.Sprint(code)
	}
	switch x := v.(type) {
	case nil:
		return ""
	case []any:
		out := make([]string, len(x))
		for i, c := range x {
			out[i] = label(c)
		}
		return strings.Join(out, ", ")
	case bool:
		if x {
			return tr(lang, "YES")
		}
		return tr(lang, "NO")
	case string:
		if d.Type == customfield.TypeSelect {
			return label(x)
		}
		if d.Type == customfield.TypeDate {
			if t, err := time.Parse("2006-01-02", x); err == nil {
				return t.Format("02.01.2006")
			}
		}
		return x
	case float64:
		return fmt.Sprintf("%.0f", x)
	}
	return fmt.Sprint(v)
}

// ---------- svod ----------

// The fields a svod can be grouped by (BR-062).
var groupFields = map[string]bool{
	"executor": true, "unit": true, "organization": true, "docType": true,
	"taskType": true, "form": true, "status": true, "month": true,
}

// Counts are a svod row's figures.
type Counts struct {
	Total      int64   `json:"total"`
	Done       int64   `json:"done"`
	DoneLate   int64   `json:"doneLate"`
	InProgress int64   `json:"inProgress"`
	Overdue    int64   `json:"overdue"`
	Percent    float64 `json:"percent"`
}

func (c *Counts) finish() {
	if c.Total > 0 {
		c.Percent = float64(int64(float64(c.Done)*1000/float64(c.Total)+0.5)) / 10
	}
}

type SvodRow struct {
	Keys     []string `json:"keys"`
	Subtotal bool     `json:"subtotal"` // the first group's total, when grouping by two fields
	Counts
}

type Svod struct {
	GroupBy     []string  `json:"groupBy"`
	GroupNames  []string  `json:"groupNames"`
	Rows        []SvodRow `json:"rows"`
	Total       Counts    `json:"total"` // each task once: equals the dashboard total
	Filters     string    `json:"filters"`
	GeneratedAt time.Time `json:"generatedAt"`
	// Table is the paper report "Topshiriqlar — ijrochilar kesimida": blocks, their units
	// and people, with every column filled. Only with groupBy=organization.
	Table *dashboard.Table `json:"table,omitempty"`
}

// MakeSvod counts the tasks matching f grouped by one or two fields. Grouping by
// executor counts task–executor pairs; by unit or organisation, a task once per unit;
// otherwise a task once (BR-068, BR-090). Co-executors are left out (BR-027).
func (s *Service) MakeSvod(ctx context.Context, p *auth.Principal, f task.Filter, groupBy []string, lang string) (*Svod, error) {
	if len(groupBy) == 0 || len(groupBy) > 2 {
		return nil, httpx.Invalid("groupBy: one or two of executor, unit, organization, docType, taskType, form, status, month")
	}
	if len(groupBy) == 2 && groupBy[0] == groupBy[1] {
		return nil, httpx.Invalid("groupBy: two different fields")
	}
	perExecutor := false
	for _, g := range groupBy {
		if !groupFields[g] {
			return nil, httpx.Invalid("groupBy: unknown field %q", g)
		}
		if g == "executor" || g == "unit" || g == "organization" {
			perExecutor = true
		}
	}
	args := []any{lang}
	cond, err := s.tasks.Where(ctx, p, f, &args)
	if err != nil {
		return nil, err
	}
	taskArgs := append([]any{}, args...) // the total below uses only the task condition
	out := &Svod{GroupBy: groupBy, GeneratedAt: time.Now()}
	for _, g := range groupBy {
		out.GroupNames = append(out.GroupNames, tr(lang, "GRP-"+g))
	}
	label := func(alias string) string {
		return fmt.Sprintf("coalesce(nullif(%[1]s.name ->> $1, ''), %[1]s.name ->> 'uz')", alias)
	}
	keys := map[string]string{
		"executor":     "e.full_name",
		"unit":         label("u"),
		"organization": label("o"),
		"docType":      label("rd"),
		"taskType":     label("rt"),
		"form":         label("rf"),
		"status":       "r.status",
		"month":        "to_char(r.due_date, 'YYYY-MM')",
	}
	joins := map[string]string{
		"executor":     "left join employee e on e.id = r.employee_id",
		"unit":         "left join org_unit u on u.id = r.unit_id",
		"organization": "left join org_unit ou on ou.id = r.unit_id left join organization o on o.id = ou.organization_id",
		"docType":      "join reference_item rd on rd.id = r.doc_type_id",
		"taskType":     "join reference_item rt on rt.id = r.task_type_id",
		"form":         "join reference_item rf on rf.id = r.form_id",
	}
	source := `(select t.* from t) r`
	if perExecutor {
		// Only executors the reader may see by person or unit: a deputy's svod shows a shared
		// task under his own vertical, not under another one (BR-057).
		unit := "coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id))"
		view := access.ExecutorInView(p, "t", "x.employee_id", unit, &args)
		source = `(select t.*, x.employee_id, ` + unit + ` as unit_id
		             from t join task_executor x on x.task_id = t.id and x.removed_at is null and x.role <> 'CO'
		            where ` + view + `) r`
	}
	var sel, join, grp []string
	for i, g := range groupBy {
		sel = append(sel, fmt.Sprintf("%s as k%d", keys[g], i))
		grp = append(grp, fmt.Sprintf("k%d", i))
		if j := joins[g]; j != "" {
			join = append(join, j)
		}
	}
	grouping := "group by " + strings.Join(grp, ", ")
	subtotal := "false"
	if len(groupBy) == 2 {
		grouping = "group by grouping sets ((k0, k1), (k0))"
		subtotal = "grouping(k1) = 1"
	}
	counts := `count(distinct r.id), count(distinct r.id) filter (where r.status = 'DONE'),
		count(distinct r.id) filter (where r.completed_late), count(distinct r.id) filter (where r.status = 'IN_PROGRESS'),
		count(distinct r.id) filter (where r.status = 'OVERDUE')`
	keyCols := "k0::text"
	if len(groupBy) == 2 {
		keyCols = "k0::text, k1::text"
	}
	// $1 (the language) is used only by some groupings; the cast keeps its type known.
	query := `with t as (select t.* from task_v t where $1::text is not null and ` + cond + `),
	              g as (select r.id, r.status, r.completed_late, ` + strings.Join(sel, ", ") + `
	                      from ` + source + ` ` + strings.Join(join, " ") + `)
	          select ` + keyCols + `, ` + subtotal + `, ` + strings.Replace(counts, "r.", "g.", -1) + `
	            from g r ` + grouping + `
	           order by k0 nulls last` + map[bool]string{true: ", k1 nulls first", false: ""}[len(groupBy) == 2]
	query = strings.Replace(query, "from g r "+grouping, "from g "+grouping, 1)
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	none := tr(lang, "NONE-VALUE")
	out.Rows, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (row SvodRow, err error) {
		keys := make([]*string, len(groupBy))
		dest := []any{}
		for i := range keys {
			dest = append(dest, &keys[i])
		}
		dest = append(dest, &row.Subtotal, &row.Total, &row.Done, &row.DoneLate, &row.InProgress, &row.Overdue)
		if err = r.Scan(dest...); err != nil {
			return
		}
		for i, k := range keys {
			v := none
			if k != nil {
				v = *k
				switch groupBy[i] {
				case "status":
					v = tr(lang, "ST-"+v)
				case "month":
					if t, e := time.Parse("2006-01", v); e == nil {
						v = t.Format("01.2006")
					}
				}
			}
			if row.Subtotal && i == 1 {
				v = ""
			}
			row.Keys = append(row.Keys, v)
		}
		row.finish()
		return
	})
	if err != nil {
		return nil, err
	}
	if out.Rows == nil {
		out.Rows = []SvodRow{}
	}
	tc := strings.Replace(counts, "r.", "t.", -1)
	// $1 (the language) is not used here; the cast keeps its type known.
	if err := s.pool.QueryRow(ctx, `select `+tc+` from task_v t where $1::text is not null and `+cond, taskArgs...).Scan(
		&out.Total.Total, &out.Total.Done, &out.Total.DoneLate, &out.Total.InProgress, &out.Total.Overdue); err != nil {
		return nil, err
	}
	out.Total.finish()
	if len(groupBy) == 1 && groupBy[0] == "organization" {
		if out.Table, err = s.dash.Table(ctx, p, f, lang); err != nil {
			return nil, err
		}
	}
	out.Filters, err = s.describe(ctx, p, f, lang)
	return out, err
}

// describe puts the filter into words for the report's heading.
func (s *Service) describe(ctx context.Context, p *auth.Principal, f task.Filter, lang string) (string, error) {
	var parts []string
	add := func(code, value string) { parts = append(parts, tr(lang, "FLT-"+code)+": "+value) }
	nameOf := func(q string, id int64) string {
		var v string
		if err := s.pool.QueryRow(ctx, q, id, lang).Scan(&v); err != nil {
			return fmt.Sprint(id)
		}
		return v
	}
	ref := `select coalesce(nullif(name ->> $2, ''), name ->> 'uz') from reference_item where id = $1`
	date := func(d string) string {
		if t, err := time.Parse("2006-01-02", d); err == nil {
			return t.Format("02.01.2006")
		}
		return d
	}
	period := func(from, to string) string {
		switch {
		case from != "" && to != "":
			return date(from) + " – " + date(to)
		case from != "":
			return "≥ " + date(from)
		default:
			return "≤ " + date(to)
		}
	}
	if f.SentFrom != "" || f.SentTo != "" {
		add("sent", period(f.SentFrom, f.SentTo))
	}
	if f.Status != "" {
		add("status", tr(lang, "ST-"+f.Status))
	}
	if f.DeadlineGroup != "" {
		add("deadlineGroup", tr(lang, "DG-"+f.DeadlineGroup))
	}
	if f.DueFrom != "" || f.DueTo != "" {
		add("due", period(f.DueFrom, f.DueTo))
	}
	if f.DocTypeID != 0 {
		add("docType", nameOf(ref, f.DocTypeID))
	}
	if f.TaskTypeID != 0 {
		add("taskType", nameOf(ref, f.TaskTypeID))
	}
	if f.FormID != 0 {
		add("form", nameOf(ref, f.FormID))
	}
	if f.UnitID != 0 {
		add("unit", nameOf(`select coalesce(nullif(name ->> $2, ''), name ->> 'uz') from org_unit where id = $1`, f.UnitID))
	}
	if f.ExecutorID != 0 {
		add("executor", nameOf(`select full_name || left($2, 0) from employee where id = $1`, f.ExecutorID))
	}
	if f.GiverID != 0 {
		add("giver", nameOf(`select full_name || left($2, 0) from employee where id = $1`, f.GiverID))
	}
	if f.Query != "" {
		add("q", "«"+f.Query+"»")
	}
	if f.Mine {
		parts = append(parts, tr(lang, "FLT-mine"))
	}
	if f.NeedsReassign {
		parts = append(parts, tr(lang, "FLT-needsReassign"))
	}
	if f.AwaitingReview {
		parts = append(parts, tr(lang, "FLT-awaitingReview"))
	}
	if len(f.Custom) > 0 {
		defs, err := s.fields.List(ctx, true)
		if err != nil {
			return "", err
		}
		codes := make([]string, 0, len(f.Custom))
		for code := range f.Custom {
			codes = append(codes, code)
		}
		sort.Strings(codes)
		for _, code := range codes {
			v := f.Custom[code]
			name, text := code, v
			for _, d := range defs {
				if d.Code != code {
					continue
				}
				name = d.Label.In(lang)
				switch d.Type {
				case customfield.TypeBoolean:
					text = customText(d, v == "true", lang)
				default: // a select or multi-select filter names one option
					text = customText(d, v, lang)
					if d.Type == customfield.TypeMultiSelect {
						text = customText(d, []any{v}, lang)
					}
				}
			}
			parts = append(parts, name+": "+text)
		}
	}
	if len(parts) == 0 {
		return tr(lang, "SVOD-NO-FILTERS"), nil
	}
	return strings.Join(parts, "; "), nil
}

// SvodFile lays the svod out for printing on A4 (BR-062): title, date, conditions, the
// table with its header repeated on every page, subtotals and the grand total.
func (s *Service) SvodFile(sv *Svod, lang string) *excelize.File {
	x := excelize.NewFile()
	sheet := "Svod"
	must(x.SetSheetName("Sheet1", sheet))
	st := newStyles(x)
	nKeys := len(sv.GroupBy)
	heads := append([]string{}, sv.GroupNames...)
	for _, c := range []string{"SVOD-TOTAL", "SVOD-DONE", "SVOD-LATE", "SVOD-IN-PROGRESS", "SVOD-OVERDUE", "SVOD-PERCENT"} {
		heads = append(heads, tr(lang, c))
	}
	lastCol, _ := excelize.ColumnNumberToName(len(heads))
	cell := func(col, row int) string { c, _ := excelize.CoordinatesToCellName(col, row); return c }

	must(x.MergeCell(sheet, "A1", lastCol+"1"))
	must(x.SetCellStr(sheet, "A1", tr(lang, "SVOD-TITLE")))
	must(x.SetCellStyle(sheet, "A1", "A1", st.title))
	must(x.SetRowHeight(sheet, 1, 24))
	must(x.MergeCell(sheet, "A2", lastCol+"2"))
	must(x.SetCellStr(sheet, "A2", i18n.T(lang, "SVOD-DATE", map[string]string{"date": sv.GeneratedAt.In(response.Tashkent).Format("02.01.2006 15:04")})))
	must(x.MergeCell(sheet, "A3", lastCol+"3"))
	must(x.SetCellStr(sheet, "A3", i18n.T(lang, "SVOD-FILTERS", map[string]string{"filters": sv.Filters})))
	must(x.SetCellStyle(sheet, "A2", "A3", st.note))
	must(x.SetRowHeight(sheet, 3, 30))

	const headRow = 5
	for i, h := range heads {
		must(x.SetCellStr(sheet, cell(i+1, headRow), h))
	}
	must(x.SetCellStyle(sheet, cell(1, headRow), cell(len(heads), headRow), st.header))
	must(x.SetRowHeight(sheet, headRow, 32))

	row := headRow
	put := func(keys []string, c Counts, style, numStyle, pctStyle int) {
		row++
		for i, k := range keys {
			must(x.SetCellStr(sheet, cell(i+1, row), k))
		}
		for i, v := range []int64{c.Total, c.Done, c.DoneLate, c.InProgress, c.Overdue} {
			must(x.SetCellInt(sheet, cell(nKeys+i+1, row), v))
		}
		must(x.SetCellFloat(sheet, cell(nKeys+6, row), c.Percent, 1, 64))
		must(x.SetCellStyle(sheet, cell(1, row), cell(nKeys, row), style))
		must(x.SetCellStyle(sheet, cell(nKeys+1, row), cell(nKeys+5, row), numStyle))
		must(x.SetCellStyle(sheet, cell(nKeys+6, row), cell(nKeys+6, row), pctStyle))
	}
	for _, r := range sv.Rows {
		keys := r.Keys
		if r.Subtotal {
			keys = []string{r.Keys[0] + " — " + tr(lang, "SVOD-SUBTOTAL"), ""}
			put(keys, r.Counts, st.subtotal, st.subtotalNum, st.subtotalPct)
			continue
		}
		put(keys, r.Counts, st.body, st.num, st.pct)
	}
	totalKeys := make([]string, nKeys)
	totalKeys[0] = tr(lang, "SVOD-GRAND")
	put(totalKeys, sv.Total, st.total, st.totalNum, st.totalPct)

	for i := 1; i <= nKeys; i++ {
		must(x.SetColWidth(sheet, cell(i, 1)[:1], cell(i, 1)[:1], 34))
	}
	first, _ := excelize.ColumnNumberToName(nKeys + 1)
	must(x.SetColWidth(sheet, first, lastCol, 13))
	must(x.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: headRow, TopLeftCell: cell(1, headRow+1), ActivePane: "bottomLeft"}))
	must(x.SetDefinedName(&excelize.DefinedName{Name: "_xlnm.Print_Titles", RefersTo: fmt.Sprintf("'%s'!$%d:$%d", sheet, headRow, headRow), Scope: sheet}))
	if nKeys == 2 {
		landscape(x, sheet, 1)
	} else {
		portrait(x, sheet)
	}
	return x
}

// ---------- layout ----------

type styles struct{ title, note, header, body, num, pct, subtotal, subtotalNum, subtotalPct, total, totalNum, totalPct int }

func newStyles(x *excelize.File) styles {
	border := []excelize.Border{
		{Type: "left", Color: "B6C8ED", Style: 1}, {Type: "right", Color: "B6C8ED", Style: 1},
		{Type: "top", Color: "B6C8ED", Style: 1}, {Type: "bottom", Color: "B6C8ED", Style: 1},
	}
	mk := func(s *excelize.Style) int { id, err := x.NewStyle(s); must(err); return id }
	font := func(bold bool) *excelize.Font { return &excelize.Font{Family: "Arial", Size: 10, Bold: bold} }
	fill := func(color string) excelize.Fill {
		return excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{color}}
	}
	wrap := &excelize.Alignment{Vertical: "top", WrapText: true}
	right := &excelize.Alignment{Horizontal: "right", Vertical: "top"}
	pct := "0.0"
	return styles{
		title:       mk(&excelize.Style{Font: &excelize.Font{Family: "Arial", Size: 14, Bold: true}, Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"}}),
		note:        mk(&excelize.Style{Font: &excelize.Font{Family: "Arial", Size: 10, Color: "555555"}, Alignment: &excelize.Alignment{WrapText: true, Vertical: "top"}}),
		header:      mk(&excelize.Style{Font: font(true), Fill: fill("E2EFDA"), Border: border, Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center", WrapText: true}}),
		body:        mk(&excelize.Style{Font: font(false), Border: border, Alignment: wrap}),
		num:         mk(&excelize.Style{Font: font(false), Border: border, Alignment: right}),
		pct:         mk(&excelize.Style{Font: font(false), Border: border, Alignment: right, CustomNumFmt: &pct}),
		subtotal:    mk(&excelize.Style{Font: font(true), Fill: fill("F2F2F2"), Border: border, Alignment: wrap}),
		subtotalNum: mk(&excelize.Style{Font: font(true), Fill: fill("F2F2F2"), Border: border, Alignment: right}),
		subtotalPct: mk(&excelize.Style{Font: font(true), Fill: fill("F2F2F2"), Border: border, Alignment: right, CustomNumFmt: &pct}),
		total:       mk(&excelize.Style{Font: font(true), Fill: fill("FDF9EB"), Border: border, Alignment: wrap}),
		totalNum:    mk(&excelize.Style{Font: font(true), Fill: fill("FDF9EB"), Border: border, Alignment: right}),
		totalPct:    mk(&excelize.Style{Font: font(true), Fill: fill("FDF9EB"), Border: border, Alignment: right, CustomNumFmt: &pct}),
	}
}

const paperA4 = 9

func pageSetup(x *excelize.File, sheet, orientation string, fitWide int) {
	must(x.SetSheetProps(sheet, &excelize.SheetPropsOptions{FitToPage: ptr(true)}))
	must(x.SetPageLayout(sheet, &excelize.PageLayoutOptions{Size: ptr(paperA4), Orientation: &orientation, FitToWidth: &fitWide, FitToHeight: ptr(0)}))
	must(x.SetPageMargins(sheet, &excelize.PageLayoutMarginsOptions{Left: ptr(0.5), Right: ptr(0.5), Top: ptr(0.6), Bottom: ptr(0.6)}))
	must(x.SetHeaderFooter(sheet, &excelize.HeaderFooterOptions{OddFooter: "&C&P / &N"}))
}

func landscape(x *excelize.File, sheet string, fitWide int) {
	pageSetup(x, sheet, "landscape", fitWide)
}
func portrait(x *excelize.File, sheet string) { pageSetup(x, sheet, "portrait", 1) }

func ptr[T any](v T) *T { return &v }

// must: these calls fail only on programming errors (bad cell names, bad styles).
func must(err error) {
	if err != nil {
		panic(err)
	}
}

func cells(values []any, style int) []any {
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = excelize.Cell{StyleID: style, Value: v}
	}
	return out
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes mounts /reports. The export is for everyone (an executor gets their own tasks);
// the svod is for task givers and heads (FR-036).
func (h *Handler) Routes(r chi.Router) {
	r.Route("/reports", func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Get("/tasks.xlsx", h.exportTasks)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(auth.RoleGiver, auth.RoleHead))
			r.Get("/svod", h.svod)
			r.Get("/svod.xlsx", h.svodFile)
		})
	})
}

func groupBy(r *http.Request) []string {
	var out []string
	for _, g := range strings.Split(r.URL.Query().Get("groupBy"), ",") {
		if g = strings.TrimSpace(g); g != "" {
			out = append(out, g)
		}
	}
	return out
}

func (h *Handler) exportTasks(w http.ResponseWriter, r *http.Request) {
	lang := i18n.LangFrom(r.Context())
	x, err := h.svc.ExportTasks(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r), lang)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	send(w, x, tr(lang, "XLS-TASKS-TITLE"))
}

func (h *Handler) svod(w http.ResponseWriter, r *http.Request) {
	sv, err := h.svc.MakeSvod(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r), groupBy(r), i18n.LangFrom(r.Context()))
	httpx.Write(w, r, sv, err)
}

func (h *Handler) svodFile(w http.ResponseWriter, r *http.Request) {
	lang := i18n.LangFrom(r.Context())
	sv, err := h.svc.MakeSvod(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r), groupBy(r), lang)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	send(w, h.svc.SvodFile(sv, lang), tr(lang, "SVOD-TITLE"))
}

// send writes the workbook as a download named after its title and today's date.
func send(w http.ResponseWriter, x *excelize.File, title string) {
	defer x.Close()
	name := fmt.Sprintf("%s %s.xlsx", title, time.Now().In(response.Tashkent).Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="report.xlsx"; filename*=UTF-8''`+url.PathEscape(name))
	w.Header().Set("Cache-Control", "no-store")
	x.WriteTo(w)
}
