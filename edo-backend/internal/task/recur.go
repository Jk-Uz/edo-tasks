package task

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/access"
	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/customfield"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/numbering"
)

// History actions and notifications of recurring tasks.
const (
	ActSeriesStopped  = "SERIES_STOPPED"
	ActStopRejected   = "SERIES_STOP_REJECTED"
	NtfNextInstance   = "NTF-02"
	NtfSeriesDecision = "NTF-16"

	EntrySeriesDecision = "SERIES_DECISION"

	SeriesActive  = "ACTIVE"
	SeriesStopped = "STOPPED"
)

// NextDue is the deadline of the instance after one that was due on prev (BR-046, BR-047,
// BR-050): N days later, a week later, or the chosen day of the next month — the month's
// last day when it is shorter. A deadline that would already be in the past moves forward
// by whole periods to the first one not before today (BR-051).
func NextDue(prev time.Time, recurrence string, intervalDays, monthDay int, today time.Time) time.Time {
	step := func(d time.Time) time.Time {
		switch recurrence {
		case RecWeekly:
			return d.AddDate(0, 0, 7)
		case RecMonthly:
			first := time.Date(d.Year(), d.Month()+1, 1, 0, 0, 0, 0, d.Location())
			return first.AddDate(0, 0, min(monthDay, lastDayOf(first))-1)
		case RecDaily:
			return d.AddDate(0, 0, 1)
		default: // RecEveryN
			return d.AddDate(0, 0, max(intervalDays, 1))
		}
	}
	next := step(prev)
	for next.Before(today) {
		next = step(next)
	}
	return next
}

// createNext makes the next instance of a recurring task when the latest one is completed
// (BR-049, BR-051). It runs inside the transaction that completed the task, so there is
// never a completed instance without its successor, nor two successors.
func createNext(ctx context.Context, tx pgx.Tx, t *state) error {
	if t.seriesID == nil || t.due == nil {
		return nil
	}
	var (
		status, distribution, recurrence string
		giverID, docType, taskType, form int64
		sealedText, priority             *string
		sealedCustom                     *string
		interval, monthDay               *int
		end                              *time.Time
		lastSeq                          int
	)
	err := tx.QueryRow(ctx,
		`select status, giver_id, doc_type_id, task_type_id, form_id, text, custom, distribution, recurrence,
		        interval_days, month_day, end_date, priority,
		        (select coalesce(max(series_seq), 0) from task where series_id = $1)
		   from task_series where id = $1 for update`, *t.seriesID).
		Scan(&status, &giverID, &docType, &taskType, &form, &sealedText, &sealedCustom, &distribution, &recurrence,
			&interval, &monthDay, &end, &priority, &lastSeq)
	if err != nil {
		return err
	}
	// Only the latest instance continues the series: an older one that was reopened and
	// completed again already has its successor.
	if status != SeriesActive || t.seriesSeq == nil || *t.seriesSeq != lastSeq {
		return nil
	}
	n, md := 1, 1
	if interval != nil {
		n = *interval
	}
	if monthDay != nil {
		md = *monthDay
	}
	due := NextDue(*t.due, recurrence, n, md, t.today)
	if end != nil && due.After(*end) {
		_, err := tx.Exec(ctx, `update task_series set status = $2, stopped_at = now() where id = $1`, *t.seriesID, SeriesStopped)
		return err
	}

	// The template's values are sealed for the series; the instance gets its own seals.
	var text string
	if sealedText != nil {
		if text, err = t.v.Open(crypt.SeriesText, *sealedText); err != nil {
			return err
		}
	}
	custom, err := customfield.Open(t.v, crypt.SeriesCustom, sealedCustom)
	if err != nil {
		return err
	}
	taskCustom, err := t.v.SealJSON(crypt.TaskCustom, custom)
	if err != nil {
		return err
	}
	filterable, err := customfield.FilterableCodes(ctx, tx)
	if err != nil {
		return err
	}

	tpl, code, err := numbering.ForDocType(ctx, tx, docType)
	if err != nil {
		return err
	}
	number, err := tpl.Issue(ctx, tx, code, t.today)
	if err != nil {
		return err
	}
	var id int64
	if err := tx.QueryRow(ctx,
		`insert into task (number, doc_type_id, task_type_id, form_id, text, custom, giver_id, distribution,
		                   recurrence, due_date, series_id, series_seq, priority, search_words, custom_index,
		                   needs_reassign)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
		         exists (select 1 from task_series_executor x join employee e on e.id = x.employee_id
		                  where x.series_id = $11
		                    and (e.status <> 'ACTIVE'
		                         or not exists (select 1 from role_assignment r where r.employee_id = e.id and r.role = 'EXECUTOR'
		                                          and (r.valid_from is null or r.valid_from <= edo_today())
		                                          and (r.valid_to is null or r.valid_to >= edo_today())))))
		 returning id`,
		number, docType, taskType, form, t.v.Seal(crypt.TaskText, text), taskCustom, giverID, distribution, recurrence, due,
		*t.seriesID, lastSeq+1, priority, t.v.Words(text), customfield.Index(t.v, filterable, custom)).Scan(&id); err != nil {
		return err
	}
	moved, err := copyFiles(ctx, tx, "series_id", *t.seriesID, "task_id", id)
	if err != nil {
		return err
	}
	if remapped := remapImages(text, moved); remapped != text {
		if _, err := tx.Exec(ctx, `update task set text = $2 where id = $1`, id, t.v.Seal(crypt.TaskText, remapped)); err != nil {
			return err
		}
	}
	// Executors come from the series, not from the finished instance: a one-off replacement
	// on one instance does not change who gets the next (BR-054).
	if _, err := tx.Exec(ctx,
		`insert into task_executor (task_id, employee_id, role, status)
		 select $1, employee_id, role, case when role = 'CO' then null else 'IN_PROGRESS' end
		   from task_series_executor where series_id = $2`, id, *t.seriesID); err != nil {
		return err
	}
	next := &state{id: id, number: number, giverID: giverID, v: t.v}
	if err := addHistory(ctx, tx, t.v, id, nil, ActSent, nil, nil,
		map[string]any{"number": number, "dueDate": due.Format(dateStyle), "seriesId": *t.seriesID, "after": t.number}, ""); err != nil {
		return err
	}
	rows, err := tx.Query(ctx,
		`select $2::bigint union select employee_id from task_executor where task_id = $1`, id, giverID)
	if err != nil {
		return err
	}
	recipients, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, r := range recipients {
		if err := notify(ctx, tx, r, NtfNextInstance, next, map[string]any{"dueDate": due.Format(dateStyle)}); err != nil {
			return err
		}
	}
	return nil
}

// pendingStop reports whether the executor's latest result asks to take the series off
// control for good and the giver has not decided yet (BR-052, BR-053).
const pendingStopSQL = `coalesce((
	select r.stop_series_requested
	       and not exists (select 1 from task_entry d
	                        where d.executor_id = r.executor_id and d.kind = 'SERIES_DECISION' and d.id > r.id)
	  from task_entry r
	 where r.executor_id = %s and r.kind = 'RESULT'
	 order by r.id desc limit 1), false)`

func sprintf(format string, a ...any) string { return fmt.Sprintf(format, a...) }

func pendingStop(ctx context.Context, tx pgx.Tx, executorID int64) (bool, error) {
	var pending bool
	err := tx.QueryRow(ctx, `select `+sprintf(pendingStopSQL, "$1"), executorID).Scan(&pending)
	return pending, err
}

// SeriesDecision answers an executor's request to take a recurring task off control for
// good. Approve: the executor is released and the series ends — no further instance.
// Reject (comment required): the series goes on; the giver then releases or returns the
// result as usual.
func (s *Service) SeriesDecision(ctx context.Context, p *auth.Principal, taskID, executorID int64, approve bool, comment string) error {
	comment, err := cleanText(comment)
	if err != nil {
		return err
	}
	if !approve && comment == "" {
		return msg(i18n.MsgRejectReason) // MSG-20
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		e, err := target(ctx, tx, taskID, executorID)
		if err != nil {
			return err
		}
		pending, err := pendingStop(ctx, tx, e.id)
		if err != nil {
			return err
		}
		if !pending || !e.is(ExSubmitted) || t.seriesID == nil {
			return conflict("there is no request to decide on")
		}
		verdict := "REJECTED"
		if approve {
			verdict = "APPROVED"
		}
		if _, err := addEntry(ctx, tx, t.v, taskID, &e.id, p.EmployeeID, EntrySeriesDecision, verdict+": "+comment, false); err != nil {
			return err
		}
		recipients, err := activeExecutors(ctx, tx, taskID, false)
		if err != nil {
			return err
		}
		for _, r := range recipients {
			if err := notify(ctx, tx, r, NtfSeriesDecision, t, map[string]any{"approved": approve, "comment": comment}); err != nil {
				return err
			}
		}
		if !approve {
			return addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActStopRejected, &e.id, nil, nil, comment)
		}
		if _, err := tx.Exec(ctx,
			`update task_series set status = $2, stopped_at = now(), stopped_by = $3 where id = $1`,
			*t.seriesID, SeriesStopped, p.EmployeeID); err != nil {
			return err
		}
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActSeriesStopped, &e.id, nil, map[string]any{"by": "executor request"}, comment); err != nil {
			return err
		}
		return release(ctx, tx, t, e, &p.EmployeeID)
	})
}

// Series is a recurring task's rule and where it stands.
type Series struct {
	ID           int64      `json:"id"`
	Status       string     `json:"status"` // ACTIVE | STOPPED
	Recurrence   string     `json:"recurrence"`
	IntervalDays *int       `json:"intervalDays"`
	Weekday      *int       `json:"weekday"` // 1 = Monday
	MonthDay     *int       `json:"monthDay"`
	EndDate      *string    `json:"endDate"`
	Summary      string     `json:"summary"`
	Giver        string     `json:"giver"`
	Executors    string     `json:"executors"`
	Instances    int        `json:"instances"`
	LastTaskID   *int64     `json:"lastTaskId"`
	LastNumber   *string    `json:"lastNumber"`
	StoppedAt    *time.Time `json:"stoppedAt"`
}

var seriesSelect = `
select s.id, s.status, s.recurrence, s.interval_days, s.weekday, s.month_day, to_char(s.end_date, 'YYYY-MM-DD'),
       s.text, g.full_name,
       coalesce((select string_agg(e.full_name, ', ' order by case x.role when 'MAIN' then 0 when 'EQUAL' then 1 else 2 end, e.full_name)
                   from task_series_executor x join employee e on e.id = x.employee_id where x.series_id = s.id), ''),
       (select count(*) from task t where t.series_id = s.id),
       l.id, l.number, s.stopped_at
  from task_series s
  join employee g on g.id = s.giver_id
  left join lateral (select t.id, t.number from task t where t.series_id = s.id order by t.series_seq desc limit 1) l on true`

func scanSeries(v *crypt.Vault, row pgx.Row) (*Series, error) {
	s := &Series{}
	var text *string
	if err := row.Scan(&s.ID, &s.Status, &s.Recurrence, &s.IntervalDays, &s.Weekday, &s.MonthDay, &s.EndDate,
		&text, &s.Giver, &s.Executors, &s.Instances, &s.LastTaskID, &s.LastNumber, &s.StoppedAt); err != nil {
		return nil, err
	}
	var err error
	if text != nil {
		s.Summary, err = summary(v, crypt.SeriesText, *text)
	}
	return s, err
}

// seriesVisible is a SQL condition on the series row s: the reader gave it, or may see at
// least one of its instances. A giver limited to a unit sees and manages only the series
// that reach that unit, like the tasks themselves (BR-060).
func seriesVisible(p *auth.Principal, args *[]any) string {
	cond := access.TaskCondition(p, "st", args)
	*args = append(*args, p.EmployeeID)
	return fmt.Sprintf(`(s.giver_id = $%d or exists (select 1 from task st where st.series_id = s.id and %s))`, len(*args), cond)
}

// SeriesList returns the recurring tasks the reader may see; status "" means all.
func (s *Service) SeriesList(ctx context.Context, p *auth.Principal, status string) ([]*Series, error) {
	if status != "" && status != SeriesActive && status != SeriesStopped {
		return nil, httpx.Invalid("status must be ACTIVE or STOPPED")
	}
	args := []any{status}
	vis := seriesVisible(p, &args)
	rows, err := s.pool.Query(ctx, seriesSelect+` where ($1 = '' or s.status = $1) and `+vis+` order by s.id desc`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Series, error) { return scanSeries(s.v, r) })
}

// SeriesGet returns one series; one the reader may not see is "not found".
func (s *Service) SeriesGet(ctx context.Context, p *auth.Principal, id int64) (*Series, error) {
	args := []any{id}
	vis := seriesVisible(p, &args)
	sr, err := scanSeries(s.v, s.pool.QueryRow(ctx, seriesSelect+` where s.id = $1 and `+vis, args...))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound()
	}
	return sr, err
}

// StopSeries ends a recurring task on the giver's own decision (BR-054): the current
// instance stays as it is, and no further one is created.
func (s *Service) StopSeries(ctx context.Context, p *auth.Principal, id int64, why string) (*Series, error) {
	why, err := reason(why)
	if err != nil {
		return nil, err
	}
	if _, err := s.SeriesGet(ctx, p, id); err != nil {
		return nil, err
	}
	var lastTask *int64
	err = s.pool.QueryRow(ctx,
		`update task_series set status = $2, stopped_at = now(), stopped_by = $3
		  where id = $1 and status = $4
		returning (select t.id from task t where t.series_id = $1 order by t.series_seq desc limit 1)`,
		id, SeriesStopped, p.EmployeeID, SeriesActive).Scan(&lastTask)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, conflict("the series is already stopped")
	}
	if err != nil {
		return nil, err
	}
	if lastTask != nil {
		if _, err := s.pool.Exec(ctx,
			`insert into task_history (task_id, actor_id, action, new_value, comment) values ($1, $2, $3, '{"by": "giver"}', $4)`,
			*lastTask, p.EmployeeID, ActSeriesStopped, s.v.Seal(crypt.HistoryComment, why)); err != nil {
			return nil, err
		}
	}
	return s.SeriesGet(ctx, p, id)
}

// SetSeriesEnd changes or clears the date after which no instance is created. It affects
// future instances only (BR-054).
func (s *Service) SetSeriesEnd(ctx context.Context, p *auth.Principal, id int64, endDate *string) (*Series, error) {
	end, err := parseDate("endDate", endDate)
	if err != nil {
		return nil, err
	}
	if _, err := s.SeriesGet(ctx, p, id); err != nil {
		return nil, err
	}
	tag, err := s.pool.Exec(ctx, `update task_series set end_date = $2 where id = $1 and status = $3`, id, end, SeriesActive)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, conflict("the series is stopped")
	}
	return s.SeriesGet(ctx, p, id)
}
