package task

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/customfield"
	"edo-backend/internal/db"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/numbering"
)

type Service struct {
	pool   *pgxpool.Pool
	audit  *history.Audit
	fields *customfield.Service
	v      *crypt.Vault
}

func NewService(pool *pgxpool.Pool, audit *history.Audit, fields *customfield.Service, v *crypt.Vault) *Service {
	return &Service{pool: pool, audit: audit, fields: fields, v: v}
}

// Vault is the service's vault, for the reports that read task content.
func (s *Service) Vault() *crypt.Vault { return s.v }

// History actions written to task_history.
const (
	ActSent = "SENT"
)

// Notification types (section 12.1).
const (
	NtfNewTask = "NTF-01"
)

// historyContent are the keys of a history value that carry task content; they are
// sealed, the rest (statuses, dates, ids) stays readable to SQL (D8).
var historyContent = []string{"text", "basisDocNo", "custom"}

// addHistory appends one line to a task's history. actor nil means the system.
func addHistory(ctx context.Context, tx pgx.Tx, v *crypt.Vault, taskID int64, actor *int64, action string, executorID *int64, oldV, newV any, comment string) error {
	enc := func(x any) []byte {
		if x == nil {
			return nil
		}
		if m, ok := x.(map[string]any); ok {
			sealed := make(map[string]any, len(m))
			for k, val := range m {
				sealed[k] = val
			}
			v.SealFields(crypt.HistoryValue, sealed, historyContent...)
			x = sealed
		}
		b, _ := json.Marshal(x)
		return b
	}
	_, err := tx.Exec(ctx,
		`insert into task_history (task_id, actor_id, action, executor_id, old_value, new_value, comment)
		 values ($1, $2, $3, $4, $5, $6, nullif($7, ''))`,
		taskID, actor, action, executorID, enc(oldV), enc(newV), v.Seal(crypt.HistoryComment, comment))
	return err
}

// Send turns what the giver filled in into a task: checks every rule, issues the number,
// creates the task with its executors (and the series, for a recurring task), writes the
// history and notifies the executors — all or nothing. draftID, when not nil, is the
// giver's draft to remove on success.
func (s *Service) Send(ctx context.Context, p *auth.Principal, in Input, draftID *int64, lang string) (*Card, error) {
	c, err := check(in)
	if err != nil {
		return nil, err
	}
	defs, err := s.fields.List(ctx, false)
	if err != nil {
		return nil, err
	}
	custom, err := customfield.Validate(defs, c.Custom)
	if err != nil {
		return nil, err
	}
	customIndex, err := s.fields.Index(ctx, custom)
	if err != nil {
		return nil, err
	}
	seriesCustom, err := s.v.SealJSON(crypt.SeriesCustom, custom)
	if err != nil {
		return nil, err
	}
	taskCustom, err := s.v.SealJSON(crypt.TaskCustom, custom)
	if err != nil {
		return nil, err
	}

	var taskID int64
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var today time.Time
		var maxExecutors int
		var refsOK bool
		err := tx.QueryRow(ctx,
			`select edo_today(),
			        coalesce((select (value #>> '{}')::int from system_setting where key = 'task.max_executors'), 50),
			        exists (select 1 from reference_item where id = $1 and kind = 'DOC_TYPE' and active)
			    and exists (select 1 from reference_item where id = $2 and kind = 'TASK_TYPE' and active)
			    and exists (select 1 from reference_item where id = $3 and kind = 'TASK_FORM' and active)`,
			c.DocTypeID, c.TaskTypeID, c.FormID).Scan(&today, &maxExecutors, &refsOK)
		if err != nil {
			return err
		}
		if !refsOK {
			return httpx.Invalid("document type, task type and form must be active values of their lists") // BR-001–003
		}
		if err := c.plan(today); err != nil {
			return err
		}
		// A one-off task may be sent with a deadline already past (recording late paperwork):
		// it is OVERDUE from the start. A recurring one still starts today or later.
		if len(c.Executors) > maxExecutors {
			return httpx.Invalid("a task can have at most %d executors", maxExecutors) // BR-010
		}

		// Every executor must be an active employee (BR-012). Locking the rows keeps a
		// dismissal from slipping in between this check and the insert.
		ids := make([]int64, len(c.Executors))
		for i, e := range c.Executors {
			ids[i] = e.EmployeeID
		}
		var active int
		if err := tx.QueryRow(ctx,
			`select count(*) from (select 1 from employee where id = any($1) and status = 'ACTIVE' for share) x`, ids).Scan(&active); err != nil {
			return err
		}
		if active != len(ids) {
			return msg(i18n.MsgInactiveExecutor)
		}
		if err := canExecute(ctx, tx, ids); err != nil {
			return err
		}

		// Number: automatic from the template, or the giver's own (BR-007). The giver's own
		// may repeat another task's: tasks are numbered after their source document.
		var number string
		if c.Number != nil {
			number = *c.Number
		} else {
			tpl, code, err := numbering.ForDocType(ctx, tx, c.DocTypeID)
			if err != nil {
				return err
			}
			if number, err = tpl.Issue(ctx, tx, code, today); err != nil {
				return err
			}
		}

		// A recurring task gets its series; each instance is an ordinary task (BR-049).
		var seriesID *int64
		var seriesSeq *int
		if IsPeriodic(c.Recurrence) {
			var id int64
			if err := tx.QueryRow(ctx,
				`insert into task_series (giver_id, doc_type_id, task_type_id, form_id, text, custom, distribution,
				                          recurrence, interval_days, weekday, month_day, start_date, end_date, priority)
				 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) returning id`,
				p.EmployeeID, c.DocTypeID, c.TaskTypeID, c.FormID, s.v.Seal(crypt.SeriesText, c.Text), seriesCustom, c.Distribution,
				c.Recurrence, c.IntervalDays, c.weekday, c.monthDay, *c.start, c.end, c.Priority).Scan(&id); err != nil {
				return err
			}
			for _, e := range c.Executors {
				if _, err := tx.Exec(ctx,
					`insert into task_series_executor (series_id, employee_id, role) values ($1, $2, $3)`,
					id, e.EmployeeID, e.Role); err != nil {
					return err
				}
			}
			one := 1
			seriesID, seriesSeq = &id, &one
		}

		err = tx.QueryRow(ctx,
			`insert into task (number, doc_type_id, task_type_id, form_id, text, basis_doc_no, basis_doc_date, custom,
			                   giver_id, distribution, recurrence, due_date, series_id, series_seq, priority,
			                   search_words, custom_index)
			 values ($1, $2, $3, $4, $5, nullif($6, ''), $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17) returning id`,
			number, c.DocTypeID, c.TaskTypeID, c.FormID, s.v.Seal(crypt.TaskText, c.Text), s.v.Seal(crypt.TaskBasisDocNo, c.BasisDocNo),
			c.basisDate, taskCustom, p.EmployeeID, c.Distribution, c.Recurrence, c.due, seriesID, seriesSeq, c.Priority,
			s.v.Words(c.Text, c.BasisDocNo), customIndex).Scan(&taskID)
		if err != nil {
			return err
		}

		if err := claimFiles(ctx, tx, c.FileIDs, p.EmployeeID, "task_id", taskID, draftID); err != nil {
			return err
		}
		if seriesID != nil {
			// Every later instance gets the same basis files, and the template's text points
			// at the template's copies of the pasted images.
			moved, err := copyFiles(ctx, tx, "task_id", taskID, "series_id", *seriesID)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update task_series set text = $2 where id = $1`, *seriesID, s.v.Seal(crypt.SeriesText, remapImages(c.Text, moved))); err != nil {
				return err
			}
		}
		for _, e := range c.Executors {
			var status *string
			if e.Role != RoleCo { // a co-executor has no execution status (BR-024)
				st := ExInProgress
				status = &st
			}
			if _, err := tx.Exec(ctx,
				`insert into task_executor (task_id, employee_id, role, status) values ($1, $2, $3, $4)`,
				taskID, e.EmployeeID, e.Role, status); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx,
				`insert into notification (recipient_id, type, task_id, payload) values ($1, $2, $3, $4)`,
				e.EmployeeID, NtfNewTask, taskID, mustJSON(map[string]any{"number": number, "role": e.Role})); err != nil {
				return err
			}
		}
		if err := addHistory(ctx, tx, s.v, taskID, &p.EmployeeID, ActSent, nil, nil,
			map[string]any{"number": number, "executors": c.Executors, "dueDate": c.DueDate, "manualNumber": c.Number != nil}, ""); err != nil {
			return err
		}

		if draftID != nil {
			tag, err := tx.Exec(ctx, `delete from task_draft where id = $1 and author_id = $2`, *draftID, p.EmployeeID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return httpx.NotFound()
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.Card(ctx, p, taskID, lang)
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// PreviewNumber shows the number a task of this document type would get if sent now.
func (s *Service) PreviewNumber(ctx context.Context, docTypeID int64) (string, error) {
	tpl, code, err := numbering.ForDocType(ctx, s.pool, docTypeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", httpx.Invalid("docTypeId: no such document type")
	}
	if err != nil {
		return "", err
	}
	var today time.Time
	if err := s.pool.QueryRow(ctx, `select edo_today()`).Scan(&today); err != nil {
		return "", err
	}
	return tpl.Preview(ctx, s.pool, code, today)
}
