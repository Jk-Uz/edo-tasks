package task

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/customfield"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
)

const (
	ActEdited     = "TASK_EDITED"
	NtfTaskEdited = "NTF-18"
)

// UpdateInput is an edit of a sent task. Every field is optional: only what is sent
// changes. The document type, the number and the recurrence are fixed once the task is
// sent; sending them is allowed only with the values the task already has (a form may
// send the whole task back).
type UpdateInput struct {
	TaskTypeID   *int64          `json:"taskTypeId"`
	FormID       *int64          `json:"formId"`
	Text         *string         `json:"text"`
	BasisDocNo   *string         `json:"basisDocNo"`
	BasisDocDate json.RawMessage `json:"basisDocDate"` // a date, or null / "" to clear
	Priority     json.RawMessage `json:"priority"`     // HIGH | MEDIUM | LOW, or null / "" to clear
	Custom       map[string]any  `json:"custom"`
	DueDate      *string         `json:"dueDate"`
	// Distribution and Executors go together: the list replaces the task's executors.
	// Someone who stays keeps their row (and what they wrote); someone left out is taken
	// off the task; someone new starts in progress.
	Distribution *string         `json:"distribution"`
	Executors    []ExecutorInput `json:"executors"`
	// FileIDs, when sent, is the task's whole list of basis files: files left out are
	// withdrawn, new uploads are attached.
	FileIDs *[]int64 `json:"fileIds"`

	DocTypeID  *int64  `json:"docTypeId"`
	Number     *string `json:"number"`
	Recurrence *string `json:"recurrence"`
}

// current is what an edit needs of the task as it is.
type current struct {
	docTypeID, taskTypeID, formID int64
	text                          string
	basisNo                       *string
	basisDate                     *time.Time
	priority                      *string
	custom                        map[string]any
}

// nullableString reads a JSON value that may be a string, "" or null; set is false when
// the field was not sent at all.
func nullableString(raw json.RawMessage) (value *string, set bool, err error) {
	if raw == nil {
		return nil, false, nil
	}
	var s *string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, true, err
	}
	if s != nil && strings.TrimSpace(*s) == "" {
		s = nil
	}
	return s, true, nil
}

// Update edits a sent, open task in one go (who: a task manager, as the other giver
// actions). Only this instance of a recurring task changes; its series is untouched.
func (s *Service) Update(ctx context.Context, p *auth.Principal, taskID int64, in UpdateInput, lang string) (*Card, error) {
	// What can be checked without the stored task.
	var newText *string
	if in.Text != nil {
		t := strings.TrimSpace(*in.Text)
		if utf8.RuneCountInString(t) > maxText {
			return nil, httpx.Invalid("text is longer than %d characters", maxText)
		}
		newText = &t
	}
	if in.BasisDocNo != nil && len(*in.BasisDocNo) > 100 {
		return nil, httpx.Invalid("basisDocNo is too long")
	}
	basisDateStr, basisDateSet, err := nullableString(in.BasisDocDate)
	if err != nil {
		return nil, httpx.Invalid("basisDocDate must be a date like 2026-12-31 or null")
	}
	basisDate, err := parseDate("basisDocDate", basisDateStr)
	if err != nil {
		return nil, err
	}
	prio, prioSet, err := nullableString(in.Priority)
	if err != nil {
		return nil, httpx.Invalid("priority must be HIGH, MEDIUM or LOW")
	}
	if prio != nil {
		up := strings.ToUpper(strings.TrimSpace(*prio))
		if up != PriorityHigh && up != PriorityMedium && up != PriorityLow {
			return nil, httpx.Invalid("priority must be HIGH, MEDIUM or LOW")
		}
		prio = &up
	}
	due, err := parseDate("dueDate", in.DueDate)
	if err != nil {
		return nil, err
	}
	if in.TaskTypeID != nil && *in.TaskTypeID == 0 || in.FormID != nil && *in.FormID == 0 {
		return nil, httpx.Invalid("taskTypeId and formId cannot be empty") // BR-006
	}
	// Executors use the same rules as sending (BR-006, BR-008, BR-009, BR-011).
	if (in.Distribution == nil) != (in.Executors == nil) {
		return nil, httpx.Invalid("distribution and executors are changed together")
	}
	if in.Executors != nil {
		probe := Input{DocTypeID: 1, TaskTypeID: 1, FormID: 1, Text: "x", Distribution: *in.Distribution,
			Executors: in.Executors, Recurrence: RecPermanent}
		if _, err := check(probe); err != nil {
			return nil, err
		}
	}
	var customJSON []byte
	var customSealed *string // the new values, sealed; nil: unchanged
	var customIndex []int64
	if in.Custom != nil {
		defs, err := s.fields.List(ctx, false)
		if err != nil {
			return nil, err
		}
		custom, err := customfield.Validate(defs, in.Custom)
		if err != nil {
			return nil, err
		}
		customJSON, _ = json.Marshal(custom)
		sealed, err := s.v.SealJSON(crypt.TaskCustom, custom)
		if err != nil {
			return nil, err
		}
		customSealed = &sealed
		if customIndex, err = s.fields.Index(ctx, custom); err != nil {
			return nil, err
		}
	}

	err = s.act(ctx, p, taskID, true, func(tx pgx.Tx, t *state) error {
		if t.completed {
			return conflict("the task is completed; reopen it first")
		}
		var cur current
		var sealedText, basisNo, custom *string
		var err error
		if err := tx.QueryRow(ctx,
			`select doc_type_id, task_type_id, form_id, text, basis_doc_no, basis_doc_date, priority, custom
			   from task where id = $1`, taskID).
			Scan(&cur.docTypeID, &cur.taskTypeID, &cur.formID, &sealedText, &basisNo, &cur.basisDate, &cur.priority, &custom); err != nil {
			return err
		}
		if sealedText != nil {
			if cur.text, err = s.v.Open(crypt.TaskText, *sealedText); err != nil {
				return err
			}
		}
		if cur.basisNo, err = s.v.OpenPtr(crypt.TaskBasisDocNo, basisNo); err != nil {
			return err
		}
		if cur.custom, err = customfield.Open(s.v, crypt.TaskCustom, custom); err != nil {
			return err
		}

		// Fixed once sent.
		if in.DocTypeID != nil && *in.DocTypeID != cur.docTypeID {
			return httpx.Invalid("the document type of a sent task cannot be changed")
		}
		if in.Number != nil && strings.TrimSpace(*in.Number) != t.number {
			return httpx.Invalid("the number cannot be changed here")
		}
		if in.Recurrence != nil && *in.Recurrence != t.recurrence {
			return httpx.Invalid("the recurrence of a sent task cannot be changed")
		}

		old, now := map[string]any{}, map[string]any{}
		changed := func(field string, before, after any) {
			old[field], now[field] = before, after
		}

		// Lists.
		if in.TaskTypeID != nil && *in.TaskTypeID != cur.taskTypeID {
			if err := activeRef(ctx, tx, *in.TaskTypeID, "TASK_TYPE", "taskTypeId"); err != nil {
				return err
			}
			changed("taskTypeId", cur.taskTypeID, *in.TaskTypeID)
		}
		if in.FormID != nil && *in.FormID != cur.formID {
			if err := activeRef(ctx, tx, *in.FormID, "TASK_FORM", "formId"); err != nil {
				return err
			}
			changed("formId", cur.formID, *in.FormID)
		}

		// Basis files: the new list, with what is new attached and what is gone withdrawn.
		rows, err := tx.Query(ctx, `select id from attachment where task_id = $1 and withdrawn_at is null order by id`, taskID)
		if err != nil {
			return err
		}
		files, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		if in.FileIDs != nil {
			want := uniqueIDs(*in.FileIDs)
			var added, gone []int64
			for _, id := range want {
				if !slices.Contains(files, id) {
					added = append(added, id)
				}
			}
			for _, id := range files {
				if !slices.Contains(want, id) {
					gone = append(gone, id)
				}
			}
			if len(gone) > 0 {
				if _, err := tx.Exec(ctx,
					`update attachment set withdrawn_at = now(), withdrawn_by = $3 where task_id = $1 and id = any($2)`,
					taskID, gone, p.EmployeeID); err != nil {
					return err
				}
			}
			if err := claimFiles(ctx, tx, added, p.EmployeeID, "task_id", taskID, nil); err != nil {
				return err
			}
			if len(added) > 0 || len(gone) > 0 {
				changed("fileIds", files, want)
			}
			files = want
		}

		// Text: still text or a file (BR-005), and every image one of the task's files.
		text := cur.text
		if newText != nil {
			text = *newText
		}
		if text == "" && len(files) == 0 {
			return msg(i18n.MsgTextOrFile)
		}
		for _, id := range InlineImages(text) {
			if !slices.Contains(files, id) {
				return httpx.Invalid("text shows image %d, which is not among the task's files", id)
			}
		}
		if text != cur.text {
			changed("text", cur.text, text)
		}

		if in.BasisDocNo != nil {
			no := *in.BasisDocNo
			var before string
			if cur.basisNo != nil {
				before = *cur.basisNo
			}
			if no != before {
				changed("basisDocNo", cur.basisNo, nullIfEmpty(no))
			}
		}
		if basisDateSet && !sameDate(cur.basisDate, basisDate) {
			changed("basisDocDate", dateOrNil(cur.basisDate), dateOrNil(basisDate))
		}
		if prioSet && !sameString(cur.priority, prio) {
			changed("priority", cur.priority, prio)
		}
		if customJSON != nil {
			before, _ := json.Marshal(cur.custom)
			if string(before) != string(customJSON) {
				var after map[string]any
				_ = json.Unmarshal(customJSON, &after)
				changed("custom", cur.custom, after)
			}
		}

		// Deadline: as the deadline change, without the reason.
		dueChanged := false
		if in.DueDate != nil {
			if t.recurrence == RecPermanent {
				return httpx.Invalid("a permanent task has no deadline")
			}
			if due == nil {
				return httpx.Invalid("dueDate cannot be empty")
			}
			if t.due == nil || !due.Equal(*t.due) {
				changed("dueDate", dateOrNil(t.due), due.Format(dateStyle))
				dueChanged = true
			}
		}

		newBasisNo := pickBasisNo(in.BasisDocNo, cur.basisNo)
		if _, err := tx.Exec(ctx,
			`update task set task_type_id = $2, form_id = $3, text = $4,
			                 basis_doc_no = $5, basis_doc_date = $6, priority = $7,
			                 custom = coalesce($8, custom), due_date = coalesce($9, due_date),
			                 custom_index = coalesce($10, custom_index), search_words = $11
			  where id = $1`,
			taskID, pick(in.TaskTypeID, cur.taskTypeID), pick(in.FormID, cur.formID), s.v.Seal(crypt.TaskText, text),
			s.v.SealPtr(crypt.TaskBasisDocNo, newBasisNo), pickDate(basisDateSet, basisDate, cur.basisDate),
			pickString(prioSet, prio, cur.priority), customSealed, due, customIndex,
			s.v.Words(text, deref(newBasisNo))); err != nil {
			return err
		}
		if dueChanged {
			t.due = due
			// Reminders already sent belonged to the old deadline; the new one gets its own.
			if _, err := tx.Exec(ctx, `delete from reminder_log where task_id = $1`, taskID); err != nil {
				return err
			}
		}

		// Executors.
		var added, removed []int64
		if in.Executors != nil {
			before, after, err := replaceExecutors(ctx, tx, t, *in.Distribution, in.Executors)
			if err != nil {
				return err
			}
			if before != nil {
				changed("executors", before, after)
				added, removed = diffEmployees(before, after)
			}
		}

		if len(now) == 0 {
			return nil // nothing changed: no history, no notifications
		}
		if err := addHistory(ctx, tx, t.v, taskID, &p.EmployeeID, ActEdited, nil, old, now, ""); err != nil {
			return err
		}
		fields := make([]string, 0, len(now))
		for k := range now {
			fields = append(fields, k)
		}
		slices.Sort(fields)

		// Who is told: new executors that they have a task, removed ones that they are off it,
		// everyone else still on it that it changed.
		for _, id := range added {
			if err := notify(ctx, tx, id, NtfReassigned, t, map[string]any{"role": roleOf(in.Executors, id)}); err != nil {
				return err
			}
		}
		for _, id := range removed {
			if err := notify(ctx, tx, id, NtfReassigned, t, map[string]any{"removed": true}); err != nil {
				return err
			}
		}
		stay, err := activeExecutors(ctx, tx, taskID, false)
		if err != nil {
			return err
		}
		for _, id := range stay {
			if slices.Contains(added, id) {
				continue
			}
			if err := notify(ctx, tx, id, NtfTaskEdited, t, map[string]any{"fields": fields}); err != nil {
				return err
			}
		}
		// Taking off the last executor still at work may leave only released ones.
		return settle(ctx, tx, t, &p.EmployeeID)
	})
	if err != nil {
		return nil, err
	}
	return s.Card(ctx, p, taskID, lang)
}

// replaceExecutors makes the task's active executors the given list. It returns the list
// before and after, or nil, nil when nothing changed.
func replaceExecutors(ctx context.Context, tx pgx.Tx, t *state, distribution string, want []ExecutorInput) ([]ExecutorInput, []ExecutorInput, error) {
	rows, err := tx.Query(ctx,
		`select id, employee_id, role, status from task_executor
		  where task_id = $1 and removed_at is null order by id`, t.id)
	if err != nil {
		return nil, nil, err
	}
	var have []exec
	for rows.Next() {
		var e exec
		if err := rows.Scan(&e.id, &e.employeeID, &e.role, &e.status); err != nil {
			rows.Close()
			return nil, nil, err
		}
		have = append(have, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	before := make([]ExecutorInput, len(have))
	for i, e := range have {
		before[i] = ExecutorInput{EmployeeID: e.employeeID, Role: e.role}
	}
	if distribution == t.distribution && sameExecutors(before, want) {
		return nil, nil, nil
	}

	var limit int
	if err := tx.QueryRow(ctx,
		`select coalesce((select (value #>> '{}')::int from system_setting where key = 'task.max_executors'), 50)`).Scan(&limit); err != nil {
		return nil, nil, err
	}
	if len(want) > limit {
		return nil, nil, httpx.Invalid("a task can have at most %d executors", limit) // BR-010
	}

	// New people must be active and able to execute (BR-012).
	var fresh []int64
	for _, w := range want {
		if !slices.ContainsFunc(have, func(e exec) bool { return e.employeeID == w.EmployeeID }) {
			fresh = append(fresh, w.EmployeeID)
		}
	}
	if len(fresh) > 0 {
		var active int
		if err := tx.QueryRow(ctx,
			`select count(*) from (select 1 from employee where id = any($1) and status = 'ACTIVE' for share) x`, fresh).Scan(&active); err != nil {
			return nil, nil, err
		}
		if active != len(fresh) {
			return nil, nil, msg(i18n.MsgInactiveExecutor)
		}
		if err := canExecute(ctx, tx, fresh); err != nil {
			return nil, nil, err
		}
	}

	// People left out go first, then everyone staying steps out of the main role, so the
	// "one active main executor" rule holds at every step.
	mainBefore := int64(0)
	for _, e := range have {
		if e.role == RoleMain {
			mainBefore = e.employeeID
		}
		if roleOf(want, e.employeeID) == "" {
			if _, err := tx.Exec(ctx,
				`update task_executor set removed_at = now(), status = case when role = 'CO' then null else 'REMOVED' end
				  where id = $1`, e.id); err != nil {
				return nil, nil, err
			}
		}
	}
	// Role changes: whoever leaves the main role first, then the rest.
	for pass := 0; pass < 2; pass++ {
		for _, e := range have {
			r := roleOf(want, e.employeeID)
			if r == "" || r == e.role || (pass == 0) != (e.role == RoleMain) {
				continue
			}
			var status *string
			switch {
			case r == RoleCo: // a co-executor has no status (BR-024)
			case e.status != nil: // MAIN <-> EQUAL keeps what they have done
				status = e.status
			default: // from CO: starts work
				st := ExInProgress
				status = &st
			}
			if _, err := tx.Exec(ctx, `update task_executor set role = $2, status = $3 where id = $1`, e.id, r, status); err != nil {
				return nil, nil, err
			}
		}
	}
	for _, id := range fresh {
		if _, err := insertExecutor(ctx, tx, t.id, id, roleOf(want, id)); err != nil {
			return nil, nil, err
		}
	}

	// A new main executor, or no main executor, opens the task to co-executors again.
	mainAfter := int64(0)
	for _, w := range want {
		if w.Role == RoleMain {
			mainAfter = w.EmployeeID
		}
	}
	if distribution != t.distribution || mainAfter != mainBefore {
		if _, err := tx.Exec(ctx, `update task set closed_by_main_at = null where id = $1`, t.id); err != nil {
			return nil, nil, err
		}
		t.closedByMain = false
	}
	if distribution != t.distribution {
		if _, err := tx.Exec(ctx, `update task set distribution = $2 where id = $1`, t.id, distribution); err != nil {
			return nil, nil, err
		}
		t.distribution = distribution
	}
	if err := refreshReassignFlag(ctx, tx, t.id); err != nil {
		return nil, nil, err
	}
	after := make([]ExecutorInput, len(want))
	copy(after, want)
	return before, after, nil
}

func activeRef(ctx context.Context, tx pgx.Tx, id int64, kind, field string) error {
	var ok bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from reference_item where id = $1 and kind = $2 and active)`, id, kind).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid("%s must be an active value of its list", field)
	}
	return nil
}

func roleOf(list []ExecutorInput, employeeID int64) string {
	for _, e := range list {
		if e.EmployeeID == employeeID {
			return e.Role
		}
	}
	return ""
}

func sameExecutors(a, b []ExecutorInput) bool {
	if len(a) != len(b) {
		return false
	}
	for _, e := range a {
		if roleOf(b, e.EmployeeID) != e.Role {
			return false
		}
	}
	return true
}

func diffEmployees(before, after []ExecutorInput) (added, removed []int64) {
	for _, e := range after {
		if roleOf(before, e.EmployeeID) == "" {
			added = append(added, e.EmployeeID)
		}
	}
	for _, e := range before {
		if roleOf(after, e.EmployeeID) == "" {
			removed = append(removed, e.EmployeeID)
		}
	}
	return
}

func nullIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func dateOrNil(d *time.Time) any {
	if d == nil {
		return nil
	}
	return d.Format(dateStyle)
}

func sameDate(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

func sameString(a, b *string) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func pick(v *int64, cur int64) int64 {
	if v != nil {
		return *v
	}
	return cur
}

func pickBasisNo(v *string, cur *string) *string {
	if v != nil {
		return nullIfEmpty(*v)
	}
	return cur
}

func pickDate(set bool, v, cur *time.Time) *time.Time {
	if set {
		return v
	}
	return cur
}

func pickString(set bool, v, cur *string) *string {
	if set {
		return v
	}
	return cur
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
