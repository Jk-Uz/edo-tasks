package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/access"
	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/customfield"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
)

// Ref is a reference value as shown on a task.
type Ref struct {
	ID    int64  `json:"id"`
	Code  string `json:"code"`
	Label string `json:"label"`
}

type Person struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Executor is one person on a task. Status is nil for a co-executor.
type Executor struct {
	ID         int64   `json:"id"`
	EmployeeID int64   `json:"employeeId"`
	FullName   string  `json:"fullName"`
	UnitName   *string `json:"unitName"`
	Role       string  `json:"role"`
	Status     *string `json:"status"`
	Removed    bool    `json:"removed"`
	// StopRequested: their result asks to take the recurring task off control for good,
	// and the giver has not answered yet.
	StopRequested bool `json:"stopRequested"`
	// Actions the reader may take on this executor: release, return, replace, makeMain,
	// seriesDecision; with full access also submitResult and addEntry (on their behalf).
	Actions []string `json:"actions"`
}

// Mine is the reader's own place on the task, when they are an executor.
type Mine struct {
	ExecutorID int64   `json:"executorId"`
	Role       string  `json:"role"`
	Status     *string `json:"status"`
}

// Card is a task in full. Status, DaysLeft and DeadlineGroup are computed on read.
type Card struct {
	ID            int64          `json:"id"`
	Number        string         `json:"number"`
	DocType       Ref            `json:"docType"`
	TaskType      Ref            `json:"taskType"`
	Form          Ref            `json:"form"`
	Text          string         `json:"text"`
	BasisDocNo    *string        `json:"basisDocNo"`
	BasisDocDate  *string        `json:"basisDocDate"`
	Custom        map[string]any `json:"custom"`
	Giver         Person         `json:"giver"`
	Distribution  string         `json:"distribution"`
	Recurrence    string         `json:"recurrence"`
	Priority      *string        `json:"priority"` // HIGH | MEDIUM | LOW, or null
	DueDate       *string        `json:"dueDate"`
	Status        string         `json:"status"`        // IN_PROGRESS | OVERDUE | DONE
	DaysLeft      *int           `json:"daysLeft"`      // negative when overdue; null without a deadline
	DeadlineGroup *string        `json:"deadlineGroup"` // NEAR (1–3 days) | TODAY | OVERDUE
	CompletedAt   *time.Time     `json:"completedAt"`
	CompletedLate bool           `json:"completedLate"`
	NeedsReassign bool           `json:"needsReassign"`
	// ClosedByMain: 1-tur, the main executor has sent the result; co-executor entries are read-only.
	ClosedByMain bool   `json:"closedByMain"`
	SeriesID     *int64 `json:"seriesId"`
	// Series: the recurring task's rule, for instances of a periodic task; null otherwise.
	Series    *CardSeries `json:"series"`
	SentAt    time.Time   `json:"sentAt"`
	Version   int         `json:"version"`
	Executors []Executor  `json:"executors"`
	My        *Mine       `json:"my"`
	// CanManage: the reader may act on this task as a task giver.
	CanManage bool `json:"canManage"`
	// FullAccess: the reader has all four roles and may also act for any executor: send
	// their result or a note (executorId in the body) and take back anyone's comment.
	FullAccess bool `json:"fullAccess"`
	// Actions the reader may take on the task now: submitResult, addEntry, changeDueDate,
	// changeNumber, addExecutor, reopen.
	Actions []string `json:"actions"`
	// Files: the task's own (basis) files.
	Files []FileRef `json:"files"`
}

// CardSeries is the rule a recurring task's instances follow.
type CardSeries struct {
	ID           int64   `json:"id"`
	Seq          int     `json:"seq"`          // this instance's place in the series, from 1
	Status       string  `json:"status"`       // ACTIVE | STOPPED
	IntervalDays *int    `json:"intervalDays"` // EVERY_N_DAYS
	Weekday      *int    `json:"weekday"`      // WEEKLY, 1 = Monday
	MonthDay     *int    `json:"monthDay"`     // MONTHLY
	StartDate    string  `json:"startDate"`
	EndDate      *string `json:"endDate"`
}

// label picks a translated name in SQL; $1 is always the language.
const label = `coalesce(nullif(%[1]s.name ->> $1, ''), %[1]s.name ->> 'uz')`

func lbl(alias string) string { return fmt.Sprintf(label, alias) }

// Card returns one task. A task that exists but is outside the reader's visibility is
// refused with MSG-12 and the attempt is written to the audit log (BR-060).
func (s *Service) Card(ctx context.Context, p *auth.Principal, id int64, lang string) (*Card, error) {
	args := []any{lang, id}
	visible := access.TaskCondition(p, "t", &args)
	c := &Card{}
	var text, custom *string // sealed
	var allowed bool
	var sr struct {
		seq                         *int
		status, start, end          *string
		interval, weekday, monthDay *int
	}
	err := s.pool.QueryRow(ctx, `
		select t.id, t.number,
		       d.id, d.code, `+lbl("d")+`, y.id, y.code, `+lbl("y")+`, f.id, f.code, `+lbl("f")+`,
		       t.text, t.basis_doc_no, to_char(t.basis_doc_date, 'YYYY-MM-DD'), t.custom,
		       g.id, g.full_name, t.distribution, t.recurrence, to_char(t.due_date, 'YYYY-MM-DD'),
		       t.status, t.days_left, t.deadline_group, t.completed_at, t.completed_late, t.needs_reassign,
		       t.closed_by_main_at is not null, t.series_id, t.sent_at, t.version, `+visible+`, t.priority,
		       t.series_seq, s.status, s.interval_days, s.weekday, s.month_day,
		       to_char(s.start_date, 'YYYY-MM-DD'), to_char(s.end_date, 'YYYY-MM-DD')
		  from task_v t
		  left join task_series s on s.id = t.series_id
		  join reference_item d on d.id = t.doc_type_id
		  join reference_item y on y.id = t.task_type_id
		  join reference_item f on f.id = t.form_id
		  join employee g on g.id = t.giver_id
		 where t.id = $2`, args...).Scan(
		&c.ID, &c.Number,
		&c.DocType.ID, &c.DocType.Code, &c.DocType.Label, &c.TaskType.ID, &c.TaskType.Code, &c.TaskType.Label,
		&c.Form.ID, &c.Form.Code, &c.Form.Label,
		&text, &c.BasisDocNo, &c.BasisDocDate, &custom,
		&c.Giver.ID, &c.Giver.Name, &c.Distribution, &c.Recurrence, &c.DueDate,
		&c.Status, &c.DaysLeft, &c.DeadlineGroup, &c.CompletedAt, &c.CompletedLate, &c.NeedsReassign,
		&c.ClosedByMain, &c.SeriesID, &c.SentAt, &c.Version, &allowed, &c.Priority,
		&sr.seq, &sr.status, &sr.interval, &sr.weekday, &sr.monthDay, &sr.start, &sr.end)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, err
	}
	if !allowed {
		s.audit.Write(ctx, history.Entry{ActorID: &p.EmployeeID, Action: history.ActionAccessDenied,
			ObjectType: "task", ObjectID: fmt.Sprint(id)})
		return nil, forbidden()
	}
	if c.SeriesID != nil && sr.status != nil {
		c.Series = &CardSeries{ID: *c.SeriesID, Status: *sr.status, IntervalDays: sr.interval,
			Weekday: sr.weekday, MonthDay: sr.monthDay, EndDate: sr.end}
		if sr.seq != nil {
			c.Series.Seq = *sr.seq
		}
		if sr.start != nil {
			c.Series.StartDate = *sr.start
		}
	}
	if text != nil {
		if c.Text, err = s.v.Open(crypt.TaskText, *text); err != nil {
			return nil, err
		}
	}
	if c.BasisDocNo, err = s.v.OpenPtr(crypt.TaskBasisDocNo, c.BasisDocNo); err != nil {
		return nil, err
	}
	if c.Custom, err = customfield.Open(s.v, crypt.TaskCustom, custom); err != nil {
		return nil, err
	}

	// The list of executors is visible to everyone who sees the task (BR-055).
	rows, err := s.pool.Query(ctx, `
		select x.id, x.employee_id, e.full_name,
		       (select coalesce(nullif(u.name ->> $1, ''), u.name ->> 'uz') from org_unit u
		         where u.id = coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id))),
		       x.role, x.status, x.removed_at is not null, `+sprintf(pendingStopSQL, "x.id")+`
		  from task_executor x join employee e on e.id = x.employee_id
		 where x.task_id = $2
		 order by x.removed_at is not null, case x.role when 'MAIN' then 0 when 'EQUAL' then 1 else 2 end, x.id`, lang, id)
	if err != nil {
		return nil, err
	}
	c.Executors, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x Executor, err error) {
		err = r.Scan(&x.ID, &x.EmployeeID, &x.FullName, &x.UnitName, &x.Role, &x.Status, &x.Removed, &x.StopRequested)
		return
	})
	if err != nil {
		return nil, err
	}
	for _, x := range c.Executors {
		if x.EmployeeID == p.EmployeeID && !x.Removed {
			c.My = &Mine{ExecutorID: x.ID, Role: x.Role, Status: x.Status}
		}
	}
	c.CanManage = access.CanManage(p)
	c.FullAccess = p.FullAccess()
	c.allowed()
	if c.Files, err = s.taskFiles(ctx, id); err != nil {
		return nil, err
	}
	return c, nil
}

// Item is a task in a list.
type Item struct {
	ID            int64   `json:"id"`
	Number        string  `json:"number"`
	DocType       string  `json:"docType"`
	TaskType      string  `json:"taskType"`
	Form          string  `json:"form"`
	Summary       string  `json:"summary"` // first 200 characters of the text
	Giver         string  `json:"giver"`
	Executors     string  `json:"executors"` // names, main executor first
	DueDate       *string `json:"dueDate"`
	Status        string  `json:"status"`
	DaysLeft      *int    `json:"daysLeft"`
	DeadlineGroup *string `json:"deadlineGroup"`
	CompletedLate bool    `json:"completedLate"`
	NeedsReassign bool    `json:"needsReassign"`
	Recurrence    string  `json:"recurrence"`
	Priority      *string `json:"priority"` // HIGH | MEDIUM | LOW, or null
	MyRole        *string `json:"myRole"`   // the reader's role on the task, if an executor
	// AwaitingReview: how many executors have sent a result the giver has not yet released
	// or returned (FR-023); shown to those who manage the task.
	AwaitingReview int `json:"awaitingReview"`
	// Custom holds the values of the active fields marked "show in list", by field code.
	Custom map[string]any `json:"custom"`
}

// Filter narrows the task list; every field is optional.
type Filter struct {
	Status        string // IN_PROGRESS | OVERDUE | DONE
	DeadlineGroup string // NEAR | TODAY | OVERDUE | REST (in progress, none of these)
	DocTypeID     int64
	TaskTypeID    int64
	FormID        int64
	Priority      string // HIGH | MEDIUM | LOW, or NONE for tasks without one
	UnitID        int64  // tasks with an executor in this unit or below it
	ExecutorID    int64
	GiverID       int64
	DueFrom       string
	DueTo         string
	SentFrom      string // period: sent on or after this date
	SentTo        string // ... and on or before this one
	// Responsible: the executor and unit filters count main and equal executors only.
	Responsible    bool
	Query          string // part of the number or the text
	NeedsReassign  bool
	AwaitingReview bool              // only tasks with a result waiting for the giver (FR-023)
	Mine           bool              // only tasks where the reader is an executor
	Custom         map[string]string // custom field code → value (filterable fields only)
	Sort           string            // dueDate (default), -dueDate, sentAt, -sentAt, number
}

var sorts = map[string]string{
	"":         "t.due_date asc nulls last, t.id desc",
	"dueDate":  "t.due_date asc nulls last, t.id desc",
	"-dueDate": "t.due_date desc nulls last, t.id desc",
	"sentAt":   "t.sent_at asc, t.id asc",
	"-sentAt":  "t.sent_at desc, t.id desc",
	"number":   "t.number asc",
}

// List returns the tasks the reader may see that match f, one page at a time.
func (s *Service) List(ctx context.Context, p *auth.Principal, f Filter, lang string, page, size int) ([]*Item, int64, error) {
	order, ok := sorts[f.Sort]
	if !ok {
		return nil, 0, httpx.Invalid("sort must be dueDate, -dueDate, sentAt, -sentAt or number")
	}
	args := []any{lang}
	cond, err := s.Where(ctx, p, f, &args)
	if err != nil {
		return nil, 0, err
	}
	add := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	var total int64
	// $1 (language) is not used by the count; the cast keeps its type known.
	if err := s.pool.QueryRow(ctx, `select count(*) from task_v t where $1::text is not null and `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	me := add(p.EmployeeID)
	manages := map[bool]string{true: "true", false: "false"}[access.CanManage(p)]
	rows, err := s.pool.Query(ctx, `
		select t.id, t.number, `+lbl("d")+`, `+lbl("y")+`, `+lbl("f")+`, t.text, g.full_name,
		       coalesce((select string_agg(e.full_name, ', ' order by case x.role when 'MAIN' then 0 when 'EQUAL' then 1 else 2 end, x.id)
		                   from task_executor x join employee e on e.id = x.employee_id
		                  where x.task_id = t.id and x.removed_at is null), ''),
		       to_char(t.due_date, 'YYYY-MM-DD'), t.status, t.days_left, t.deadline_group, t.completed_late,
		       t.needs_reassign, t.recurrence, t.priority,
		       (select x.role from task_executor x where x.task_id = t.id and x.removed_at is null and x.employee_id = `+me+`),
		       case when `+manages+` then (select count(*) from task_executor x
		                 where x.task_id = t.id and x.removed_at is null and x.status = 'RESULT_SUBMITTED') else 0 end,
		       t.custom
		  from task_v t
		  join reference_item d on d.id = t.doc_type_id
		  join reference_item y on y.id = t.task_type_id
		  join reference_item f on f.id = t.form_id
		  join employee g on g.id = t.giver_id
		 where `+cond+`
		 order by `+order+` limit `+add(size)+` offset `+add(page*size), args...)
	if err != nil {
		return nil, 0, err
	}
	type sealed struct{ text, custom *string }
	var raw []sealed
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Item, error) {
		it := &Item{}
		var x sealed
		err := r.Scan(&it.ID, &it.Number, &it.DocType, &it.TaskType, &it.Form, &x.text, &it.Giver, &it.Executors,
			&it.DueDate, &it.Status, &it.DaysLeft, &it.DeadlineGroup, &it.CompletedLate, &it.NeedsReassign, &it.Recurrence, &it.Priority, &it.MyRole, &it.AwaitingReview, &x.custom)
		raw = append(raw, x)
		return it, err
	})
	if err != nil {
		return nil, 0, err
	}
	// The page's texts and custom values are opened here: the summary and the fields shown
	// in the list (at most one page of rows).
	shown, err := s.listFields(ctx)
	if err != nil {
		return nil, 0, err
	}
	for i, it := range list {
		if raw[i].text != nil {
			if it.Summary, err = summary(s.v, crypt.TaskText, *raw[i].text); err != nil {
				return nil, 0, err
			}
		}
		it.Custom = map[string]any{}
		if len(shown) > 0 {
			values, err := customfield.Open(s.v, crypt.TaskCustom, raw[i].custom)
			if err != nil {
				return nil, 0, err
			}
			for code, v := range values {
				if shown[code] {
					it.Custom[code] = v
				}
			}
		}
	}
	return list, total, nil
}

// listFields are the codes of the active fields shown in the list.
func (s *Service) listFields(ctx context.Context) (map[string]bool, error) {
	defs, err := s.fields.List(ctx, false)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, d := range defs {
		if d.ShowInList {
			out[d.Code] = true
		}
	}
	return out, nil
}

// Where returns the SQL condition, on task_v aliased t, for the tasks p may see that match
// f; its parameters are appended to args. The list, the dashboard and the reports all use
// it, so a number on the dashboard is the number of rows the list shows for it.
func (s *Service) Where(ctx context.Context, p *auth.Principal, f Filter, args *[]any) (string, error) {
	add := func(v any) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d", len(*args))
	}
	where := []string{access.TaskCondition(p, "t", args)}
	// With Responsible, executor and unit filters look at main and equal executors only:
	// co-executors take no part in execution figures (BR-027).
	role := ""
	if f.Responsible {
		role = " and fx.role <> 'CO'"
	}

	if f.Status != "" {
		if f.Status != "IN_PROGRESS" && f.Status != "OVERDUE" && f.Status != "DONE" {
			return "", httpx.Invalid("status must be IN_PROGRESS, OVERDUE or DONE")
		}
		where = append(where, "t.status = "+add(f.Status))
	}
	switch p := strings.ToUpper(f.Priority); p {
	case "":
	case PriorityHigh, PriorityMedium, PriorityLow:
		where = append(where, "t.priority = "+add(p))
	case "NONE":
		where = append(where, "t.priority is null")
	default:
		return "", httpx.Invalid("priority must be HIGH, MEDIUM, LOW or NONE")
	}
	switch f.DeadlineGroup {
	case "":
	case "NEAR", "TODAY", "OVERDUE":
		where = append(where, "t.deadline_group = "+add(f.DeadlineGroup))
	case "REST":
		// In progress with more than three days left or no deadline: the dashboard's
		// «in progress (the rest)» card, which together with NEAR and TODAY makes all in progress.
		where = append(where, "t.status = 'IN_PROGRESS' and t.deadline_group is null")
	default:
		return "", httpx.Invalid("deadlineGroup must be NEAR, TODAY, OVERDUE or REST")
	}
	for col, v := range map[string]int64{"t.doc_type_id": f.DocTypeID, "t.task_type_id": f.TaskTypeID, "t.form_id": f.FormID, "t.giver_id": f.GiverID} {
		if v != 0 {
			where = append(where, col+" = "+add(v))
		}
	}
	if f.UnitID != 0 {
		where = append(where, `exists (select 1 from task_executor fx where fx.task_id = t.id and fx.removed_at is null`+role+`
			and edo_unit_in_scope(coalesce(fx.unit_id_at_close, edo_employee_unit(fx.employee_id)), `+add(f.UnitID)+`))`)
	}
	if f.ExecutorID != 0 {
		where = append(where, `exists (select 1 from task_executor fx where fx.task_id = t.id and fx.removed_at is null`+role+` and fx.employee_id = `+add(f.ExecutorID)+`)`)
	}
	if f.Mine {
		where = append(where, `exists (select 1 from task_executor fx where fx.task_id = t.id and fx.removed_at is null and fx.employee_id = `+add(p.EmployeeID)+`)`)
	}
	for _, d := range []struct{ field, value, sql string }{
		{"from", f.DueFrom, "t.due_date >= %s::date"},
		{"to", f.DueTo, "t.due_date <= %s::date"},
		// The period of a dashboard or report: when the task was sent, in the installation's time zone.
		{"sentFrom", f.SentFrom, "t.sent_at >= %s::date::timestamp at time zone (select coalesce((select value #>> '{}' from system_setting where key = 'app.timezone'), 'Asia/Tashkent'))"},
		{"sentTo", f.SentTo, "t.sent_at < (%s::date + 1)::timestamp at time zone (select coalesce((select value #>> '{}' from system_setting where key = 'app.timezone'), 'Asia/Tashkent'))"},
	} {
		if d.value == "" {
			continue
		}
		if _, err := time.Parse(dateStyle, d.value); err != nil {
			return "", httpx.Invalid("%s must be a date like 2026-12-31", d.field)
		}
		where = append(where, fmt.Sprintf(d.sql, add(d.value)))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		// The number is plain and found by any part of it (D16). The text and the basis
		// document number are sealed: they are found by whole words and word beginnings,
		// every word of the query (D17), through their keyed hashes in search_words.
		pattern := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) // a literal, not a pattern
		// pg_c_utf8: case-insensitive for every alphabet, whatever the database's locale.
		cond := `t.number collate "pg_c_utf8" ilike '%' || ` + add(pattern) + ` || '%'`
		if tokens := s.v.Query(q); len(tokens) > 0 {
			cond += ` or t.search_words @> ` + add(tokens) + `::bigint[]`
		}
		where = append(where, "("+cond+")")
	}
	if f.NeedsReassign {
		where = append(where, "t.needs_reassign")
	}
	if f.AwaitingReview {
		where = append(where, `t.completed_at is null and exists (select 1 from task_executor fx
			where fx.task_id = t.id and fx.removed_at is null and fx.status = 'RESULT_SUBMITTED')`)
	}
	if len(f.Custom) > 0 {
		defs, err := s.fields.List(ctx, true)
		if err != nil {
			return "", err
		}
		for code, v := range f.Custom {
			var typ string
			for _, d := range defs {
				if d.Code == code && d.Filterable {
					typ = d.Type
				}
			}
			if typ == "" {
				return "", httpx.Invalid("cf.%s: not a filterable field", code)
			}
			// Equality through the keyed hash of the value (D20); a multi-select matches
			// when it holds the option.
			where = append(where, "t.custom_index @> "+add([]int64{s.v.Value(code, v)})+"::bigint[]")
		}
	}
	return "(" + strings.Join(where, "\n and ") + ")", nil
}

// HistoryLine is one recorded action on a task.
type HistoryLine struct {
	At       time.Time       `json:"at"`
	Action   string          `json:"action"`
	Actor    *string         `json:"actor"` // null = the system
	Executor *string         `json:"executor"`
	Old      json.RawMessage `json:"old,omitempty"`
	New      json.RawMessage `json:"new,omitempty"`
	Comment  *string         `json:"comment"`
}

// History returns a task's history, oldest first, to anyone who may see the task.
func (s *Service) History(ctx context.Context, p *auth.Principal, id int64) ([]HistoryLine, error) {
	if _, err := s.Card(ctx, p, id, "uz"); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `
		select h.at, h.action, a.full_name, xe.full_name, h.old_value, h.new_value, h.comment
		  from task_history h
		  left join employee a on a.id = h.actor_id
		  left join task_executor x on x.id = h.executor_id
		  left join employee xe on xe.id = x.employee_id
		 where h.task_id = $1 order by h.id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (h HistoryLine, err error) {
		var oldV, newV []byte
		if err = r.Scan(&h.At, &h.Action, &h.Actor, &h.Executor, &oldV, &newV, &h.Comment); err != nil {
			return
		}
		if h.Old, err = s.v.OpenFields(crypt.HistoryValue, oldV); err != nil {
			return
		}
		if h.New, err = s.v.OpenFields(crypt.HistoryValue, newV); err != nil {
			return
		}
		h.Comment, err = s.v.OpenPtr(crypt.HistoryComment, h.Comment)
		return
	})
}
