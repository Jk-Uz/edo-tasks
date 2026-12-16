// Package job runs the scheduled work: marking tasks overdue, deadline reminders, the
// givers' daily digest, and housekeeping.
//
// Every job is written so that running it twice does no harm: what was already sent is
// remembered in the database, so a restart, a second instance or a late start never
// produces a duplicate or loses a reminder.
package job

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/db"
)

type Runner struct {
	pool *pgxpool.Pool
	// extra jobs run on every tick (Telegram delivery); may be empty.
	extra []func(context.Context) error
}

func NewRunner(pool *pgxpool.Pool, extra ...func(context.Context) error) *Runner {
	return &Runner{pool: pool, extra: extra}
}

// Run ticks until ctx is cancelled.
func (r *Runner) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		r.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick runs whatever is due now.
func (r *Runner) Tick(ctx context.Context) {
	run := func(name string, fn func(context.Context) (int64, error)) {
		n, err := fn(db.WithActor(ctx, db.Actor{Source: db.SourceSystem, Request: "job " + name}))
		switch {
		case err != nil && ctx.Err() == nil:
			slog.ErrorContext(ctx, "job failed", "job", name, "err", err)
		case n > 0:
			slog.InfoContext(ctx, "job done", "job", name, "count", n)
		}
	}
	run("overdue", r.Overdue)
	if due, err := r.reminderTimeReached(ctx); err == nil && due {
		run("reminders", r.Reminders)
		run("giver-digest", r.GiverDigest)
	}
	run("cleanup", r.Cleanup)
	for _, fn := range r.extra {
		if err := fn(db.WithActor(ctx, db.Actor{Source: db.SourceSystem, Request: "job extra"})); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "job failed", "job", "extra", "err", err)
		}
	}
}

// locked runs fn in a transaction holding the named advisory lock; if another instance
// holds it, the job is skipped this time.
func (r *Runner) locked(ctx context.Context, name string, fn func(tx pgx.Tx) (int64, error)) (int64, error) {
	var n int64
	err := db.InTx(ctx, r.pool, func(tx pgx.Tx) error {
		var got bool
		if err := tx.QueryRow(ctx, `select pg_try_advisory_xact_lock(hashtext($1))`, "edo.job."+name).Scan(&got); err != nil || !got {
			return err
		}
		var err error
		n, err = fn(tx)
		return err
	})
	return n, err
}

// reminderTimeReached: has the installation's clock passed the reminder time today?
func (r *Runner) reminderTimeReached(ctx context.Context) (bool, error) {
	var due bool
	err := r.pool.QueryRow(ctx, `
		select (now() at time zone coalesce((select value #>> '{}' from system_setting where key = 'app.timezone'), 'Asia/Tashkent'))::time
		    >= coalesce((select value #>> '{}' from system_setting where key = 'reminder.time'), '09:00')::time`).Scan(&due)
	return due, err
}

// Overdue records that a deadline has passed and tells the unreleased executors and the
// giver, once per deadline (BR-041, NTF-10). The task's status needs no update — it is
// computed from the date — so this job is about the history line and the notice only.
// A deadline that is later moved and missed again is recorded again.
func (r *Runner) Overdue(ctx context.Context) (int64, error) {
	return r.locked(ctx, "overdue", func(tx pgx.Tx) (int64, error) {
		var n int64
		err := tx.QueryRow(ctx, `
			with late as (
			    select t.id, t.giver_id, t.number, to_char(t.due_date, 'YYYY-MM-DD') as due
			      from task t
			     where t.completed_at is null and t.due_date < edo_today()
			       and not exists (select 1 from task_history h
			                        where h.task_id = t.id and h.action = 'OVERDUE'
			                          and h.new_value ->> 'dueDate' = to_char(t.due_date, 'YYYY-MM-DD'))
			), hist as (
			    insert into task_history (task_id, action, old_value, new_value)
			    select id, 'OVERDUE', '"IN_PROGRESS"', jsonb_build_object('status', 'OVERDUE', 'dueDate', due) from late
			), told as (
			    insert into notification (recipient_id, type, task_id, payload)
			    select x.employee_id, 'NTF-10', l.id, jsonb_build_object('number', l.number)
			      from late l join task_executor x on x.task_id = l.id
			     where x.removed_at is null and x.role <> 'CO' and x.status <> 'RELEASED'
			    union
			    select l.giver_id, 'NTF-10', l.id, jsonb_build_object('number', l.number) from late l
			)
			select count(*) from late`).Scan(&n)
		return n, err
	})
}

// Reminders sends the deadline reminders to executors who still owe a result — those
// working or returned, not those whose result is in (BR-039, BR-040, BR-042):
//
//	NTF-08  3 days before the deadline      once per deadline
//	NTF-09  1 day before                    once per deadline
//	NTF-17  on the deadline day             once per deadline
//	NTF-11  while overdue                   once a day, every reminder.late_interval_days,
//	                                        if reminder.late_recipients has EXECUTORS
//
// The reminders before the deadline cannot be switched off (BR-044).
// Days are calendar days (BR-043).
func (r *Runner) Reminders(ctx context.Context) (int64, error) {
	return r.locked(ctx, "reminders", func(tx pgx.Tx) (int64, error) {
		var n int64
		err := tx.QueryRow(ctx, `
			with cfg as (
			    select greatest(coalesce((select (value #>> '{}')::int from system_setting
			                               where key = 'reminder.late_interval_days'), 1), 1) as late_every,
			           `+lateTo("EXECUTORS")+` as late_to_executors
			), due as (
			    select t.id, t.number, x.id as executor_id, x.employee_id,
			           case when t.due_date - edo_today() = 3 then 'NTF-08'
			                when t.due_date - edo_today() = 1 then 'NTF-09'
			                when t.due_date - edo_today() = 0 then 'NTF-17'
			                else 'NTF-11' end as type,
			           -- before the deadline: once per deadline; overdue: once per day
			           case when t.due_date >= edo_today() then t.due_date else edo_today() end as on_date
			      from task t
			      join task_executor x on x.task_id = t.id, cfg
			     where t.completed_at is null
			       and x.removed_at is null and x.status in ('IN_PROGRESS', 'RETURNED')
			       and (t.due_date - edo_today() in (0, 1, 3)
			            or (t.due_date < edo_today() and cfg.late_to_executors
			                and (edo_today() - t.due_date) % cfg.late_every = 0))
			), logged as (
			    insert into reminder_log (task_id, executor_id, type, on_date)
			    select id, executor_id, type, on_date from due
			    on conflict do nothing
			    returning task_id, executor_id, type
			), told as (
			    insert into notification (recipient_id, type, task_id, payload)
			    select d.employee_id, d.type, d.id, jsonb_build_object('number', d.number)
			      from due d join logged l on l.task_id = d.id and l.executor_id = d.executor_id and l.type = d.type
			)
			select count(*) from logged`).Scan(&n)
		return n, err
	})
}

// lateTo is a SQL condition: does reminder.late_recipients name who? Without the setting,
// executors and the giver are told, as BR-042 describes.
func lateTo(who string) string {
	return `coalesce((select value ? '` + who + `' from system_setting where key = 'reminder.late_recipients'),
	                 '` + who + `' in ('EXECUTORS', 'GIVER'))`
}

// GiverDigest tells, once a day, how many overdue tasks are still open (BR-042): each task
// giver about the tasks they gave, and — when reminder.late_recipients has HEADS — each
// head about the overdue tasks in their vertical, a chairman without a scope about all of
// them (FR-033). Someone who is both gets one digest counting each task once.
func (r *Runner) GiverDigest(ctx context.Context) (int64, error) {
	return r.locked(ctx, "giver-digest", func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, `
			with late as (
			    select t.id, t.giver_id from task t
			     where t.completed_at is null and t.due_date < edo_today()
			), told as (
			    select l.giver_id as recipient_id, l.id from late l where `+lateTo("GIVER")+`
			    union
			    select ra.employee_id, l.id
			      from late l
			      join role_assignment ra on ra.role = 'HEAD'
			                             and (ra.valid_from is null or ra.valid_from <= edo_today())
			                             and (ra.valid_to is null or ra.valid_to >= edo_today())
			      join employee e on e.id = ra.employee_id and e.status = 'ACTIVE'
			     where `+lateTo("HEADS")+`
			       and exists (select 1 from task_executor x
			                    where x.task_id = l.id and x.removed_at is null and x.role <> 'CO' and x.status <> 'RELEASED'
			                      and edo_unit_in_scope(coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id)), ra.scope_unit_id))
			)
			insert into notification (recipient_id, type, payload)
			select d.recipient_id, 'NTF-11-DIGEST', jsonb_build_object('count', count(distinct d.id), 'date', edo_today()::text)
			  from told d
			 group by d.recipient_id
			having not exists (select 1 from notification n
			                    where n.recipient_id = d.recipient_id and n.type = 'NTF-11-DIGEST'
			                      and n.payload ->> 'date' = edo_today()::text)`)
		return tag.RowsAffected(), err
	})
}

// Cleanup removes what has no further use: sessions that expired a month ago and stale
// Telegram link codes. Audit and history are never touched.
func (r *Runner) Cleanup(ctx context.Context) (int64, error) {
	return r.locked(ctx, "cleanup", func(tx pgx.Tx) (int64, error) {
		a, err := tx.Exec(ctx, `delete from auth_session where expires_at < now() - interval '30 days'`)
		if err != nil {
			return 0, err
		}
		b, err := tx.Exec(ctx, `delete from channel_link_code where expires_at < now() - interval '1 day'`)
		return a.RowsAffected() + b.RowsAffected(), err
	})
}
