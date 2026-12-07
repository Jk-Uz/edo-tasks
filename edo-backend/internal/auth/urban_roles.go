package auth

// Roles from urban.uz. The SSO administrator gives a person one of the EDO roles in user-api;
// at sign-in the role is copied into role_assignment, because pickers, the dashboard, the
// background jobs and the executor checks all read roles from there.
//
//	EDO_ADMIN            → ADMIN
//	EDO_NAZORATCHI       → GIVER                          (CONTROLLER in the staff form)
//	EDO_RAIS_ORINBOSARI  → EXECUTOR + HEAD of their bo'lim (DEPUTY)
//	EDO_IJROCHI          → EXECUTOR
//
// With several EDO roles the strongest wins (in the order above). An account with no EDO role
// leaves the role set in EDO as it is, and the staff form may change it again.

import (
	"context"
	"encoding/json"
	"log/slog"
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

// edoRole picks the EDO user role from the account's roles; "" when it has none of them.
func (r urbanRoles) edoRole() string {
	for _, m := range UrbanRoleCodes {
		for _, c := range r {
			c = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(c)), "ROLE_")
			if c == m.Code {
				return m.Role
			}
		}
	}
	return ""
}

// currentUserRole is org's userRoleExpr: the strongest role valid today.
const currentUserRole = `(select case when bool_or(r.role = 'ADMIN') then 'ADMIN'
                                     when bool_or(r.role = 'GIVER') then 'CONTROLLER'
                                     when bool_or(r.role = 'HEAD') then 'DEPUTY'
                                     when bool_or(r.role = 'EXECUTOR') then 'EXECUTOR' end
                           from role_assignment r where r.employee_id = p.id
                            and (r.valid_from is null or r.valid_from <= edo_today())
                            and (r.valid_to is null or r.valid_to >= edo_today()))`

// syncUrbanRole brings the person's role in line with their urban.uz account. It runs when
// the account is fetched from user-api (not on every request), and changes nothing when the
// role already matches.
func (s *Service) syncUrbanRole(ctx context.Context, employeeID int64, roles urbanRoles) error {
	want := roles.edoRole()
	var from *string
	changed := false
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var source *string
		var unit *int64
		if err := tx.QueryRow(ctx,
			`select p.role_source, `+currentUserRole+`,
			        (select unit_id from employment w where w.employee_id = p.id and w.is_primary and w.end_date is null)
			   from employee p where p.id = $1`, employeeID).Scan(&source, &from, &unit); err != nil {
			return err
		}
		if want == "" {
			// No EDO role in the SSO: the role set in EDO stays, and EDO may change it again.
			if source != nil {
				_, err := tx.Exec(ctx, `update employee set role_source = null, updated_at = now() where id = $1`, employeeID)
				return err
			}
			return nil
		}
		sameScope := true
		if want == userDeputy && from != nil && *from == userDeputy {
			// A deputy heads their own bo'lim; after a move the scope follows.
			if err := tx.QueryRow(ctx,
				`select exists (select 1 from role_assignment where employee_id = $1 and role = 'HEAD' and scope_unit_id is not distinct from $2)`,
				employeeID, unit).Scan(&sameScope); err != nil {
				return err
			}
		}
		if from != nil && *from == want && sameScope {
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
		if from != nil && *from == userAdmin {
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
				slog.WarnContext(ctx, "urban sso role not applied: the last administrator", "employee", employeeID, "role", want)
				return nil
			}
		}

		type row struct {
			role  string
			scope *int64
		}
		var rows []row
		switch want {
		case userAdmin:
			rows = []row{{"ADMIN", nil}}
		case userController:
			rows = []row{{"GIVER", nil}}
		case userDeputy:
			rows = []row{{"EXECUTOR", nil}}
			if unit != nil {
				rows = append(rows, row{"HEAD", unit})
			} else {
				slog.WarnContext(ctx, "urban sso deputy without a bo'lim: executor only", "employee", employeeID)
			}
		case userExecutor:
			rows = []row{{"EXECUTOR", nil}}
		}
		if _, err := tx.Exec(ctx, `delete from role_assignment where employee_id = $1`, employeeID); err != nil {
			return err
		}
		for _, r := range rows {
			if _, err := tx.Exec(ctx,
				`insert into role_assignment (employee_id, role, scope_unit_id) values ($1, $2, $3)`,
				employeeID, r.role, r.scope); err != nil {
				return err
			}
		}
		if want != userAdmin {
			// Only administrators sign in with a password, and only they keep a login of their own.
			if _, err := tx.Exec(ctx,
				`update employee e set password_hash = null,
				        login = case when e.pinfl is not null and not exists (select 1 from employee o where o.login = e.pinfl and o.id <> e.id)
				                     then e.pinfl else e.login end
				  where e.id = $1`, employeeID); err != nil {
				return err
			}
		}
		if (want == userAdmin || want == userController) && (from == nil || (*from != userAdmin && *from != userController)) {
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
		details := map[string]any{"role": want, "source": UrbanProviderCode}
		if from != nil {
			details["from"] = *from
		}
		s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionOrgChanged,
			ObjectType: "employee", ObjectID: strconv.FormatInt(employeeID, 10), Details: details})
	}
	return nil
}
