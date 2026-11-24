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
	                  coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id)) as unit_id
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

// ByUnit opens one level of the structure: the main organisation's top unit when parent
// is 0, otherwise the sub-units of parent and the people who work directly in it. A
// subordinate organisation appears under the unit that curates it, and its tasks count
// there too (BR-078, BR-089) — the same rule as the list's unit filter. Units with no
// tasks are left out.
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
		       exists (select 1 from org_unit k where k.parent_id = u.id)
		           or exists (select 1 from organization o where o.curator_unit_id = u.id),
		       `+countCols+`
		  from org_unit u
		  join p t on edo_unit_in_scope(t.unit_id, u.id)
		 where (`+ph+` = 0 and u.parent_id is null
		           and u.organization_id in (select id from organization where parent_id is null))
		    or u.parent_id = `+ph+`
		    or (u.parent_id is null and u.organization_id in (select id from organization where curator_unit_id = `+ph+`))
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
		r.Get("/by-unit", func(w http.ResponseWriter, r *http.Request) {
			out, err := h.svc.ByUnit(r.Context(), auth.PrincipalFrom(r.Context()), task.FilterFromQuery(r), i18n.LangFrom(r.Context()), httpx.QueryID(r, "parentId"))
			httpx.Write(w, r, out, err)
		})
	})
}
