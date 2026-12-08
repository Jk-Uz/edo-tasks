package auth

// Roles from urban.uz. The SSO administrator gives a person EDO roles in user-api; at sign-in
// they are copied into role_assignment, because pickers, the dashboard, the background jobs
// and the executor checks all read roles from there.
//
//	EDO_ADMIN            → ADMIN
//	EDO_NAZORATCHI       → GIVER                          (CONTROLLER in the staff form)
//	EDO_RAIS_ORINBOSARI  → EXECUTOR + HEAD of their bo'lim (DEPUTY)
//	EDO_IJROCHI          → EXECUTOR
//
// A person may hold several of them at once (say, nazoratchi and ijrochi): every EDO role of
// the account is copied. An account with no EDO role leaves the roles set in EDO as they are,
// and the staff form may change them again.

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/db"
	"edo-backend/internal/history"
)

// RoleSourceUrban marks, in employee.role_source, a role taken from the urban.uz account.
const RoleSourceUrban = "URBAN"

// The user roles of the staff form (org.UserAdmin … org.UserExecutor; org imports auth).
const (
	userAdmin      = "ADMIN"
	userController = "CONTROLLER"
	userDeputy     = "DEPUTY"
	userExecutor   = "EXECUTOR"
)

// UrbanRoleCodes are the role codes the SSO administrator creates in user-api, strongest first.
var UrbanRoleCodes = []struct{ Code, Role string }{
	{"EDO_ADMIN", userAdmin},
	{"EDO_NAZORATCHI", userController},
	{"EDO_RAIS_ORINBOSARI", userDeputy},
	{"EDO_IJROCHI", userExecutor},
}

// urbanRoles is the account's role list. user-api sends role codes as strings; an object with
// a code or name is accepted too, so a change of shape there does not sign everyone out.
type urbanRoles []string

func (r *urbanRoles) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		*r = nil // not a list: no roles, but the account itself is still good
		return nil
	}
	out := make(urbanRoles, 0, len(raw))
	for _, item := range raw {
		var s string
		if json.Unmarshal(item, &s) == nil {
			out = append(out, s)
			continue
		}
		var o struct{ Code, Name, Role, Authority string }
		if json.Unmarshal(item, &o) == nil {
			for _, v := range []string{o.Code, o.Name, o.Role, o.Authority} {
				if v != "" {
					out = append(out, v)
					break
				}
			}
		}
	}
	*r = out
	return nil
}

// edoRoles lists the EDO user roles of the account, strongest first; empty when it has none.
// A deputy executes anyway, so EXECUTOR is left out next to DEPUTY (as in the staff form).
func (r urbanRoles) edoRoles() []string {
	have := map[string]bool{}
	for _, c := range r {
		c = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(c)), "ROLE_")
		for _, m := range UrbanRoleCodes {
			if c == m.Code {
				have[m.Role] = true
			}
		}
	}
	if have[userDeputy] {
		delete(have, userExecutor)
	}
	var out []string
	for _, m := range UrbanRoleCodes {
		if have[m.Role] {
			out = append(out, m.Role)
		}
	}
	return out
}

type roleRow struct {
	role  string
	scope *int64
}

func (r roleRow) key() string {
	if r.scope == nil {
		return r.role
	}
	return r.role + ":" + strconv.FormatInt(*r.scope, 10)
}

// rowsFor gives the role_assignment rows of a set of user roles; a deputy heads unit.
func rowsFor(roles []string, unit *int64) []roleRow {
	var rows []roleRow
	executor := false
	for _, r := range roles {
		switch r {
		case userAdmin:
			rows = append(rows, roleRow{"ADMIN", nil})
		case userController:
			rows = append(rows, roleRow{"GIVER", nil})
		case userDeputy:
			if unit != nil {
				rows = append(rows, roleRow{"HEAD", unit})
			}
			executor = true
		case userExecutor:
			executor = true
		}
	}
	if executor {
		rows = append(rows, roleRow{"EXECUTOR", nil})
	}
	return rows
}

// userRolesOf names the rows as user roles, strongest first (DEPUTY covers EXECUTOR).
func userRolesOf(rows []roleRow) []string {
	have := map[string]bool{}
	for _, r := range rows {
		have[r.role] = true
	}
	var out []string
	for _, m := range []struct{ row, role string }{{"ADMIN", userAdmin}, {"GIVER", userController}, {"HEAD", userDeputy}, {"EXECUTOR", userExecutor}} {
		if have[m.row] && !(m.row == "EXECUTOR" && have["HEAD"]) {
			out = append(out, m.role)
		}
	}
	return out
}

func sameRows(a, b []roleRow) bool {
	if len(a) != len(b) {
		return false
	}
	keys := map[string]int{}
	for _, r := range a {
		keys[r.key()]++
	}
	for _, r := range b {
		if keys[r.key()] == 0 {
			return false
		}
		keys[r.key()]--
	}
	return true
}

func hasRow(rows []roleRow, role string) bool {
	for _, r := range rows {
		if r.role == role {
			return true
		}
	}
	return false
}

// syncUrbanRole brings the person's roles in line with their urban.uz account. It runs when
// the account is fetched from user-api (not on every request), and changes nothing when the
// roles already match.
func (s *Service) syncUrbanRole(ctx context.Context, employeeID int64, account urbanRoles) error {
	want := account.edoRoles()
	var from []string
	changed := false
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var source *string
		var unit *int64
		if err := tx.QueryRow(ctx,
			`select p.role_source,
			        (select unit_id from employment w where w.employee_id = p.id and w.is_primary and w.end_date is null)
			   from employee p where p.id = $1`, employeeID).Scan(&source, &unit); err != nil {
			return err
		}
		if len(want) == 0 {
			// No EDO role in the SSO: the roles set in EDO stay, and EDO may change them again.
			if source != nil {
				_, err := tx.Exec(ctx, `update employee set role_source = null, updated_at = now() where id = $1`, employeeID)
				return err
			}
			return nil
		}
		rows, err := tx.Query(ctx,
			`select role, scope_unit_id from role_assignment
			  where employee_id = $1
			    and (valid_from is null or valid_from <= edo_today())
			    and (valid_to is null or valid_to >= edo_today())`, employeeID)
		if err != nil {
			return err
		}
		current, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (roleRow, error) {
			var x roleRow
			return x, r.Scan(&x.role, &x.scope)
		})
		if err != nil {
			return err
		}
		from = userRolesOf(current)
		if slices.Contains(want, userDeputy) && unit == nil {
			slog.WarnContext(ctx, "urban sso deputy without a bo'lim: not head of any unit", "employee", employeeID)
		}
		target := rowsFor(want, unit) // a deputy heads their own bo'lim; after a move the scope follows
		if sameRows(current, target) {
			if source == nil || *source != RoleSourceUrban {
				_, err := tx.Exec(ctx, `update employee set role_source = $2, updated_at = now() where id = $1`, employeeID, RoleSourceUrban)
				return err
			}
			return nil
		}

		// The same structure lock the staff form takes, so the two never interleave.
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('edo.org.structure'))`); err != nil {
			return err
		}
		wantAdmin := slices.Contains(want, userAdmin)
		if hasRow(current, "ADMIN") && !wantAdmin {
			var others int
			if err := tx.QueryRow(ctx,
				`select count(distinct r.employee_id)
				   from role_assignment r join employee p on p.id = r.employee_id
				  where r.role = 'ADMIN' and p.status = 'ACTIVE' and p.id <> $1
				    and (r.valid_from is null or r.valid_from <= edo_today())
				    and (r.valid_to is null or r.valid_to >= edo_today())`, employeeID).Scan(&others); err != nil {
				return err
			}
			if others == 0 {
				slog.WarnContext(ctx, "urban sso roles not applied: the last administrator", "employee", employeeID, "roles", want)
				return nil
			}
		}

		if _, err := tx.Exec(ctx, `delete from role_assignment where employee_id = $1`, employeeID); err != nil {
			return err
		}
		for _, r := range target {
			if _, err := tx.Exec(ctx,
				`insert into role_assignment (employee_id, role, scope_unit_id) values ($1, $2, $3)`,
				employeeID, r.role, r.scope); err != nil {
				return err
			}
		}
		if !wantAdmin {
			// Only administrators sign in with a password, and only they keep a login of their own.
			if _, err := tx.Exec(ctx,
				`update employee e set password_hash = null,
				        login = case when e.pinfl is not null and not exists (select 1 from employee o where o.login = e.pinfl and o.id <> e.id)
				                     then e.pinfl else e.login end
				  where e.id = $1`, employeeID); err != nil {
				return err
			}
		}
		if hasRow(current, "EXECUTOR") && !hasRow(target, "EXECUTOR") {
			// They no longer do tasks: the givers of their open tasks are asked to reassign them.
			if _, err := tx.Exec(ctx,
				`with flagged as (
				     update task set needs_reassign = true
				      where completed_at is null and not needs_reassign
				        and id in (select task_id from task_executor
				                    where employee_id = $1 and removed_at is null and status is distinct from 'RELEASED')
				  returning id, giver_id, number)
				 insert into notification (recipient_id, type, task_id, payload)
				 select f.giver_id, 'NTF-13', f.id,
				        jsonb_build_object('number', f.number, 'employee', (select full_name from employee where id = $1))
				   from flagged f`, employeeID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `update employee set role_source = $2, updated_at = now() where id = $1`, employeeID, RoleSourceUrban); err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err != nil {
		return err
	}
	if changed {
		details := map[string]any{"role": want[0], "roles": want, "source": UrbanProviderCode, "from": from}
		s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionOrgChanged,
			ObjectType: "employee", ObjectID: strconv.FormatInt(employeeID, 10), Details: details})
	}
	return nil
}
