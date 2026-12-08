// Package access decides who sees which tasks. Every read path — list, card, files,
// export, dashboard, search — builds its query through this package, so the rule lives
// in one place and is enforced by the database, not by hiding buttons (BR-060).
package access

import (
	"fmt"
	"strings"

	"edo-backend/internal/auth"
)

// TaskCondition returns a SQL condition on the task row aliased as alias that is true for
// the tasks p may see. Its parameters are appended to args.
//
//	Executor (anyone named on the task) — that task, also after being replaced (history).
//	Task giver  — all tasks; with a scope unit: own tasks and tasks with an executor in the scope.
//	Head        — all tasks without a scope (Rais); with a scope unit: tasks with at least one
//	              executor in that unit, below it, or in an organisation it curates (BR-057, BR-058).
//	Administrator — nothing through this role (BR-059).
//
// A closed task stays with the unit the executor had when released (BR-064).
func TaskCondition(p *auth.Principal, alias string, args *[]any) string {
	if p == nil {
		return "false"
	}
	add := func(v any) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d", len(*args))
	}
	inScope := func(scope int64) string {
		return fmt.Sprintf(`exists (select 1 from task_executor ax
		         where ax.task_id = %s.id and ax.removed_at is null
		           and edo_unit_in_scope(coalesce(ax.unit_id_at_close, edo_employee_unit(ax.employee_id)), %s))`,
			alias, add(scope))
	}

	for _, r := range p.Roles {
		if (r.Role == auth.RoleGiver || r.Role == auth.RoleHead) && r.ScopeUnitID == nil {
			return "true"
		}
	}
	me := add(p.EmployeeID)
	conds := []string{fmt.Sprintf(
		`exists (select 1 from task_executor ax where ax.task_id = %s.id and ax.employee_id = %s)`, alias, me)}
	giverScoped := false
	for _, r := range p.Roles {
		switch {
		case r.Role == auth.RoleHead && r.ScopeUnitID != nil:
			conds = append(conds, inScope(*r.ScopeUnitID))
		case r.Role == auth.RoleGiver && r.ScopeUnitID != nil:
			giverScoped = true
			conds = append(conds, inScope(*r.ScopeUnitID))
		}
	}
	if giverScoped {
		conds = append(conds, fmt.Sprintf(`%s.giver_id = %s`, alias, me))
	}
	return "(" + strings.Join(conds, "\n or ") + ")"
}

// ExecutorInView returns a SQL condition on one executor of a visible task: may p see that
// executor in breakdowns by person or unit (dashboard, svod)? A task can be visible because
// one executor is in the reader's vertical; the other executors' units and figures belong
// to other verticals and are not shown (BR-057, FR-038).
//
//	Unscoped giver or head (Rais) — every executor.
//	Scoped head or giver — executors whose unit is in the scope; a scoped giver also every
//	                       executor of a task they gave.
//	Anyone — themselves.
//
// taskAlias is the task row, empExpr the executor's employee id, unitExpr their unit for
// this task (where they were at release, else where they work now — BR-064).
func ExecutorInView(p *auth.Principal, taskAlias, empExpr, unitExpr string, args *[]any) string {
	if p == nil {
		return "false"
	}
	add := func(v any) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d", len(*args))
	}
	for _, r := range p.Roles {
		if (r.Role == auth.RoleGiver || r.Role == auth.RoleHead) && r.ScopeUnitID == nil {
			return "true"
		}
	}
	me := add(p.EmployeeID)
	conds := []string{fmt.Sprintf("%s = %s", empExpr, me)}
	for _, r := range p.Roles {
		if (r.Role == auth.RoleGiver || r.Role == auth.RoleHead) && r.ScopeUnitID != nil {
			conds = append(conds, fmt.Sprintf("edo_unit_in_scope(%s, %s)", unitExpr, add(*r.ScopeUnitID)))
			if r.Role == auth.RoleGiver {
				conds = append(conds, fmt.Sprintf("%s.giver_id = %s", taskAlias, me))
			}
		}
	}
	return "(" + strings.Join(conds, " or ") + ")"
}

// EmployeeInView returns a SQL condition on an employee, whether or not they have tasks:
// may p see that person (and their unit) in breakdowns by person or unit? It is
// ExecutorInView without the task: unscoped giver or head (Rais) — everyone; scoped head
// or giver — people whose unit is in the scope; anyone — themselves.
func EmployeeInView(p *auth.Principal, empExpr, unitExpr string, args *[]any) string {
	if p == nil {
		return "false"
	}
	add := func(v any) string {
		*args = append(*args, v)
		return fmt.Sprintf("$%d", len(*args))
	}
	if Unscoped(p) {
		return "true"
	}
	conds := []string{fmt.Sprintf("%s = %s", empExpr, add(p.EmployeeID))}
	for _, r := range p.Roles {
		if (r.Role == auth.RoleGiver || r.Role == auth.RoleHead) && r.ScopeUnitID != nil {
			conds = append(conds, fmt.Sprintf("edo_unit_in_scope(%s, %s)", unitExpr, add(*r.ScopeUnitID)))
		}
	}
	return "(" + strings.Join(conds, " or ") + ")"
}

// UnitInView returns a SQL condition on a unit: may p see it in breakdowns by unit even
// when nobody in it has tasks? Unscoped giver or head — every unit; scoped head or
// giver — units in the scope; anyone else — none (their own unit shows through them).
func UnitInView(p *auth.Principal, unitExpr string, args *[]any) string {
	if p == nil {
		return "false"
	}
	if Unscoped(p) {
		return "true"
	}
	conds := []string{"false"}
	for _, r := range p.Roles {
		if (r.Role == auth.RoleGiver || r.Role == auth.RoleHead) && r.ScopeUnitID != nil {
			*args = append(*args, *r.ScopeUnitID)
			conds = append(conds, fmt.Sprintf("edo_unit_in_scope(%s, $%d)", unitExpr, len(*args)))
		}
	}
	return "(" + strings.Join(conds, " or ") + ")"
}

// Unscoped reports whether p is a giver or head without a scope unit (Rais): they see everything.
func Unscoped(p *auth.Principal) bool {
	for _, r := range p.Roles {
		if (r.Role == auth.RoleGiver || r.Role == auth.RoleHead) && r.ScopeUnitID == nil {
			return true
		}
	}
	return false
}

// CanManage reports whether p acts as a task giver. Until the rule on givers acting on
// each other's tasks is decided, any giver who can see a task may manage it.
func CanManage(p *auth.Principal) bool { return p.HasRole(auth.RoleGiver) }
