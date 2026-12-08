// Package dashboard computes the figures of the main screen (section 7.1). Every figure
// is taken over the same filter as the task list, so clicking a number opens a list with
// exactly that many rows (FR-041).
//
// Counting follows BR-068 and BR-090: the cards count tasks (a task once); the executor
// table counts task–executor pairs; a unit counts a task once however many of its people
// work on it. Co-executors are left out of the executor and unit figures (BR-027).
package dashboard

import (
	"context"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/access"
	"edo-backend/internal/auth"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/task"
)

type Service struct {
	pool  *pgxpool.Pool
	tasks *task.Service
}

func NewService(pool *pgxpool.Pool, tasks *task.Service) *Service {
	return &Service{pool: pool, tasks: tasks}
}

// Counts is how many tasks are in each state.
type Counts struct {
	Total      int64   `json:"total"`
	Done       int64   `json:"done"`
	DoneLate   int64   `json:"doneLate"`
	InProgress int64   `json:"inProgress"`
	Overdue    int64   `json:"overdue"`
	Percent    float64 `json:"percent"` // done / total × 100, one decimal (BR-072)
}

func (c *Counts) finish() {
	if c.Total > 0 {
		c.Percent = math.Round(float64(c.Done)*1000/float64(c.Total)) / 10
	}
}

// countCols are the aggregate columns of Counts over rows with the task's id, status and late flag.
const countCols = `count(distinct t.id),
	count(distinct t.id) filter (where t.status = 'DONE'),
	count(distinct t.id) filter (where t.completed_late),
	count(distinct t.id) filter (where t.status = 'IN_PROGRESS'),
	count(distinct t.id) filter (where t.status = 'OVERDUE')`

func scanCounts(c *Counts) []any {
	return []any{&c.Total, &c.Done, &c.DoneLate, &c.InProgress, &c.Overdue}
}

// Summary is the row of cards (FR-037).
type Summary struct {
	Counts
	Near  int64 `json:"near"`  // in progress, 1–3 days left (BR-069)
	Today int64 `json:"today"` // due today (BR-070)
}

func (s *Service) Summary(ctx context.Context, p *auth.Principal, f task.Filter) (*Summary, error) {
	args := []any{}
	cond, err := s.tasks.Where(ctx, p, f, &args)
	if err != nil {
		return nil, err
	}
	out := &Summary{}
	err = s.pool.QueryRow(ctx, `select `+countCols+`,
		count(*) filter (where t.deadline_group = 'NEAR'), count(*) filter (where t.deadline_group = 'TODAY')
		from task_v t where `+cond, args...).Scan(append(scanCounts(&out.Counts), &out.Near, &out.Today)...)
	out.finish()
	return out, err
}

// FormCount is how many overdue tasks one form has (BR-071).
type FormCount struct {
	FormID int64  `json:"formId"`
	Label  string `json:"label"`
	Count  int64  `json:"count"`
}

func (s *Service) OverdueByForm(ctx context.Context, p *auth.Principal, f task.Filter, lang string) ([]FormCount, error) {
	args := []any{lang}
	cond, err := s.tasks.Where(ctx, p, f, &args)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		select r.id, coalesce(nullif(r.name ->> $1, ''), r.name ->> 'uz'), count(*)
		  from task_v t join reference_item r on r.id = t.form_id
		 where t.status = 'OVERDUE' and `+cond+`
		 group by r.id, r.name order by count(*) desc, r.id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (c FormCount, err error) {
		err = r.Scan(&c.FormID, &c.Label, &c.Count)
		return
	})
}

// pairs is the visible, filtered tasks joined with their main and equal executors and the
// unit each executor belongs to for this task: where they were when the task was closed,
// or where they work now (BR-064). $1 is the language.
//
// Only executors the reader may see in a breakdown are kept: a deputy sees a shared task
// under his own vertical's units and people, not under another vertical's (BR-057).
func pairs(p *auth.Principal, cond string, args *[]any) string {
	view := access.ExecutorInView(p, "t", "x.employee_id", "coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id))", args)
	return `
	with t as (select t.* from task_v t where ` + cond + `),
	     p as (select t.id, t.status, t.completed_late, x.employee_id,
	                  coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id)) as unit_id,
	                  x.status as executor_status, t.deadline_group, t.doc_type_id, t.form_id
	             from t join task_executor x on x.task_id = t.id and x.removed_at is null and x.role <> 'CO'
	            where ` + view + `)`
}

// ExecutorRow is one executor's tasks by state (FR-039).
type ExecutorRow struct {
	EmployeeID int64   `json:"employeeId"`
	FullName   string  `json:"fullName"`
	UnitName   *string `json:"unitName"`
	Counts
}

// ByExecutor ranks executors by how many tasks they have; limit 0 means all.
func (s *Service) ByExecutor(ctx context.Context, p *auth.Principal, f task.Filter, lang string, limit int) ([]ExecutorRow, error) {
	args := []any{lang}
	cond, err := s.tasks.Where(ctx, p, f, &args)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 1000
	}
	with := pairs(p, cond, &args)
	args = append(args, limit)
	rows, err := s.pool.Query(ctx, with+`
		select e.id, e.full_name,
		       (select coalesce(nullif(u.name ->> $1, ''), u.name ->> 'uz') from org_unit u where u.id = edo_employee_unit(e.id)),
		       `+countCols+`
		  from p t join employee e on e.id = t.employee_id
		 group by e.id, e.full_name
		 order by count(distinct t.id) desc, e.full_name
		 limit $`+itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (x ExecutorRow, err error) {
		err = r.Scan(append([]any{&x.EmployeeID, &x.FullName, &x.UnitName}, scanCounts(&x.Counts)...)...)
		x.finish()
		return
	})
}

// UnitRow is one unit with everything below it (FR-038, BR-090).
type UnitRow struct {
	UnitID      int64  `json:"unitId"`
	Label       string `json:"label"`
	HasChildren bool   `json:"hasChildren"`
	Counts
}

// UnitBreakdown is the units under one parent, and the people working directly in it.
type UnitBreakdown struct {
	Units  []UnitRow     `json:"units"`
	People []ExecutorRow `json:"people"`
}

// ByUnit opens one level of the structure: the blocks when parent is 0, otherwise the
// bo'lims of parent and the people who work directly in it. Units with no tasks are left out.
func (s *Service) ByUnit(ctx context.Context, p *auth.Principal, f task.Filter, lang string, parent int64) (*UnitBreakdown, error) {
	args := []any{lang}
	cond, err := s.tasks.Where(ctx, p, f, &args)
	if err != nil {
		return nil, err
	}
	with := pairs(p, cond, &args)
	args = append(args, parent)
	ph := "$" + itoa(len(args))
	rows, err := s.pool.Query(ctx, with+`
		select u.id, coalesce(nullif(u.name ->> $1, ''), u.name ->> 'uz'),
		       exists (select 1 from org_unit k where k.parent_id = u.id),
		       `+countCols+`
		  from org_unit u
		  join p t on edo_unit_in_scope(t.unit_id, u.id)
		 where (`+ph+` = 0 and u.parent_id is null
		           and u.organization_id in (select id from organization where parent_id is null))
		    or u.parent_id = `+ph+`
		 group by u.id, u.name, u.sort_order, u.organization_id
		 order by u.organization_id, u.sort_order, u.id`, args...)
	if err != nil {
		return nil, err
	}
	out := &UnitBreakdown{People: []ExecutorRow{}}
	out.Units, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x UnitRow, err error) {
		err = r.Scan(append([]any{&x.UnitID, &x.Label, &x.HasChildren}, scanCounts(&x.Counts)...)...)
		x.finish()
		return
	})
	if err != nil || parent == 0 {
		return out, err
	}
	rows, err = s.pool.Query(ctx, with+`
		select e.id, e.full_name, (select coalesce(nullif(u.name ->> $1, ''), u.name ->> 'uz') from org_unit u where u.id = `+ph+`), `+countCols+`
		  from p t join employee e on e.id = t.employee_id
		 where t.unit_id = `+ph+`
		 group by e.id, e.full_name order by count(distinct t.id) desc, e.full_name`, args...)
	if err != nil {
		return nil, err
	}
	out.People, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x ExecutorRow, err error) {
		err = r.Scan(append([]any{&x.EmployeeID, &x.FullName, &x.UnitName}, scanCounts(&x.Counts)...)...)
		x.finish()
		return
	})
	return out, err
}

// ---- Overview («Общие показатели») ----

// Cells are the figures of one row of the overview table, counted in task–executor pairs
// (main and equal executors; co-executors left out, BR-027), so rows add up to the total.
// A pair is done when its executor was released or the task is done; otherwise it is
// overdue when the task is overdue, else in progress. Today and near are in-progress pairs
// by the task's deadline group. ByDocType and ByForm are keyed by reference item id and
// hold only non-zero counts.
type Cells struct {
	Total      int64            `json:"total"`
	Done       int64            `json:"done"`
	InProgress int64            `json:"inProgress"`
	Today      int64            `json:"today"`
	Near       int64            `json:"near"`
	Overdue    int64            `json:"overdue"`
	ByDocType  map[string]int64 `json:"byDocType"`
	ByForm     map[string]int64 `json:"byForm"`

	// For the svod table only (Table): done late, not done with 0–3 days left, and the
	// not-done pairs (overdue included) by doc type and form.
	doneLate   int64
	soon       int64
	openByDoc  map[string]int64
	openByForm map[string]int64
}

func newCells() Cells {
	return Cells{ByDocType: map[string]int64{}, ByForm: map[string]int64{}, openByDoc: map[string]int64{}, openByForm: map[string]int64{}}
}

// pairAgg is a bucket of pairs with the same executor, unit, state, deadline group, doc type and form.
type pairAgg struct {
	employeeID int64
	fullName   string
	unitID     *int64
	state      string
	deadline   *string
	docType    int64
	form       int64
	late       bool
	n          int64
}

func (c *Cells) add(a pairAgg) {
	c.Total += a.n
	switch a.state {
	case "DONE":
		c.Done += a.n
		if a.late {
			c.doneLate += a.n
		}
	case "OVERDUE":
		c.Overdue += a.n
	default:
		c.InProgress += a.n
		if a.deadline != nil {
			switch *a.deadline {
			case "TODAY":
				c.Today += a.n
				c.soon += a.n
			case "NEAR":
				c.Near += a.n
				c.soon += a.n
			}
		}
	}
	doc, form := strconv.FormatInt(a.docType, 10), strconv.FormatInt(a.form, 10)
	c.ByDocType[doc] += a.n
	c.ByForm[form] += a.n
	if a.state != "DONE" {
		c.openByDoc[doc] += a.n
		c.openByForm[form] += a.n
	}
}

func (c *Cells) merge(o Cells) {
	c.Total += o.Total
	c.Done += o.Done
	c.InProgress += o.InProgress
	c.Today += o.Today
	c.Near += o.Near
	c.Overdue += o.Overdue
	for k, v := range o.ByDocType {
		c.ByDocType[k] += v
	}
	for k, v := range o.ByForm {
		c.ByForm[k] += v
	}
	c.doneLate += o.doneLate
	c.soon += o.soon
	for k, v := range o.openByDoc {
		c.openByDoc[k] += v
	}
	for k, v := range o.openByForm {
		c.openByForm[k] += v
	}
}

// RefColumn is one doc-type or form column of the overview table.
type RefColumn struct {
	ID    int64  `json:"id"`
	Code  string `json:"code"`
	Label string `json:"label"`
}

type OverviewColumns struct {
	DocTypes []RefColumn `json:"docTypes"`
	Forms    []RefColumn `json:"forms"`
}

// Person is one person of an overview row, with their own figures in that row (zero when
// they have no pairs there); the people's cells add up to the row's.
type Person struct {
	ID       int64  `json:"id"`
	FullName string `json:"fullName"`
	Cells    Cells  `json:"cells"`
}

// OverviewRow is one row of a group: "direct" (people working in the group's unit itself)
// or "unit" (a sub-unit, or a subordinate organisation the group curates, with everything below it).
type OverviewRow struct {
	Kind     string   `json:"kind"`
	UnitID   int64    `json:"unitId"`
	Label    string   `json:"label,omitempty"`
	External bool     `json:"external"`
	People   []Person `json:"people"`
	Cells    Cells    `json:"cells"`
}

type OverviewGroup struct {
	UnitID   int64         `json:"unitId"`
	Label    string        `json:"label"`
	HeadName *string       `json:"headName"`
	Cells    Cells         `json:"cells"`
	Rows     []OverviewRow `json:"rows"`
}

type OverviewExecutor struct {
	EmployeeID int64   `json:"employeeId"`
	FullName   string  `json:"fullName"`
	UnitName   *string `json:"unitName"`
	External   bool    `json:"external"`
	Cells      Cells   `json:"cells"`
}

type OverviewExecutors struct {
	Items []OverviewExecutor `json:"items"`
	Total int64              `json:"total"`
}

type Overview struct {
	Columns   OverviewColumns    `json:"columns"`
	Total     Cells              `json:"total"`
	Groups    []OverviewGroup    `json:"groups"`
	Executors *OverviewExecutors `json:"executors"`
}

// formOrder is the order of the first form columns, as on the paper report.
var formOrder = []string{"TAQDIMOT", "AXBOROT", "HISOBOT", "AMALIY"}

const labelOf = `coalesce(nullif(%s.name ->> $1, ''), %s.name ->> 'uz')`

func label(alias string) string { return sprintf(labelOf, alias, alias) }

// Overview is the main table of the home page: pairs by vertical and unit (view "units")
// or by executor (view "executors", paged).
func (s *Service) Overview(ctx context.Context, p *auth.Principal, f task.Filter, lang, view string, page, size int) (*Overview, error) {
	if view == "" {
		view = "units"
	}
	if view != "units" && view != "executors" {
		return nil, httpx.Invalid("view must be units or executors")
	}
	out := &Overview{Total: newCells(), Groups: []OverviewGroup{}}
	var err error
	if out.Columns, err = s.overviewColumns(ctx, lang); err != nil {
		return nil, err
	}
	aggs, members, err := s.overviewData(ctx, p, f)
	if err != nil {
		return nil, err
	}
	for _, a := range aggs {
		out.Total.add(a)
	}
	if view == "executors" {
		out.Executors, err = s.overviewExecutors(ctx, lang, aggs, members, page, size)
	} else {
		out.Groups, err = s.overviewGroups(ctx, lang, p, f, aggs, members)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// overviewData reads the pairs, bucketed, and the people to list.
func (s *Service) overviewData(ctx context.Context, p *auth.Principal, f task.Filter) ([]pairAgg, []member, error) {
	args := []any{}
	cond, err := s.tasks.Where(ctx, p, f, &args)
	if err != nil {
		return nil, nil, err
	}
	with := pairs(p, cond, &args)
	rows, err := s.pool.Query(ctx, with+`
		select t.employee_id, e.full_name, t.unit_id,
		       case when t.executor_status = 'RELEASED' or t.status = 'DONE' then 'DONE'
		            when t.status = 'OVERDUE' then 'OVERDUE'
		            else 'IN_PROGRESS' end as state,
		       t.deadline_group, t.doc_type_id, t.form_id, t.completed_late, count(*)
		  from p t join employee e on e.id = t.employee_id
		 group by 1, 2, 3, 4, 5, 6, 7, 8`, args...)
	if err != nil {
		return nil, nil, err
	}
	aggs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (a pairAgg, err error) {
		err = r.Scan(&a.employeeID, &a.fullName, &a.unitID, &a.state, &a.deadline, &a.docType, &a.form, &a.late, &a.n)
		return
	})
	if err != nil {
		return nil, nil, err
	}
	members, err := s.overviewMembers(ctx, p, f)
	return aggs, members, err
}

// member is an active employee with a current unit whom the reader may see: the overview
// lists them even when they have no pairs, with zero cells.
type member struct {
	id     int64
	name   string
	unitID int64
}

// raisCond is true for the employee aliased e who is the Rais: an unscoped HEAD role valid
// today. The Rais gives tasks and never gets one, so the overview leaves him out.
const raisCond = `exists (select 1 from role_assignment ra
	        where ra.employee_id = e.id and ra.role = 'HEAD' and ra.scope_unit_id is null
	          and (ra.valid_from is null or ra.valid_from <= edo_today())
	          and (ra.valid_to is null or ra.valid_to >= edo_today()))`

// overviewMembers is everyone in the organisation the reader may see (EmployeeInView), but the Rais,
// narrowed by the filters that pick people: executor, unit and "mine". The other filters
// (state, type, period…) narrow tasks, not people, so everyone stays listed.
func (s *Service) overviewMembers(ctx context.Context, p *auth.Principal, f task.Filter) ([]member, error) {
	args := []any{}
	conds := []string{"e.unit_id is not null", "not " + raisCond, access.EmployeeInView(p, "e.id", "e.unit_id", &args)}
	if f.ExecutorID != 0 {
		args = append(args, f.ExecutorID)
		conds = append(conds, "e.id = $"+itoa(len(args)))
	}
	if f.Mine {
		args = append(args, p.EmployeeID)
		conds = append(conds, "e.id = $"+itoa(len(args)))
	}
	if f.UnitID != 0 {
		args = append(args, f.UnitID)
		conds = append(conds, "edo_unit_in_scope(e.unit_id, $"+itoa(len(args))+")")
	}
	rows, err := s.pool.Query(ctx, `
		select e.id, e.full_name, e.unit_id
		  from (select e.id, e.full_name, edo_employee_unit(e.id) as unit_id
		          from employee e where e.status = 'ACTIVE') e
		 where `+strings.Join(conds, " and ")+`
		 order by e.full_name, e.id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (m member, err error) {
		err = r.Scan(&m.id, &m.name, &m.unitID)
		return
	})
}

func (s *Service) overviewColumns(ctx context.Context, lang string) (OverviewColumns, error) {
	var out OverviewColumns
	rows, err := s.pool.Query(ctx, `
		select r.id, r.code, `+label("r")+`, r.kind
		  from reference_item r
		 where r.active and r.kind in ('DOC_TYPE', 'TASK_FORM')
		 order by r.kind, case when r.kind = 'TASK_FORM' then array_position($2::text[], r.code) end nulls last, r.sort_order, r.id`, lang, formOrder)
	if err != nil {
		return out, err
	}
	out.DocTypes, out.Forms = []RefColumn{}, []RefColumn{}
	var c RefColumn
	var kind string
	_, err = pgx.ForEachRow(rows, []any{&c.ID, &c.Code, &c.Label, &kind}, func() error {
		if kind == "DOC_TYPE" {
			out.DocTypes = append(out.DocTypes, c)
		} else {
			out.Forms = append(out.Forms, c)
		}
		return nil
	})
	return out, err
}

// overviewGroups lays the pairs out by block: one group per block (a top unit), whose rows
// are the block's own people and each of its bo'lims. Every member is placed in their row
// even with no pairs, and a bo'lim the reader may see is listed even when it is empty,
// unless a filter picks people (executor, unit, mine). A block is listed only with rows:
// the Rais and his block are never listed, since the Rais gets no tasks.
func (s *Service) overviewGroups(ctx context.Context, lang string, p *auth.Principal, f task.Filter, aggs []pairAgg, members []member) ([]OverviewGroup, error) {
	type unitRef struct {
		id, parent int64
		label      string
		external   bool
	}
	// Roots, groups, and the rows' units, in display order.
	rows, err := s.pool.Query(ctx, `
		with groups as (select u.* from org_unit u join organization o on o.id = u.organization_id
		                 where o.parent_id is null and u.parent_id is null)
		select 1 as lvl, g.id, 0::bigint, `+label("g")+`, false, g.sort_order, g.id, 0, 0::bigint
		  from groups g
		union all
		select 2, c.id, c.parent_id, `+label("c")+`, false, g.sort_order, g.id, c.sort_order, c.id
		  from org_unit c join groups g on g.id = c.parent_id
		 order by 1, 6, 7, 8, 9`, lang)
	if err != nil {
		return nil, err
	}
	var roots, groups, children, curated []unitRef
	var lvl int
	var u unitRef
	var s1, s2, s3 int64
	_, err = pgx.ForEachRow(rows, []any{&lvl, &u.id, &u.parent, &u.label, &u.external, &s1, &s2, &s3, new(int64)}, func() error {
		switch lvl {
		case 0:
			roots = append(roots, u)
		case 1:
			groups = append(groups, u)
		case 2:
			children = append(children, u)
		default:
			curated = append(curated, u)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Which pair units fall in the scope of each row unit.
	units := map[int64]bool{}
	for _, a := range aggs {
		if a.unitID != nil {
			units[*a.unitID] = true
		}
	}
	for _, m := range members {
		units[m.unitID] = true
	}
	unitIDs := make([]int64, 0, len(units))
	for id := range units {
		unitIDs = append(unitIDs, id)
	}
	scopeIDs := []int64{}
	for _, c := range append(append([]unitRef{}, children...), curated...) {
		scopeIDs = append(scopeIDs, c.id)
	}
	inScope := map[int64]map[int64]bool{}
	if len(unitIDs) > 0 && len(scopeIDs) > 0 {
		rows, err = s.pool.Query(ctx, `
			select s.id, u.id from unnest($1::bigint[]) s(id) cross join unnest($2::bigint[]) u(id)
			 where edo_unit_in_scope(u.id, s.id)`, scopeIDs, unitIDs)
		if err != nil {
			return nil, err
		}
		var sid, uid int64
		_, err = pgx.ForEachRow(rows, []any{&sid, &uid}, func() error {
			if inScope[sid] == nil {
				inScope[sid] = map[int64]bool{}
			}
			inScope[sid][uid] = true
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	// The Rais's own block: listed only when its people have pairs, never for its members
	// alone, since the Rais gets no tasks.
	rais := map[int64]bool{}
	rows, err = s.pool.Query(ctx, `select distinct edo_employee_unit(e.id) from employee e
		 where e.status = 'ACTIVE' and edo_employee_unit(e.id) is not null and `+raisCond)
	if err != nil {
		return nil, err
	}
	var rid int64
	if _, err = pgx.ForEachRow(rows, []any{&rid}, func() error { rais[rid] = true; return nil }); err != nil {
		return nil, err
	}

	// Units listed even when empty: those the reader may see, when no filter picks people.
	shown := map[int64]bool{}
	if f.ExecutorID == 0 && f.UnitID == 0 && !f.Mine {
		ids := []int64{}
		for _, g := range append(append(append([]unitRef{}, groups...), children...), curated...) {
			ids = append(ids, g.id)
		}
		args := []any{ids}
		rows, err = s.pool.Query(ctx, `select u.id from unnest($1::bigint[]) u(id) where `+access.UnitInView(p, "u.id", &args), args...)
		if err != nil {
			return nil, err
		}
		var id int64
		if _, err = pgx.ForEachRow(rows, []any{&id}, func() error { shown[id] = !rais[id]; return nil }); err != nil {
			return nil, err
		}
	}

	// Heads of the groups: an active employee working in the unit with a valid HEAD role.
	groupIDs := []int64{}
	for _, g := range append(append([]unitRef{}, groups...), roots...) {
		groupIDs = append(groupIDs, g.id)
	}
	heads := map[int64]string{}
	rows, err = s.pool.Query(ctx, `
		select distinct on (u.id) u.id, e.full_name
		  from unnest($1::bigint[]) u(id)
		  join employee e on e.status = 'ACTIVE' and edo_employee_unit(e.id) = u.id
		  join role_assignment ra on ra.employee_id = e.id and ra.role = 'HEAD'
		       and (ra.valid_from is null or ra.valid_from <= edo_today())
		       and (ra.valid_to is null or ra.valid_to >= edo_today())
		 order by u.id, (ra.scope_unit_id = u.id) desc nulls last, e.full_name, e.id`, groupIDs)
	if err != nil {
		return nil, err
	}
	var hid int64
	var hname string
	if _, err = pgx.ForEachRow(rows, []any{&hid, &hname}, func() error { heads[hid] = hname; return nil }); err != nil {
		return nil, err
	}

	row := func(kind string, ref unitRef, match func(unit int64) bool) *OverviewRow {
		r := &OverviewRow{Kind: kind, UnitID: ref.id, External: ref.external, Cells: newCells(), People: []Person{}}
		if kind != "direct" {
			r.Label = ref.label
		}
		per := map[int64]*Person{}
		person := func(id int64, name string) *Person {
			if per[id] == nil {
				per[id] = &Person{ID: id, FullName: name, Cells: newCells()}
			}
			return per[id]
		}
		for _, a := range aggs {
			if a.unitID == nil || !match(*a.unitID) {
				continue
			}
			r.Cells.add(a)
			person(a.employeeID, a.fullName).Cells.add(a)
		}
		for _, m := range members {
			if match(m.unitID) && !(kind == "direct" && rais[ref.id]) {
				person(m.id, m.name)
			}
		}
		if r.Cells.Total == 0 && len(per) == 0 && (kind == "direct" || !shown[ref.id]) {
			return nil
		}
		for _, v := range per {
			r.People = append(r.People, *v)
		}
		sort.Slice(r.People, func(i, j int) bool {
			a, b := r.People[i], r.People[j]
			if a.Cells.Total != b.Cells.Total {
				return a.Cells.Total > b.Cells.Total
			}
			if a.FullName != b.FullName {
				return a.FullName < b.FullName
			}
			return a.ID < b.ID
		})
		return r
	}
	direct := func(g unitRef) *OverviewRow {
		return row("direct", g, func(unit int64) bool { return unit == g.id })
	}
	scoped := func(c unitRef) *OverviewRow {
		return row("unit", c, func(unit int64) bool { return inScope[c.id][unit] })
	}

	out := []OverviewGroup{}
	emit := func(g unitRef, rs []*OverviewRow) {
		grp := OverviewGroup{UnitID: g.id, Label: g.label, Cells: newCells(), Rows: []OverviewRow{}}
		if h, ok := heads[g.id]; ok {
			grp.HeadName = &h
		}
		for _, r := range rs {
			if r != nil {
				grp.Rows = append(grp.Rows, *r)
				grp.Cells.merge(r.Cells)
			}
		}
		// A block with no rows (the Rais's, with no bo'lims and nobody getting tasks) is left out.
		if len(grp.Rows) > 0 {
			out = append(out, grp)
		}
	}
	for _, g := range groups {
		rs := []*OverviewRow{direct(g)}
		for _, c := range children {
			if c.parent == g.id {
				rs = append(rs, scoped(c))
			}
		}
		for _, c := range curated {
			if c.parent == g.id {
				rs = append(rs, scoped(c))
			}
		}
		emit(g, rs)
	}
	for _, r := range roots {
		emit(r, []*OverviewRow{direct(r)})
	}
	return out, nil
}

// overviewExecutors is one row per executor, most pairs first, paged. Every member is a
// row, with zero cells when they have no pairs.
func (s *Service) overviewExecutors(ctx context.Context, lang string, aggs []pairAgg, members []member, page, size int) (*OverviewExecutors, error) {
	by := map[int64]*OverviewExecutor{}
	for _, m := range members {
		by[m.id] = &OverviewExecutor{EmployeeID: m.id, FullName: m.name, Cells: newCells()}
	}
	for _, a := range aggs {
		x := by[a.employeeID]
		if x == nil {
			x = &OverviewExecutor{EmployeeID: a.employeeID, FullName: a.fullName, Cells: newCells()}
			by[a.employeeID] = x
		}
		x.Cells.add(a)
	}
	all := make([]*OverviewExecutor, 0, len(by))
	for _, x := range by {
		all = append(all, x)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Cells.Total != all[j].Cells.Total {
			return all[i].Cells.Total > all[j].Cells.Total
		}
		if all[i].FullName != all[j].FullName {
			return all[i].FullName < all[j].FullName
		}
		return all[i].EmployeeID < all[j].EmployeeID
	})
	out := &OverviewExecutors{Items: []OverviewExecutor{}, Total: int64(len(all))}
	from := page * size
	if from >= len(all) {
		return out, nil
	}
	pageRows := all[from:min(from+size, len(all))]
	ids := make([]int64, len(pageRows))
	for i, x := range pageRows {
		ids[i] = x.EmployeeID
	}
	rows, err := s.pool.Query(ctx, `
		select e.id, `+label("u")+`,
		       coalesce(u.organization_id <> (select id from organization where parent_id is null), false)
		  from employee e left join org_unit u on u.id = edo_employee_unit(e.id)
		 where e.id = any($2::bigint[])`, lang, ids)
	if err != nil {
		return nil, err
	}
	var id int64
	var unitName *string
	var external bool
	_, err = pgx.ForEachRow(rows, []any{&id, &unitName, &external}, func() error {
		by[id].UnitName, by[id].External = unitName, external
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, x := range pageRows {
		out.Items = append(out.Items, *x)
	}
	return out, nil
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes mounts /dashboard. Everyone signed in may look; each sees only their own visibility.
func (h *Handler) Routes(r chi.Router) {
	r.Route("/dashboard", func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Get("/summary", func(w http.ResponseWriter, r *http.Request) {
			out, err := h.svc.Summary(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r))
			httpx.Write(w, r, out, err)
		})
		r.Get("/overdue-by-form", func(w http.ResponseWriter, r *http.Request) {
			out, err := h.svc.OverdueByForm(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r), i18n.LangFrom(r.Context()))
			httpx.Write(w, r, out, err)
		})
		r.Get("/by-executor", func(w http.ResponseWriter, r *http.Request) {
			_, size := httpx.Page(r)
			if r.URL.Query().Get("size") == "" {
				size = 10
			}
			out, err := h.svc.ByExecutor(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r), i18n.LangFrom(r.Context()), size)
			httpx.Write(w, r, out, err)
		})
		r.Get("/overview", func(w http.ResponseWriter, r *http.Request) {
			view := r.URL.Query().Get("view")
			page, size := httpx.Page(r)
			if r.URL.Query().Get("size") == "" {
				size = 10
			}
			out, err := h.svc.Overview(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r), i18n.LangFrom(r.Context()), view, page, size)
			httpx.Write(w, r, out, err)
		})
		r.Get("/by-unit", func(w http.ResponseWriter, r *http.Request) {
			out, err := h.svc.ByUnit(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r), i18n.LangFrom(r.Context()), httpx.QueryID(r, "parentId"))
			httpx.Write(w, r, out, err)
		})
	})
}
