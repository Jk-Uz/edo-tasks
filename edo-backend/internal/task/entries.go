package task

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/access"
	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
)

// Entry is something written on a task: a result, a later note, a co-executor's comment,
// the giver's comment when returning a result, or the giver's note on taking the task off
// control (RELEASE, no executor).
type Entry struct {
	ID         int64     `json:"id"`
	Kind       string    `json:"kind"`
	ExecutorID *int64    `json:"executorId"` // whose work the entry belongs to
	Executor   *string   `json:"executor"`
	Author     Person    `json:"author"`
	Text       string    `json:"text"`
	StopSeries bool      `json:"stopSeries"`
	CreatedAt  time.Time `json:"createdAt"`
	// Withdrawn: taken back by its author; the text is then shown only to the author and the giver.
	Withdrawn bool      `json:"withdrawn"`
	Files     []FileRef `json:"files"`
}

// Entries returns what the reader may read on a task (BR-055, BR-057):
//
//	task giver, head without scope — everything
//	head with a scope              — entries of executors inside the scope
//	main executor                  — own entries, co-executors' comments, returns addressed to them
//	co-executor                    — only own entries (not the main executor's result)
//	equal executor                 — own entries and returns addressed to them, not the others' results
//	everyone who sees the task      — the giver's note on taking it off control (RELEASE)
func (s *Service) Entries(ctx context.Context, p *auth.Principal, taskID int64) ([]Entry, error) {
	if _, err := s.Card(ctx, p, taskID, "uz"); err != nil { // visibility of the task itself
		return nil, err
	}
	args := []any{taskID}
	where, seeWithdrawn := EntryCondition(p, &args)

	rows, err := s.pool.Query(ctx, `
		select n.id, n.kind, n.executor_id, xe.full_name, a.id, a.full_name,
		       case when n.withdrawn_at is null or `+seeWithdrawn+` then coalesce(n.text, '') else '' end,
		       n.stop_series_requested, n.created_at, n.withdrawn_at is not null
		  from task_entry n
		  join employee a on a.id = n.author_id
		  left join task_executor x on x.id = n.executor_id
		  left join employee xe on xe.id = x.employee_id
		 where n.task_id = $1 and (`+where+`)
		 order by n.id`, args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (e Entry, err error) {
		err = r.Scan(&e.ID, &e.Kind, &e.ExecutorID, &e.Executor, &e.Author.ID, &e.Author.Name,
			&e.Text, &e.StopSeries, &e.CreatedAt, &e.Withdrawn)
		return
	})
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Text, err = s.v.Open(crypt.EntryText, list[i].Text); err != nil {
			return nil, err
		}
	}
	ids := make([]int64, len(list))
	for i, e := range list {
		ids[i] = e.ID
	}
	files, err := s.entryFiles(ctx, p, ids)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i].Files = files[list[i].ID]
		if list[i].Files == nil {
			list[i].Files = []FileRef{}
		}
	}
	return list, nil
}

// EntryCondition returns the SQL conditions, on task_entry n left-joined to its
// task_executor x, for the entries p may read (the rule above) and for whether p may still
// read an entry its author has withdrawn: the author and task givers may. Parameters are
// appended to args. The task itself must already be known to be visible to p. Files on
// entries follow the same rule as their text.
func EntryCondition(p *auth.Principal, args *[]any) (visible, seeWithdrawn string) {
	add := func(v any) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d", len(*args))
	}
	me := add(p.EmployeeID)
	// "or true" keeps the parameter referenced, so its type is known.
	everything := "(n.author_id = " + me + " or true)"
	if access.CanManage(p) {
		return everything, everything
	}
	conds := []string{
		`n.author_id = ` + me,
		// the giver's note on taking the task off control: for everyone who sees the task
		`n.kind = 'RELEASE'`,
		// addressed to me: the giver's return comment on my work
		`n.kind = 'RETURN' and x.employee_id = ` + me,
		// I am the active main executor: co-executors' comments are input to my result
		`n.kind = 'CO_COMMENT' and exists (select 1 from task_executor m
		     where m.task_id = n.task_id and m.employee_id = ` + me + ` and m.role = 'MAIN' and m.removed_at is null)`,
	}
	for _, r := range p.Roles {
		if r.Role != auth.RoleHead {
			continue
		}
		if r.ScopeUnitID == nil {
			return everything, "n.author_id = " + me
		}
		conds = append(conds, `x.id is not null and edo_unit_in_scope(coalesce(x.unit_id_at_close, edo_employee_unit(x.employee_id)), `+add(*r.ScopeUnitID)+`)`)
	}
	return "(" + strings.Join(conds, ")\n or (") + ")", "n.author_id = " + me
}

// allowed fills in which actions the reader may take on the card right now, so the
// client shows only the buttons that will work (section 6.3). The server checks every
// action again when it is taken.
func (c *Card) allowed() {
	c.Actions = []string{}
	done := c.Status == "DONE"
	if c.My != nil {
		st := ""
		if c.My.Status != nil {
			st = *c.My.Status
		}
		if c.My.Role != RoleCo && (st == ExInProgress || st == ExReturned) {
			c.Actions = append(c.Actions, "submitResult")
		}
		if !done && ((c.My.Role == RoleCo && !c.ClosedByMain) || (c.My.Role != RoleCo && st != ExReleased)) {
			c.Actions = append(c.Actions, "addEntry")
		}
	}
	for i := range c.Executors {
		c.Executors[i].Actions = []string{}
	}
	// Full access: the executor actions on each executor's behalf (not on the reader's own
	// place, which the card's actions above cover).
	if c.FullAccess {
		for i := range c.Executors {
			x := &c.Executors[i]
			if x.Removed || (c.My != nil && c.My.ExecutorID == x.ID) {
				continue
			}
			st := ""
			if x.Status != nil {
				st = *x.Status
			}
			if x.Role != RoleCo && (st == ExInProgress || st == ExReturned) {
				x.Actions = append(x.Actions, "submitResult")
			}
			if !done && ((x.Role == RoleCo && !c.ClosedByMain) || (x.Role != RoleCo && st != ExReleased)) {
				x.Actions = append(x.Actions, "addEntry")
			}
		}
	}
	if !c.CanManage {
		return
	}
	if done {
		c.Actions = append(c.Actions, "reopen")
	} else {
		c.Actions = append(c.Actions, "changeNumber") // a completed task keeps its number
		if c.Recurrence != RecPermanent {
			c.Actions = append(c.Actions, "changeDueDate")
		}
		if !(c.Distribution == DistMainWithCo && c.ClosedByMain) {
			c.Actions = append(c.Actions, "addExecutor")
		}
		// The giver takes the task off control at any time ("nazoratdan olish"), unless an
		// executor's request to stop the series waits for an answer.
		stopAsked := false
		for _, x := range c.Executors {
			stopAsked = stopAsked || (!x.Removed && x.StopRequested)
		}
		if !stopAsked {
			c.Actions = append(c.Actions, "release")
		}
	}
	for i := range c.Executors {
		x := &c.Executors[i]
		if x.Removed {
			continue
		}
		st := ""
		if x.Status != nil {
			st = *x.Status
		}
		switch {
		case st == ExSubmitted && x.StopRequested:
			x.Actions = append(x.Actions, "seriesDecision", "return") // the request is answered before release
		case st == ExSubmitted && x.Role == RoleMain:
			// 1-tur: the task is taken off control as a whole (the card's "release").
			x.Actions = append(x.Actions, "return")
		case st == ExSubmitted:
			x.Actions = append(x.Actions, "release", "return")
		}
		if !done && st != ExReleased {
			x.Actions = append(x.Actions, "replace")
		}
		if !done && x.Role == RoleCo {
			x.Actions = append(x.Actions, "makeMain") // 1-tur: a co-executor becomes the main one (FR-013)
		}
	}
}
