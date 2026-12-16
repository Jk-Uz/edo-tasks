package task

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/access"
	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/db"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

// History actions.
const (
	ActResult         = "RESULT_SUBMITTED"
	ActEntryAdded     = "ENTRY_ADDED"
	ActEntryWithdrawn = "ENTRY_WITHDRAWN"
	ActReleased       = "RELEASED"
	ActReturned       = "RETURNED"
	ActReplaced       = "EXECUTOR_REPLACED"
	ActExecutorAdded  = "EXECUTOR_ADDED"
	ActMainChanged    = "MAIN_CHANGED"
	ActDueChanged     = "DUE_DATE_CHANGED"
	ActNumberChanged  = "NUMBER_CHANGED"
	ActReopened       = "REOPENED"
	ActFileWithdrawn  = "FILE_WITHDRAWN"
	ActCompleted      = "COMPLETED"
)

// Notification types (section 12.1).
const (
	NtfResult        = "NTF-03"
	NtfReturned      = "NTF-04"
	NtfReleased      = "NTF-05"
	NtfCompleted     = "NTF-06"
	NtfDueChanged    = "NTF-07"
	NtfReassigned    = "NTF-12"
	NtfReopened      = "NTF-14"
	NtfStopRequested = "NTF-15"
)

// Entry kinds.
const (
	EntryResult    = "RESULT"
	EntryAddition  = "ADDITION"
	EntryCoComment = "CO_COMMENT"
	EntryReturn    = "RETURN"
	EntryRelease   = "RELEASE" // the giver's note when taking the task off control
)

const maxEntryText = 20000

// state is a task locked for an action.
type state struct {
	id            int64
	number        string
	giverID       int64
	distribution  string
	recurrence    string
	due           *time.Time
	completed     bool
	closedByMain  bool
	seriesID      *int64
	seriesSeq     *int
	today         time.Time
	needsReassign bool
	v             *crypt.Vault // seals what the action writes
}

// exec is one executor row of the task being acted on.
type exec struct {
	id         int64
	employeeID int64
	role       string
	status     *string
	removed    bool
}

func (e *exec) is(status string) bool { return e.status != nil && *e.status == status }

func conflict(format string, a ...any) error { return httpx.Conflict(format, a...) }

// act runs one action on a task: locks the task row so two actions cannot interleave,
// checks the caller may see it (and manage it, when manage is true), runs fn, and bumps
// the version. Everything fn writes is committed together or not at all.
func (s *Service) act(ctx context.Context, p *auth.Principal, taskID int64, manage bool, fn func(tx pgx.Tx, t *state) error) error {
	denied := false
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		t := &state{id: taskID, v: s.v}
		err := tx.QueryRow(ctx,
			`select number, giver_id, distribution, recurrence, due_date, completed_at is not null,
			        closed_by_main_at is not null, series_id, series_seq, edo_today(), needs_reassign
			   from task where id = $1 for update`, taskID).
			Scan(&t.number, &t.giverID, &t.distribution, &t.recurrence, &t.due, &t.completed,
				&t.closedByMain, &t.seriesID, &t.seriesSeq, &t.today, &t.needsReassign)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		args := []any{taskID}
		var visible bool
		if err := tx.QueryRow(ctx, `select `+access.TaskCondition(p, "t", &args)+` from task t where t.id = $1`, args...).Scan(&visible); err != nil {
			return err
		}
		if !visible {
			denied = true
			return forbidden()
		}
		if manage && !access.CanManage(p) {
			return response.Forbidden(i18n.CodeForbidden)
		}
		if err := fn(tx, t); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update task set version = version + 1 where id = $1`, taskID)
		return err
	})
	if denied {
		s.audit.Write(ctx, history.Entry{ActorID: &p.EmployeeID, Action: history.ActionAccessDenied,
			ObjectType: "task", ObjectID: fmt.Sprint(taskID)})
	}
	return err
}

func loadExec(ctx context.Context, tx pgx.Tx, where string, args ...any) (*exec, error) {
	e := &exec{}
	err := tx.QueryRow(ctx,
		`select id, employee_id, role, status, removed_at is not null from task_executor where `+where, args...).
		Scan(&e.id, &e.employeeID, &e.role, &e.status, &e.removed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return e, err
}

// myExec returns the caller's active place on the task, or nil.
func myExec(ctx context.Context, tx pgx.Tx, taskID, employeeID int64) (*exec, error) {
	return loadExec(ctx, tx, `task_id = $1 and employee_id = $2 and removed_at is null`, taskID, employeeID)
}

// notify queues a notification. Comments and reasons in the payload are sealed (D7);
// the number, names, dates and counts stay readable for the templates.
func notify(ctx context.Context, tx pgx.Tx, recipient int64, typ string, t *state, extra map[string]any) error {
	payload := map[string]any{"number": t.number}
	for k, v := range extra {
		payload[k] = v
	}
	t.v.SealFields(crypt.NotificationValue, payload, "comment", "reason")
	_, err := tx.Exec(ctx,
		`insert into notification (recipient_id, type, task_id, payload) values ($1, $2, $3, $4)`,
		recipient, typ, t.id, mustJSON(payload))
	return err
}

func addEntry(ctx context.Context, tx pgx.Tx, v *crypt.Vault, taskID int64, executorID *int64, author int64, kind, text string, stop bool) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx,
		`insert into task_entry (task_id, executor_id, author_id, kind, text, stop_series_requested)
		 values ($1, $2, $3, $4, $5, $6) returning id`, taskID, executorID, author, kind, v.Seal(crypt.EntryText, text), stop).Scan(&id)
	return id, err
}

func cleanText(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > maxEntryText {
		return "", httpx.Invalid("text is longer than %d characters", maxEntryText)
	}
	return s, nil
}

// reason reads a mandatory comment (MSG-10).
func reason(s string) (string, error) {
	s, err := cleanText(s)
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", msg(i18n.MsgReasonRequired)
	}
	return s, nil
}

// ---------- executor ----------

// ResultInput is what an executor sends as the result of their work.
type ResultInput struct {
	Text string `json:"text"`
	// StopSeries asks the giver to take a recurring task off control for good (BR-052).
	StopSeries bool `json:"stopSeries"`
	// ConfirmClose: the main executor confirms that sending the result closes the task
	// for co-executors, whose entries become read-only (BR-026).
	ConfirmClose bool `json:"confirmClose"`
	// ConfirmStop: the executor confirms that StopSeries goes to the giver for approval and
	// the series continues until then (MSG-19, BR-052).
	ConfirmStop bool `json:"confirmStop"`
	// FileIDs: files uploaded beforehand through /files.
	FileIDs []int64 `json:"fileIds"`
	// ExecutorID: with full access, the executor (task_executor id) the result is sent for.
	ExecutorID int64 `json:"executorId"`
}

// actingExec is the executor place an executor action works on: the caller's own, or, for
// a person with full access who names one, that executor of the task (on their behalf).
// name is the executor's name for notifications.
func actingExec(ctx context.Context, tx pgx.Tx, p *auth.Principal, taskID, executorID int64) (e *exec, name string, err error) {
	if executorID == 0 || executorID == myPlace(ctx, tx, taskID, p.EmployeeID) {
		e, err = myExec(ctx, tx, taskID, p.EmployeeID)
		return e, p.FullName, err
	}
	if !p.FullAccess() {
		return nil, "", response.Forbidden(i18n.CodeForbidden)
	}
	e, err = loadExec(ctx, tx, `id = $1 and task_id = $2 and removed_at is null`, executorID, taskID)
	if err != nil || e == nil {
		return nil, "", err
	}
	err = tx.QueryRow(ctx, `select full_name from employee where id = $1`, e.employeeID).Scan(&name)
	return e, name, err
}

// myPlace is the id of the caller's active place on the task, or 0.
func myPlace(ctx context.Context, tx pgx.Tx, taskID, employeeID int64) int64 {
	var id int64
	tx.QueryRow(ctx, `select id from task_executor where task_id = $1 and employee_id = $2 and removed_at is null`, taskID, employeeID).Scan(&id)
	return id
}

// SubmitResult sends the caller's result for review. Allowed for a main or equal executor
// who is working or was returned; a late result is accepted like any other (BR-021). A
// person with full access may send it for any such executor (in.ExecutorID).
func (s *Service) SubmitResult(ctx context.Context, p *auth.Principal, taskID int64, in ResultInput) error {
	text, err := cleanText(in.Text)
	if err != nil {
		return err
	}
	if text == "" && len(uniqueIDs(in.FileIDs)) == 0 {
		return msg(i18n.MsgResultEmpty) // BR-019: text, or a file, or both
	}
	return s.act(ctx, p, taskID, false, func(tx pgx.Tx, t *state) error {
		me, name, err := actingExec(ctx, tx, p, taskID, in.ExecutorID)
		if err != nil {
			return err
		}
		if me == nil || me.role == RoleCo {
			return response.Forbidden(i18n.CodeForbidden) // a co-executor sends no result (BR-024)
		}
		if !me.is(ExInProgress) && !me.is(ExReturned) {
			return conflict("the result is already sent")
		}
		if in.StopSeries && t.seriesID == nil {
			return httpx.Invalid("stopSeries applies to recurring tasks only")
		}
		if in.StopSeries && !in.ConfirmStop {
			// The client shows the confirmation and repeats the request with confirmStop.
			return &response.AppError{Status: http.StatusConflict, Code: i18n.MsgConfirmStop}
		}
		if me.role == RoleMain && !in.ConfirmClose {
			// The client shows the confirmation and repeats the request with confirmClose.
			return &response.AppError{Status: http.StatusConflict, Code: i18n.MsgConfirmClose}
		}
		entryID, err := addEntry(ctx, tx, t.v, taskID, &me.id, p.EmployeeID, EntryResult, text, in.StopSeries)
		if err != nil {
			return err
		}
		if err := claimFiles(ctx, tx, in.FileIDs, p.EmployeeID, "entry_id", entryID, nil); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update task_executor set status = $2 where id = $1`, me.id, ExSubmitted); err != nil {
			return err
		}
		if me.role == RoleMain {
			if _, err := tx.Exec(ctx, `update task set closed_by_main_at = now() where id = $1`, taskID); err != nil {
				return err
			}
		}
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActResult, &me.id, me.status, ExSubmitted, ""); err != nil {
			return err
		}
		if err := notify(ctx, tx, t.giverID, NtfResult, t, map[string]any{"executor": name}); err != nil {
			return err
		}
		if in.StopSeries {
			return notify(ctx, tx, t.giverID, NtfStopRequested, t, map[string]any{"executor": name})
		}
		return nil
	})
}

// AddEntry adds a note. A main or equal executor may add to their work until released
// (BR-020, BR-048); a co-executor may comment until the main executor closes the task (BR-025).
// A person with full access may add it for any executor (executorID).
func (s *Service) AddEntry(ctx context.Context, p *auth.Principal, taskID int64, text string, fileIDs []int64, executorID int64) error {
	text, err := cleanText(text)
	if err != nil {
		return err
	}
	if text == "" && len(uniqueIDs(fileIDs)) == 0 {
		return msg(i18n.MsgResultEmpty)
	}
	return s.act(ctx, p, taskID, false, func(tx pgx.Tx, t *state) error {
		me, _, err := actingExec(ctx, tx, p, taskID, executorID)
		if err != nil {
			return err
		}
		if me == nil {
			return response.Forbidden(i18n.CodeForbidden)
		}
		kind := EntryAddition
		switch {
		case t.completed:
			return conflict("the task is completed")
		case me.role == RoleCo:
			if t.closedByMain {
				return conflict("the main executor has closed the task; entries are read-only")
			}
			kind = EntryCoComment
		case me.is(ExReleased):
			return conflict("you are released from this task")
		}
		id, err := addEntry(ctx, tx, t.v, taskID, &me.id, p.EmployeeID, kind, text, false)
		if err != nil {
			return err
		}
		if err := claimFiles(ctx, tx, fileIDs, p.EmployeeID, "entry_id", id, nil); err != nil {
			return err
		}
		return addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActEntryAdded, &me.id, nil, map[string]any{"entryId": id, "kind": kind}, "")
	})
}

// WithdrawEntry lets a co-executor take back their own comment while the task is open; a
// person with full access may take back anyone's. The entry is marked, not deleted (BR-027).
func (s *Service) WithdrawEntry(ctx context.Context, p *auth.Principal, taskID, entryID int64) error {
	return s.act(ctx, p, taskID, false, func(tx pgx.Tx, t *state) error {
		if t.completed || t.closedByMain {
			return conflict("the task is closed; entries are read-only")
		}
		var executorID int64
		err := tx.QueryRow(ctx,
			`update task_entry set withdrawn_at = now(), withdrawn_by = $3
			  where id = $1 and task_id = $2 and (author_id = $3 or $5) and kind = $4 and withdrawn_at is null
			returning executor_id`, entryID, taskID, p.EmployeeID, EntryCoComment, p.FullAccess()).Scan(&executorID)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		// The comment's files are taken back with it.
		if _, err := tx.Exec(ctx, `update attachment set withdrawn_at = now(), withdrawn_by = $2
			where entry_id = $1 and withdrawn_at is null`, entryID, p.EmployeeID); err != nil {
			return err
		}
		return addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActEntryWithdrawn, &executorID, nil, map[string]any{"entryId": entryID}, "")
	})
}

// ---------- giver ----------

// target loads the executor a giver acts on; it must be an active executor of this task.
func target(ctx context.Context, tx pgx.Tx, taskID, executorID int64) (*exec, error) {
	e, err := loadExec(ctx, tx, `id = $1 and task_id = $2`, executorID, taskID)
	if err != nil {
		return nil, err
	}
	if e == nil || e.removed {
		return nil, httpx.NotFound()
	}
	return e, nil
}

// settle marks the task completed once every main and equal executor is released
// (BR-023, BR-028, BR-033). Each executor keeps the unit they had at that moment (BR-064).
func settle(ctx context.Context, tx pgx.Tx, t *state, actor *int64) error {
	var open int
	if err := tx.QueryRow(ctx,
		`select count(*) from task_executor
		  where task_id = $1 and removed_at is null and role <> 'CO' and status <> 'RELEASED'`, t.id).Scan(&open); err != nil {
		return err
	}
	if open > 0 || t.completed {
		return nil
	}
	late := t.due != nil && t.today.After(*t.due)
	if _, err := tx.Exec(ctx,
		`update task set completed_at = now(), completed_late = $2, needs_reassign = false where id = $1`, t.id, late); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx,
		`update task_executor set unit_id_at_close = edo_employee_unit(employee_id)
		  where task_id = $1 and removed_at is null`, t.id); err != nil {
		return err
	}
	t.completed = true
	if err := addHistory(ctx, tx, t.v, t.id, actor, ActCompleted, nil, nil, map[string]any{"late": late}, ""); err != nil {
		return err
	}
	// The giver, and co-executors — who are never released and would otherwise not learn it closed.
	rows, err := tx.Query(ctx,
		`select $2::bigint union
		 select employee_id from task_executor where task_id = $1 and removed_at is null and role = 'CO'`, t.id, t.giverID)
	if err != nil {
		return err
	}
	recipients, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, r := range recipients {
		if err := notify(ctx, tx, r, NtfCompleted, t, map[string]any{"late": late}); err != nil {
			return err
		}
	}
	// A recurring task continues with its next instance (BR-051).
	return createNext(ctx, tx, t)
}

// Release takes an executor off control. Only someone whose result is in can be released (BR-030).
func (s *Service) Release(ctx context.Context, p *auth.Principal, taskID, executorID int64) error {
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		e, err := target(ctx, tx, taskID, executorID)
		if err != nil {
			return err
		}
		return releaseChecked(ctx, tx, t, e, p)
	})
}

// ReleaseTask takes the task off control as a whole ("nazoratdan olish"): the giver may do
// it at any time while the task is open, whatever its executors have done, with an optional
// note and files. Every remaining executor is released and the task is completed; a
// recurring task then continues with its next instance (only this instance is closed).
// An executor's open request to stop the series must be answered first (BR-053).
func (s *Service) ReleaseTask(ctx context.Context, p *auth.Principal, taskID int64, text string, fileIDs []int64) error {
	text, err := cleanText(text)
	if err != nil {
		return err
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		if t.completed {
			return conflict("the task is completed")
		}
		rows, err := tx.Query(ctx,
			`select id, employee_id, role, status, false from task_executor
			  where task_id = $1 and removed_at is null and role <> 'CO' and status <> 'RELEASED'
			  order by id`, taskID)
		if err != nil {
			return err
		}
		open, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*exec, error) {
			e := &exec{}
			return e, r.Scan(&e.id, &e.employeeID, &e.role, &e.status, &e.removed)
		})
		if err != nil {
			return err
		}
		for _, e := range open {
			pending, err := pendingStop(ctx, tx, e.id)
			if err != nil {
				return err
			}
			if pending {
				return conflict("an executor asked to stop the series; approve or reject that first")
			}
		}
		extra := map[string]any{}
		if text != "" || len(uniqueIDs(fileIDs)) > 0 {
			id, err := addEntry(ctx, tx, t.v, taskID, nil, p.EmployeeID, EntryRelease, text, false)
			if err != nil {
				return err
			}
			if err := claimFiles(ctx, tx, fileIDs, p.EmployeeID, "entry_id", id, nil); err != nil {
				return err
			}
			if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActEntryAdded, nil, nil, map[string]any{"entryId": id, "kind": EntryRelease}, ""); err != nil {
				return err
			}
			if text != "" {
				extra["comment"] = text
			}
		}
		for _, e := range open {
			if _, err := tx.Exec(ctx, `update task_executor set status = $2, released_at = now() where id = $1`, e.id, ExReleased); err != nil {
				return err
			}
			if err := addHistory(ctx, tx, t.v, t.id, &p.EmployeeID, ActReleased, &e.id, e.status, ExReleased, text); err != nil {
				return err
			}
			if err := notify(ctx, tx, e.employeeID, NtfReleased, t, extra); err != nil {
				return err
			}
		}
		return settle(ctx, tx, t, &p.EmployeeID)
	})
}

// releaseChecked releases one executor after the checks both ways of releasing share.
func releaseChecked(ctx context.Context, tx pgx.Tx, t *state, e *exec, p *auth.Principal) error {
	if !e.is(ExSubmitted) {
		return conflict("only an executor whose result is sent can be released")
	}
	// A request to take the series off control for good must be answered first (BR-053).
	pending, err := pendingStop(ctx, tx, e.id)
	if err != nil {
		return err
	}
	if pending {
		return conflict("the executor asked to stop the series; approve or reject that first")
	}
	return release(ctx, tx, t, e, &p.EmployeeID)
}

// release marks one executor released and completes the task if that was the last one.
func release(ctx context.Context, tx pgx.Tx, t *state, e *exec, actor *int64) error {
	if _, err := tx.Exec(ctx, `update task_executor set status = $2, released_at = now() where id = $1`, e.id, ExReleased); err != nil {
		return err
	}
	if err := addHistory(ctx, tx, t.v, t.id, actor, ActReleased, &e.id, ExSubmitted, ExReleased, ""); err != nil {
		return err
	}
	if err := notify(ctx, tx, e.employeeID, NtfReleased, t, nil); err != nil {
		return err
	}
	return settle(ctx, tx, t, actor)
}

// Return sends a result back with a comment; the executor works on and submits again
// (BR-029). In 1-tur this reopens the task for co-executors.
func (s *Service) Return(ctx context.Context, p *auth.Principal, taskID, executorID int64, comment string) error {
	comment, err := reason(comment)
	if err != nil {
		return err
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		e, err := target(ctx, tx, taskID, executorID)
		if err != nil {
			return err
		}
		if !e.is(ExSubmitted) {
			return conflict("only a sent result can be returned")
		}
		if _, err := tx.Exec(ctx, `update task_executor set status = $2 where id = $1`, e.id, ExReturned); err != nil {
			return err
		}
		if e.role == RoleMain {
			if _, err := tx.Exec(ctx, `update task set closed_by_main_at = null where id = $1`, taskID); err != nil {
				return err
			}
		}
		if _, err := addEntry(ctx, tx, t.v, taskID, &e.id, p.EmployeeID, EntryReturn, comment, false); err != nil {
			return err
		}
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActReturned, &e.id, ExSubmitted, ExReturned, comment); err != nil {
			return err
		}
		return notify(ctx, tx, e.employeeID, NtfReturned, t, map[string]any{"comment": comment})
	})
}

// newExecutor checks that an employee can join the task: active, and not on it already.
func newExecutor(ctx context.Context, tx pgx.Tx, taskID, employeeID int64) error {
	var active, onTask bool
	if err := tx.QueryRow(ctx,
		`select exists (select 1 from employee where id = $2 and status = 'ACTIVE'),
		        exists (select 1 from task_executor where task_id = $1 and employee_id = $2 and removed_at is null)`,
		taskID, employeeID).Scan(&active, &onTask); err != nil {
		return err
	}
	if !active {
		return msg(i18n.MsgInactiveExecutor) // BR-012
	}
	if onTask {
		return httpx.Invalid("this employee is already an executor of the task") // BR-011
	}
	return canExecute(ctx, tx, []int64{employeeID})
}

// canExecute: everyone named must hold a valid EXECUTOR role (ijrochi or rais o'rinbosari).
// A nazoratchi or an administrator is never an executor (docs/employee-roles-spec.md §8).
func canExecute(ctx context.Context, tx pgx.Tx, ids []int64) error {
	var name *string
	if err := tx.QueryRow(ctx,
		`select min(e.full_name) from employee e
		  where e.id = any($1)
		    and not exists (select 1 from role_assignment r where r.employee_id = e.id and r.role = 'EXECUTOR'
		                      and (r.valid_from is null or r.valid_from <= edo_today()) and (r.valid_to is null or r.valid_to >= edo_today()))`,
		ids).Scan(&name); err != nil {
		return err
	}
	if name != nil {
		return httpx.Invalid("%s cannot be an executor", *name)
	}
	return nil
}

func insertExecutor(ctx context.Context, tx pgx.Tx, taskID, employeeID int64, role string) (int64, error) {
	var status *string
	if role != RoleCo {
		st := ExInProgress
		status = &st
	}
	var id int64
	err := tx.QueryRow(ctx,
		`insert into task_executor (task_id, employee_id, role, status) values ($1, $2, $3, $4) returning id`,
		taskID, employeeID, role, status).Scan(&id)
	return id, err
}

// refreshReassignFlag clears "needs reassignment" once no unreleased executor has left.
func refreshReassignFlag(ctx context.Context, tx pgx.Tx, taskID int64) error {
	_, err := tx.Exec(ctx,
		`update task set needs_reassign = exists (
		     select 1 from task_executor x join employee e on e.id = x.employee_id
		      where x.task_id = $1 and x.removed_at is null and x.status is distinct from 'RELEASED' and e.status = 'LEFT')
		  where id = $1`, taskID)
	return err
}

// Replace takes an executor off the task and puts another person in the same role. What
// the old executor wrote stays in the history (BR-037).
// With updateSeries, a recurring task's future instances get the new person too;
// otherwise the change is for this instance only.
func (s *Service) Replace(ctx context.Context, p *auth.Principal, taskID, executorID, newEmployeeID int64, why string, updateSeries bool) error {
	why, err := reason(why)
	if err != nil {
		return err
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		if t.completed {
			return conflict("the task is completed")
		}
		e, err := target(ctx, tx, taskID, executorID)
		if err != nil {
			return err
		}
		if e.is(ExReleased) {
			return conflict("a released executor cannot be replaced")
		}
		if err := newExecutor(ctx, tx, taskID, newEmployeeID); err != nil {
			return err
		}
		// The old row leaves first: the task allows one active main executor at a time.
		if _, err := tx.Exec(ctx,
			`update task_executor set removed_at = now(), status = case when role = 'CO' then null else 'REMOVED' end where id = $1`, e.id); err != nil {
			return err
		}
		newID, err := insertExecutor(ctx, tx, taskID, newEmployeeID, e.role)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update task_executor set replaced_by_id = $2 where id = $1`, e.id, newID); err != nil {
			return err
		}
		// A new main executor starts the work again, so co-executors can write again.
		if e.role == RoleMain {
			if _, err := tx.Exec(ctx, `update task set closed_by_main_at = null where id = $1`, taskID); err != nil {
				return err
			}
		}
		if err := refreshReassignFlag(ctx, tx, taskID); err != nil {
			return err
		}
		if updateSeries && t.seriesID != nil {
			if _, err := tx.Exec(ctx,
				`update task_series_executor set employee_id = $3
				  where series_id = $1 and employee_id = $2
				    and not exists (select 1 from task_series_executor where series_id = $1 and employee_id = $3)`,
				*t.seriesID, e.employeeID, newEmployeeID); err != nil {
				return err
			}
		}
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActReplaced, &e.id,
			map[string]any{"employeeId": e.employeeID}, map[string]any{"employeeId": newEmployeeID, "executorId": newID}, why); err != nil {
			return err
		}
		if err := notify(ctx, tx, e.employeeID, NtfReassigned, t, map[string]any{"removed": true}); err != nil {
			return err
		}
		return notify(ctx, tx, newEmployeeID, NtfReassigned, t, map[string]any{"role": e.role})
	})
}

// MakeMain makes a co-executor of a 1-tur task its main executor (FR-013), typically after
// the main executor has left (MSG-13). Both rows change role in place, so what each of them
// wrote stays theirs: the new main executor starts work, and the previous one becomes a
// co-executor — or, if they no longer work here, is taken off the task (BR-037, BR-065).
// With updateSeries, a recurring task's future instances get the same roles.
func (s *Service) MakeMain(ctx context.Context, p *auth.Principal, taskID, executorID int64, why string, updateSeries bool) error {
	why, err := reason(why)
	if err != nil {
		return err
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		if t.completed {
			return conflict("the task is completed; reopen it first")
		}
		if t.distribution != DistMainWithCo {
			return httpx.Invalid("only a 1-tur task has a main executor")
		}
		e, err := target(ctx, tx, taskID, executorID)
		if err != nil {
			return err
		}
		if e.role != RoleCo {
			return conflict("only a co-executor can be made the main executor")
		}
		var active bool
		if err := tx.QueryRow(ctx, `select status = 'ACTIVE' from employee where id = $1`, e.employeeID).Scan(&active); err != nil {
			return err
		}
		if !active {
			return msg(i18n.MsgInactiveExecutor) // BR-012
		}
		// The previous main executor steps down first: a task has one active main executor.
		var oldID, oldEmployee int64
		var oldActive bool
		err = tx.QueryRow(ctx,
			`select x.id, x.employee_id, e.status = 'ACTIVE' from task_executor x join employee e on e.id = x.employee_id
			  where x.task_id = $1 and x.role = 'MAIN' and x.removed_at is null`, taskID).Scan(&oldID, &oldEmployee, &oldActive)
		hasOld := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if hasOld {
			if oldActive {
				_, err = tx.Exec(ctx, `update task_executor set role = 'CO', status = null where id = $1`, oldID)
			} else {
				_, err = tx.Exec(ctx, `update task_executor set removed_at = now(), status = 'REMOVED' where id = $1`, oldID)
			}
			if err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `update task_executor set role = 'MAIN', status = $2 where id = $1`, e.id, ExInProgress); err != nil {
			return err
		}
		// A new main executor starts the work again, so co-executors can write again.
		if _, err := tx.Exec(ctx, `update task set closed_by_main_at = null where id = $1`, taskID); err != nil {
			return err
		}
		if err := refreshReassignFlag(ctx, tx, taskID); err != nil {
			return err
		}
		if updateSeries && t.seriesID != nil {
			if hasOld {
				if _, err := tx.Exec(ctx, `delete from task_series_executor where series_id = $1 and employee_id = $2 and role = 'MAIN'`, *t.seriesID, oldEmployee); err != nil {
					return err
				}
				if oldActive {
					if _, err := tx.Exec(ctx, `insert into task_series_executor (series_id, employee_id, role) values ($1, $2, 'CO') on conflict do nothing`, *t.seriesID, oldEmployee); err != nil {
						return err
					}
				}
			}
			if _, err := tx.Exec(ctx, `delete from task_series_executor where series_id = $1 and employee_id = $2`, *t.seriesID, e.employeeID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `insert into task_series_executor (series_id, employee_id, role) values ($1, $2, 'MAIN')`, *t.seriesID, e.employeeID); err != nil {
				return err
			}
		}
		old := map[string]any{}
		if hasOld {
			old["employeeId"] = oldEmployee
			old["kept"] = oldActive
		}
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActMainChanged, &e.id, old, map[string]any{"employeeId": e.employeeID}, why); err != nil {
			return err
		}
		if hasOld {
			if err := notify(ctx, tx, oldEmployee, NtfReassigned, t, map[string]any{"removed": !oldActive}); err != nil {
				return err
			}
		}
		return notify(ctx, tx, e.employeeID, NtfReassigned, t, map[string]any{"role": RoleMain})
	})
}

// AddExecutor adds a person to an open task: a co-executor in 1-tur, an equal executor
// in 2-tur. The distribution type itself never changes (BR-017).
func (s *Service) AddExecutor(ctx context.Context, p *auth.Principal, taskID, employeeID int64, why string, updateSeries bool) error {
	why, err := reason(why)
	if err != nil {
		return err
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		if t.completed {
			return conflict("the task is completed; reopen it first")
		}
		if err := newExecutor(ctx, tx, taskID, employeeID); err != nil {
			return err
		}
		var count, limit int
		if err := tx.QueryRow(ctx,
			`select (select count(*) from task_executor where task_id = $1 and removed_at is null),
			        coalesce((select (value #>> '{}')::int from system_setting where key = 'task.max_executors'), 50)`,
			taskID).Scan(&count, &limit); err != nil {
			return err
		}
		if count >= limit {
			return httpx.Invalid("a task can have at most %d executors", limit) // BR-010
		}
		role := RoleEqual
		if t.distribution == DistMainWithCo {
			role = RoleCo
			if t.closedByMain {
				return conflict("the main executor has closed the task; return the result first")
			}
		}
		newID, err := insertExecutor(ctx, tx, taskID, employeeID, role)
		if err != nil {
			return err
		}
		if updateSeries && t.seriesID != nil {
			if _, err := tx.Exec(ctx,
				`insert into task_series_executor (series_id, employee_id, role) values ($1, $2, $3)
				 on conflict do nothing`, *t.seriesID, employeeID, role); err != nil {
				return err
			}
		}
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActExecutorAdded, &newID, nil,
			map[string]any{"employeeId": employeeID, "role": role}, why); err != nil {
			return err
		}
		return notify(ctx, tx, employeeID, NtfReassigned, t, map[string]any{"role": role})
	})
}

func activeExecutors(ctx context.Context, tx pgx.Tx, taskID int64, onlyUnreleased bool) ([]int64, error) {
	rows, err := tx.Query(ctx,
		`select employee_id from task_executor
		  where task_id = $1 and removed_at is null and (not $2 or status is distinct from 'RELEASED')`, taskID, onlyUnreleased)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// ChangeDueDate moves the deadline of an open task. An overdue task with a new deadline
// is simply in progress again, because status is computed from the date (BR-036). A date
// already past is allowed too (recording a deadline that was set on paper): the task is
// then overdue at once.
func (s *Service) ChangeDueDate(ctx context.Context, p *auth.Principal, taskID int64, dueDate, why string) error {
	why, err := reason(why)
	if err != nil {
		return err
	}
	due, err := parseDate("dueDate", &dueDate)
	if err != nil {
		return err
	}
	if due == nil {
		return httpx.Invalid("dueDate is required")
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		switch {
		case t.completed:
			return conflict("the task is completed")
		case t.recurrence == RecPermanent:
			return conflict("a permanent task has no deadline")
		case t.due != nil && due.Equal(*t.due):
			return httpx.Invalid("this is already the deadline")
		}
		if _, err := tx.Exec(ctx, `update task set due_date = $2 where id = $1`, taskID, *due); err != nil {
			return err
		}
		// Reminders already sent belonged to the old deadline; the new one gets its own.
		if _, err := tx.Exec(ctx, `delete from reminder_log where task_id = $1`, taskID); err != nil {
			return err
		}
		old := t.due.Format(dateStyle)
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActDueChanged, nil, old, dueDate, why); err != nil {
			return err
		}
		recipients, err := activeExecutors(ctx, tx, taskID, false)
		if err != nil {
			return err
		}
		for _, r := range recipients {
			if err := notify(ctx, tx, r, NtfDueChanged, t, map[string]any{"old": old, "new": dueDate, "reason": why}); err != nil {
				return err
			}
		}
		return nil
	})
}

// ChangeNumber replaces a task's number; the old one and the reason go to the history (BR-007).
// A completed task keeps its number: it has been reported under it. The giver who wants a
// number of their own enters it when sending the task.
func (s *Service) ChangeNumber(ctx context.Context, p *auth.Principal, taskID int64, number, why string) error {
	why, err := reason(why)
	if err != nil {
		return err
	}
	number = strings.TrimSpace(number)
	if !manualNumberRe.MatchString(number) {
		return httpx.Invalid("number: up to 50 letters, digits, space and - _ . /")
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		if t.completed {
			return conflict("a completed task keeps its number")
		}
		if number == t.number {
			return httpx.Invalid("this is already the number")
		}
		if _, err := tx.Exec(ctx, `update task set number = $2 where id = $1`, taskID, number); err != nil {
			return err
		}
		return addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActNumberChanged, nil, t.number, number, why)
	})
}

// Reopen puts a completed task back under control: released executors return to
// "result sent", so the giver can return a result or release again (BR-035).
func (s *Service) Reopen(ctx context.Context, p *auth.Principal, taskID int64, why string) error {
	why, err := reason(why)
	if err != nil {
		return err
	}
	return s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		if !t.completed {
			return conflict("only a completed task can be reopened")
		}
		if _, err := tx.Exec(ctx, `update task set completed_at = null, completed_late = false where id = $1`, taskID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`update task_executor set status = case when status = 'RELEASED' then 'RESULT_SUBMITTED' else status end,
			        released_at = null, unit_id_at_close = null
			  where task_id = $1 and removed_at is null`, taskID); err != nil {
			return err
		}
		if err := refreshReassignFlag(ctx, tx, taskID); err != nil {
			return err
		}
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActReopened, nil, nil, nil, why); err != nil {
			return err
		}
		recipients, err := activeExecutors(ctx, tx, taskID, false)
		if err != nil {
			return err
		}
		for _, r := range recipients {
			if err := notify(ctx, tx, r, NtfReopened, t, map[string]any{"reason": why}); err != nil {
				return err
			}
		}
		return nil
	})
}
