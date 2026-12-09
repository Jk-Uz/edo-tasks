package org

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/db"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

var (
	pinflRe = regexp.MustCompile(`^[0-9]{14}$`)
	digitRe = regexp.MustCompile(`^[0-9]+$`)
)

const minPassword = 10

// The four roles a person is given in the interface (docs/employee-roles-spec.md §3). Each
// is stored as the system roles that the access rules check:
//
//	ADMIN      — ADMIN
//	CONTROLLER — GIVER (nazoratchi: gives tasks, sees all of them, never executes)
//	DEPUTY     — EXECUTOR + HEAD scoped to the person's own unit (rais o'rinbosari)
//	EXECUTOR   — EXECUTOR (ijrochi)
const (
	UserAdmin      = "ADMIN"
	UserController = "CONTROLLER"
	UserDeputy     = "DEPUTY"
	UserExecutor   = "EXECUTOR"
)

func validUserRole(r string) bool {
	return r == UserAdmin || r == UserController || r == UserDeputy || r == UserExecutor
}

// userRoleOrder is the precedence of the roles, strongest first.
var userRoleOrder = []string{UserAdmin, UserController, UserDeputy, UserExecutor}

// normalizeUserRoles checks a set of roles a person holds together and puts it in canonical
// form: no repeats, strongest first, and EXECUTOR left out next to DEPUTY (a deputy executes
// anyway). The set must not be empty.
func normalizeUserRoles(in []string) ([]string, error) {
	seen := map[string]bool{}
	for _, r := range in {
		if !validUserRole(r) {
			return nil, httpx.Invalid("role must be ADMIN, CONTROLLER, DEPUTY or EXECUTOR")
		}
		seen[r] = true
	}
	if len(seen) == 0 {
		return nil, httpx.Invalid("userRoles must have at least one role")
	}
	if seen[UserDeputy] {
		delete(seen, UserExecutor)
	}
	out := make([]string, 0, len(seen))
	for _, r := range userRoleOrder {
		if seen[r] {
			out = append(out, r)
		}
	}
	return out, nil
}

func hasRole(roles []string, r string) bool { return slices.Contains(roles, r) }

// canExecute: the roles let the person be given tasks.
func canExecute(roles []string) bool {
	return hasRole(roles, UserDeputy) || hasRole(roles, UserExecutor)
}

// validNow is a condition on role_assignment r: valid today.
const validNow = `(r.valid_from is null or r.valid_from <= edo_today()) and (r.valid_to is null or r.valid_to >= edo_today())`

// userRoleExpr derives the interface role of employee p from their role rows.
const userRoleExpr = `(select case when bool_or(r.role = 'ADMIN') then 'ADMIN'
                                   when bool_or(r.role = 'GIVER') then 'CONTROLLER'
                                   when bool_or(r.role = 'HEAD') then 'DEPUTY'
                                   when bool_or(r.role = 'EXECUTOR') then 'EXECUTOR' end
                         from role_assignment r where r.employee_id = p.id and ` + validNow + `)`

// userRolesExpr lists every interface role employee p holds, strongest first, in the
// canonical form of normalizeUserRoles (a deputy is not also listed as an executor).
const userRolesExpr = `(select array_remove(array[
                            case when bool_or(r.role = 'ADMIN') then 'ADMIN' end,
                            case when bool_or(r.role = 'GIVER') then 'CONTROLLER' end,
                            case when bool_or(r.role = 'HEAD') then 'DEPUTY' end,
                            case when bool_or(r.role = 'EXECUTOR') and not coalesce(bool_or(r.role = 'HEAD'), false) then 'EXECUTOR' end
                          ]::text[], null)
                         from role_assignment r where r.employee_id = p.id and ` + validNow + `)`

type Employee struct {
	ID       int64   `json:"id"`
	FullName string  `json:"fullName"`
	Login    string  `json:"login"`
	Email    *string `json:"email"`
	Phone    *string `json:"phone"`
	PINFL    *string `json:"pinfl"`
	Locale   string  `json:"locale"`
	Status   string  `json:"status"` // ACTIVE | LEFT
	// HasPassword: the person can sign in with login and password (administrators only).
	HasPassword bool `json:"hasPassword"`
	// Primary workplace, if any, and the block it belongs to (the unit itself for a block).
	UnitID    *int64  `json:"unitId"`
	UnitName  *string `json:"unitName"`
	BlockID   *int64  `json:"blockId"`
	BlockName *string `json:"blockName"`
	// Role: the strongest of UserRoles (ADMIN > CONTROLLER > DEPUTY > EXECUTOR), or null for a
	// person with no role.
	Role *string `json:"role"`
	// UserRoles: every role the person holds, strongest first; [] for a person with no role.
	UserRoles []string `json:"userRoles"`
	// RoleSource: "URBAN" when the role comes from the person's urban.uz account (EDO_* roles,
	// copied at sign-in) and cannot be changed here; null when it is set in EDO.
	RoleSource *string `json:"roleSource"`
}

// EmployeeInput is the add/edit form: required on create except the phone (and the name
// when the population register gives it); optional on update.
type EmployeeInput struct {
	FullName *string `json:"fullName"`
	// Phone is optional; "" (or only spaces) means no phone, and on update clears it.
	Phone *string `json:"phone"`
	PINFL *string `json:"pinfl"`
	// UserRoles: the roles the person holds together. Role, a single role, is still accepted
	// and means [Role]; when both are sent, UserRoles wins.
	Role      *string   `json:"role"`
	UserRoles *[]string `json:"userRoles"`
	UnitID    *int64    `json:"unitId"`

	clearPhone bool // a blank phone was sent: store none
}

type Employment struct {
	ID        int64   `json:"id"`
	UnitID    int64   `json:"unitId"`
	UnitName  string  `json:"unitName"`
	StartDate string  `json:"startDate"`
	EndDate   *string `json:"endDate"`
	IsPrimary bool    `json:"isPrimary"`
}

type RoleAssignment struct {
	ID          int64   `json:"id"`
	Role        string  `json:"role"`
	ScopeUnitID *int64  `json:"scopeUnitId"`
	ScopeName   *string `json:"scopeName"`
	ValidFrom   *string `json:"validFrom"`
	ValidTo     *string `json:"validTo"`
}

type Identity struct {
	ID              int64  `json:"id"`
	ProviderID      int64  `json:"providerId"`
	ProviderCode    string `json:"providerCode"`
	ExternalSubject string `json:"externalSubject"`
}

type EmployeeDetail struct {
	*Employee
	Employments []Employment     `json:"employments"`
	Roles       []RoleAssignment `json:"roles"`
	Identities  []Identity       `json:"identities"`
}

// A workplace is current from its start date to its end date inclusive. A transfer
// dated in the future therefore changes nothing — unit, visibility, pickers — until that day.

// employeeSelect takes the language as $1.
const employeeSelect = `
select p.id, p.full_name, p.login, p.email, p.phone, p.pinfl, p.locale, p.status, p.password_hash is not null,
       w.unit_id, coalesce(nullif(u.name ->> $1, ''), u.name ->> 'uz'),
       b.id, coalesce(nullif(b.name ->> $1, ''), b.name ->> 'uz'),
       ` + userRoleExpr + `, ` + userRolesExpr + `, p.role_source
  from employee p
  left join employment w on w.employee_id = p.id and w.is_primary and w.start_date <= edo_today() and (w.end_date is null or w.end_date >= edo_today())
  left join org_unit u on u.id = w.unit_id
  left join lateral (select b.* from org_unit_closure c join org_unit b on b.id = c.ancestor_id
                      where c.descendant_id = w.unit_id and b.parent_id is null limit 1) b on true`

func scanEmployee(row pgx.Row) (*Employee, error) {
	e := &Employee{}
	err := row.Scan(&e.ID, &e.FullName, &e.Login, &e.Email, &e.Phone, &e.PINFL, &e.Locale, &e.Status, &e.HasPassword,
		&e.UnitID, &e.UnitName, &e.BlockID, &e.BlockName, &e.Role, &e.UserRoles, &e.RoleSource)
	return e, err
}

// EmployeeFilter narrows the employee list. UnitID includes every unit below it.
type EmployeeFilter struct {
	Query  string
	UnitID int64
	Status string // "" or ACTIVE: the list never shows people who left
	Role   string // "" or one of the four roles
	// Executors: only people who can be given tasks (ijrochi and rais o'rinbosari).
	Executors bool
}

func (s *Service) Employees(ctx context.Context, f EmployeeFilter, lang string, page, size int) ([]*Employee, int64, error) {
	// A dismissed person is gone from the list: the record stays only so that old tasks and
	// history keep their name (BR-085), and is opened from there by id.
	if f.Status != "" && f.Status != "ACTIVE" {
		return nil, 0, httpx.Invalid("status must be ACTIVE; people who left are not listed")
	}
	if f.Role != "" && !validUserRole(f.Role) {
		return nil, 0, httpx.Invalid("role must be ADMIN, CONTROLLER, DEPUTY or EXECUTOR")
	}
	var total int64
	where, args := employeeWhere(f, nil)
	if err := s.pool.QueryRow(ctx, `select count(*) from employee p`+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	// The list also takes the language, as $1.
	where, args = employeeWhere(f, []any{lang})
	args = append(args, size, page*size)
	rows, err := s.pool.Query(ctx, employeeSelect+where+fmt.Sprintf(` order by p.full_name, p.id limit $%d offset $%d`, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Employee, error) { return scanEmployee(r) })
	return list, total, err
}

// executorCond: employee p may be given tasks.
const executorCond = `exists (select 1 from role_assignment r where r.employee_id = p.id and r.role = 'EXECUTOR' and ` + validNow + `)`

// employeeWhere builds the filter; its parameters follow those already in args.
func employeeWhere(f EmployeeFilter, args []any) (string, []any) {
	add := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	conds := []string{"p.status = 'ACTIVE'"}
	if f.Role != "" {
		conds = append(conds, add(f.Role)+"::text = any("+userRolesExpr+"::text[])")
	}
	if f.Executors {
		conds = append(conds, executorCond)
	}
	if f.UnitID != 0 {
		conds = append(conds, `exists (select 1 from employment e join org_unit_closure c on c.descendant_id = e.unit_id
			where e.employee_id = p.id and e.start_date <= edo_today() and (e.end_date is null or e.end_date >= edo_today()) and c.ancestor_id = `+add(f.UnitID)+`)`)
	}
	// Every word must match something about the person: name, phone, PINFL, or the name of
	// the unit (or its block) of a current workplace, in any language (FR-004).
	escape := strings.NewReplacer(`\`, `\`, `%`, `\%`, `_`, `\_`) // a literal, not a pattern
	for i, word := range strings.Fields(f.Query) {
		if i == 5 {
			break
		}
		w := add(escape.Replace(word))
		// pg_c_utf8 folds case for every alphabet (Cyrillic, Uzbek letters), whatever locale
		// the database was created with; a "C" database would otherwise fold only A–Z.
		like := `collate "pg_c_utf8" ilike '%' || ` + w + ` || '%'`
		named := func(col string) string {
			return `exists (select 1 from jsonb_each_text(` + col + `) nv where nv.value ` + like + `)`
		}
		conds = append(conds, `(p.full_name `+like+` or p.login `+like+` or p.phone `+like+` or p.pinfl = `+w+`
			or exists (select 1 from employment e
			             join org_unit_closure c2 on c2.descendant_id = e.unit_id
			             join org_unit u2 on u2.id = c2.ancestor_id
			            where e.employee_id = p.id and e.start_date <= edo_today() and (e.end_date is null or e.end_date >= edo_today())
			              and `+named("u2.name")+`))`)
	}
	return " where " + strings.Join(conds, " and "), args
}

// Employee returns one person with workplaces (current and past), roles and linked accounts.
func (s *Service) Employee(ctx context.Context, id int64, lang string) (*EmployeeDetail, error) {
	e, err := scanEmployee(s.pool.QueryRow(ctx, employeeSelect+` where p.id = $2`, lang, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, err
	}
	d := &EmployeeDetail{Employee: e}

	rows, err := s.pool.Query(ctx,
		`select w.id, w.unit_id, coalesce(nullif(u.name ->> $1, ''), u.name ->> 'uz'),
		        to_char(w.start_date, 'YYYY-MM-DD'), to_char(w.end_date, 'YYYY-MM-DD'), w.is_primary
		   from employment w join org_unit u on u.id = w.unit_id
		  where w.employee_id = $2 order by w.end_date nulls first, w.start_date desc, w.id desc`, lang, id)
	if err != nil {
		return nil, err
	}
	if d.Employments, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (w Employment, err error) {
		err = r.Scan(&w.ID, &w.UnitID, &w.UnitName, &w.StartDate, &w.EndDate, &w.IsPrimary)
		return
	}); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx,
		`select r.id, r.role, r.scope_unit_id, coalesce(nullif(u.name ->> $1, ''), u.name ->> 'uz'),
		        to_char(r.valid_from, 'YYYY-MM-DD'), to_char(r.valid_to, 'YYYY-MM-DD')
		   from role_assignment r left join org_unit u on u.id = r.scope_unit_id
		  where r.employee_id = $2 order by r.role, r.id`, lang, id)
	if err != nil {
		return nil, err
	}
	if d.Roles, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (a RoleAssignment, err error) {
		err = r.Scan(&a.ID, &a.Role, &a.ScopeUnitID, &a.ScopeName, &a.ValidFrom, &a.ValidTo)
		return
	}); err != nil {
		return nil, err
	}

	rows, err = s.pool.Query(ctx,
		`select i.id, i.provider_id, a.code, i.external_subject
		   from employee_identity i join auth_provider a on a.id = i.provider_id
		  where i.employee_id = $1 order by i.id`, id)
	if err != nil {
		return nil, err
	}
	d.Identities, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (i Identity, err error) {
		err = r.Scan(&i.ID, &i.ProviderID, &i.ProviderCode, &i.ExternalSubject)
		return
	})
	return d, err
}

// NormalizePhone turns what was typed into +998XXXXXXXXX: spaces, '-', '(' and ')' are
// dropped, and 998XXXXXXXXX or a bare 9-digit number get the country code.
func NormalizePhone(in string) (string, error) {
	p := strings.NewReplacer(" ", "", "-", "", "(", "", ")", "", " ", "").Replace(strings.TrimSpace(in))
	p = strings.TrimPrefix(p, "+")
	switch {
	case len(p) == 9 && digitRe.MatchString(p):
		p = "998" + p
	case len(p) == 12 && strings.HasPrefix(p, "998") && digitRe.MatchString(p):
	default:
		return "", httpx.Invalid("phone must be +998 and 9 digits")
	}
	return "+" + p, nil
}

// checkEmployeeFields validates and normalises the fields that are present.
func checkEmployeeFields(in *EmployeeInput) error {
	if in.FullName != nil {
		n := strings.TrimSpace(*in.FullName)
		if n == "" || utf8.RuneCountInString(n) > 200 {
			return httpx.Invalid("fullName: 1–200 characters")
		}
		in.FullName = &n
	}
	if in.Phone != nil && strings.TrimSpace(*in.Phone) == "" {
		in.Phone, in.clearPhone = nil, true
	}
	if in.Phone != nil {
		p, err := NormalizePhone(*in.Phone)
		if err != nil {
			return err
		}
		in.Phone = &p
	}
	if in.PINFL != nil {
		p := strings.TrimSpace(*in.PINFL)
		if p == "" {
			return httpx.Invalid("pinfl is required")
		}
		if !pinflRe.MatchString(p) {
			return httpx.Invalid("pinfl must be 14 digits")
		}
		in.PINFL = &p
	}
	switch {
	case in.UserRoles != nil:
		roles, err := normalizeUserRoles(*in.UserRoles)
		if err != nil {
			return err
		}
		in.UserRoles = &roles
	case in.Role != nil:
		if !validUserRole(*in.Role) {
			return httpx.Invalid("role must be ADMIN, CONTROLLER, DEPUTY or EXECUTOR")
		}
		in.UserRoles = &[]string{*in.Role}
	}
	return nil
}

func checkPassword(p string) error {
	if utf8.RuneCountInString(p) < minPassword || len(p) > 200 {
		return httpx.Invalid("password must be at least %d characters", minPassword)
	}
	return nil
}

// uniqueEmployeeError turns a unique-index violation into a message naming the field.
func uniqueEmployeeError(err error) error {
	constraint, dup := httpx.IsUnique(err)
	if !dup {
		return err
	}
	switch constraint {
	case "employee_pinfl_uq":
		return httpx.Invalid("pinfl is already used by another employee")
	case "employee_login_uq", "employee_email_uq":
		return &response.AppError{Status: http.StatusBadRequest, Code: i18n.MsgCodeTaken}
	}
	return err
}

// checkUnit: the unit a person is placed in must be an active unit of the tree (block or bo'lim).
func checkUnit(ctx context.Context, tx pgx.Tx, unitID int64) error {
	var ok bool
	if err := tx.QueryRow(ctx,
		`select exists (select 1 from org_unit u join organization o on o.id = u.organization_id
		                 where u.id = $1 and u.active and o.active and o.parent_id is null)`, unitID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid("unitId: no such active unit")
	}
	return nil
}

// xodim is the built-in position every workplace carries now that positions are not shown.
func xodim(ctx context.Context, tx pgx.Tx) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `select id from job_position where code = 'XODIM'`).Scan(&id)
	return id, err
}

// setUserRoles replaces the person's role rows with those of roles; a deputy's HEAD scope is
// unitID. Someone who is not an administrator loses any password.
func setUserRoles(ctx context.Context, tx pgx.Tx, actor, employeeID int64, roles []string, unitID *int64) error {
	if _, err := tx.Exec(ctx, `delete from role_assignment where employee_id = $1`, employeeID); err != nil {
		return err
	}
	if !hasRole(roles, UserAdmin) {
		// Only administrators sign in with a password (docs/employee-roles-spec.md).
		if _, err := tx.Exec(ctx, `update employee set password_hash = null where id = $1`, employeeID); err != nil {
			return err
		}
	}
	type row struct {
		role  string
		scope *int64
	}
	var rows []row
	executor := false
	for _, r := range roles {
		switch r {
		case UserAdmin:
			rows = append(rows, row{"ADMIN", nil})
		case UserController:
			rows = append(rows, row{"GIVER", nil})
		case UserDeputy:
			if unitID == nil {
				return httpx.Invalid("unitId is required")
			}
			rows = append(rows, row{"HEAD", unitID})
			executor = true
		case UserExecutor:
			executor = true
		}
	}
	if executor {
		rows = append(rows, row{"EXECUTOR", nil})
	}
	for _, r := range rows {
		if _, err := tx.Exec(ctx,
			`insert into role_assignment (employee_id, role, scope_unit_id, created_by) values ($1, $2, $3, $4)`,
			employeeID, r.role, r.scope, actor); err != nil {
			return err
		}
	}
	return nil
}

// moveTo makes unitID the person's primary workplace from today. The previous one is closed
// yesterday and stays in the history; one that starts today or later is simply moved.
func moveTo(ctx context.Context, tx pgx.Tx, employeeID, unitID int64) error {
	pos, err := xodim(ctx, tx)
	if err != nil {
		return err
	}
	var curID int64
	var curUnit int64
	var startsToday bool
	err = tx.QueryRow(ctx,
		`select id, unit_id, start_date >= edo_today() from employment
		  where employee_id = $1 and is_primary and end_date is null`, employeeID).Scan(&curID, &curUnit, &startsToday)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case curUnit == unitID:
		return nil
	case startsToday:
		_, err = tx.Exec(ctx, `update employment set unit_id = $2, position_id = $3 where id = $1`, curID, unitID, pos)
		return err
	default:
		if _, err := tx.Exec(ctx, `update employment set end_date = edo_today() - 1 where id = $1`, curID); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx,
		`insert into employment (employee_id, unit_id, position_id, start_date, is_primary) values ($1, $2, $3, edo_today(), true)`,
		employeeID, unitID, pos)
	return err
}

// CreateEmployee registers a person with their bo'lim and role in one step. They sign in
// through urban.uz, which finds them by PINFL; the PINFL is also their (hidden) login.
func (s *Service) CreateEmployee(ctx context.Context, actor int64, lang string, in EmployeeInput) (*EmployeeDetail, error) {
	// With the population register the name comes from there, so the form need not send it.
	byReestr := s.reestr.Enabled()
	noName := in.FullName == nil && !byReestr
	if s.rolesFromUrban {
		// Roles come from urban.uz at sign-in; until then the person has none.
		in.Role, in.UserRoles = nil, nil
		if noName || in.PINFL == nil || in.UnitID == nil {
			return nil, httpx.Invalid("fullName, pinfl and unitId are required")
		}
	} else if noName || in.PINFL == nil || (in.Role == nil && in.UserRoles == nil) || in.UnitID == nil {
		return nil, httpx.Invalid("fullName, pinfl, role and unitId are required")
	}
	if byReestr {
		in.FullName = nil // the register's name replaces it; a sent one is not even checked
	}
	if err := checkEmployeeFields(&in); err != nil {
		return nil, err
	}
	if err := s.nameFromReestr(ctx, actor, &in); err != nil {
		return nil, err
	}
	var id int64
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		if err := checkUnit(ctx, tx, *in.UnitID); err != nil {
			return err
		}
		// The PINFL is also the login, so a taken PINFL is reported as such, not as a taken login.
		var taken bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from employee where pinfl = $1)`, *in.PINFL).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return httpx.Invalid("pinfl is already used by another employee")
		}
		if err := tx.QueryRow(ctx,
			`insert into employee (full_name, login, phone, pinfl) values ($1, $2, $3, $2) returning id`,
			*in.FullName, *in.PINFL, in.Phone).Scan(&id); err != nil {
			return uniqueEmployeeError(err)
		}
		if err := moveTo(ctx, tx, id, *in.UnitID); err != nil {
			return err
		}
		if in.UserRoles == nil {
			return nil
		}
		return setUserRoles(ctx, tx, actor, id, *in.UserRoles, in.UnitID)
	})
	if err != nil {
		return nil, err
	}
	details := map[string]any{"unitId": *in.UnitID}
	if in.UserRoles != nil {
		details["role"], details["roles"] = (*in.UserRoles)[0], *in.UserRoles
	}
	s.log(ctx, actor, "employee", id, "created", details)
	return s.Employee(ctx, id, lang)
}

// UpdateEmployee changes any of the form's fields. A new bo'lim is a transfer from today; a
// new role replaces the old one. Someone who can no longer execute leaves their open tasks
// flagged for the task giver to reassign, as on dismissal.
func (s *Service) UpdateEmployee(ctx context.Context, actor, id int64, lang string, in EmployeeInput) (*EmployeeDetail, error) {
	if s.rolesFromUrban {
		in.Role, in.UserRoles = nil, nil // changed in urban.uz only
	}
	if s.reestr.Enabled() {
		in.FullName = nil // the register's name replaces it; a sent one is not even checked
	}
	if err := checkEmployeeFields(&in); err != nil {
		return nil, err
	}
	if err := s.nameFromReestr(ctx, actor, &in); err != nil {
		return nil, err
	}
	changed := map[string]any{}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		var status string
		var roles []string
		var roleSource *string
		err := tx.QueryRow(ctx, `select p.status, `+userRolesExpr+`, p.role_source from employee p where p.id = $1 for update`, id).Scan(&status, &roles, &roleSource)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		var unit *int64
		if err := tx.QueryRow(ctx,
			`select (select unit_id from employment where employee_id = $1 and is_primary and end_date is null)`, id).Scan(&unit); err != nil {
			return err
		}
		newRoles, newUnit := roles, unit
		rolesChanged := false
		if in.UserRoles != nil && !slices.Equal(roles, *in.UserRoles) {
			if roleSource != nil {
				// The SSO administrator gives this person their roles in urban.uz.
				return httpx.Conflict("the role comes from urban.uz and is changed there")
			}
			newRoles, rolesChanged = *in.UserRoles, true
			changed["role"], changed["roles"] = newRoles[0], newRoles
		}
		if in.UnitID != nil && (unit == nil || *unit != *in.UnitID) {
			newUnit = in.UnitID
			changed["unitId"] = *in.UnitID
		}
		if (rolesChanged || changed["unitId"] != nil) && status != "ACTIVE" {
			return httpx.Conflict("the employee has left")
		}

		if in.FullName != nil || in.Phone != nil || in.clearPhone || in.PINFL != nil {
			// The login follows the PINFL, except for an administrator, who keeps theirs for the login form.
			keepLogin := hasRole(newRoles, UserAdmin)
			if _, err := tx.Exec(ctx,
				`update employee
				    set full_name = coalesce($2, full_name), pinfl = coalesce($4, pinfl),
				        phone = case when $6 then null else coalesce($3, phone) end,
				        login = case when $5 or $4::text is null then login else $4 end, updated_at = now()
				  where id = $1`, id, in.FullName, in.Phone, in.PINFL, keepLogin, in.clearPhone); err != nil {
				return uniqueEmployeeError(err)
			}
			for k, v := range map[string]*string{"fullName": in.FullName, "phone": in.Phone, "pinfl": in.PINFL} {
				if v != nil {
					changed[k] = true
				}
			}
			if in.clearPhone {
				changed["phone"] = true
			}
		}

		if changed["unitId"] != nil {
			if err := checkUnit(ctx, tx, *newUnit); err != nil {
				return err
			}
			if err := moveTo(ctx, tx, id, *newUnit); err != nil {
				return err
			}
		}
		if rolesChanged || (changed["unitId"] != nil && hasRole(newRoles, UserDeputy)) {
			if hasRole(roles, UserAdmin) && !hasRole(newRoles, UserAdmin) {
				left, err := activeAdmins(ctx, tx, 0, id)
				if err != nil {
					return err
				}
				if left == 0 {
					return &response.AppError{Status: http.StatusConflict, Code: i18n.MsgLastAdmin}
				}
			}
			if err := setUserRoles(ctx, tx, actor, id, newRoles, newUnit); err != nil {
				return err
			}
			if !canExecute(newRoles) {
				// No longer an executor: the givers of their open tasks are asked to reassign them.
				if _, err := flagOpenTasks(ctx, tx, id); err != nil {
					return err
				}
			}
			// An administrator signs in with a password and keeps a login of their own.
			if !hasRole(newRoles, UserAdmin) {
				if _, err := tx.Exec(ctx,
					`update employee set login = pinfl, updated_at = now() where id = $1 and pinfl is not null and login <> pinfl`, id); err != nil {
					return uniqueEmployeeError(err)
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "employee", id, "updated", changed)
	return s.Employee(ctx, id, lang)
}

// flagOpenTasks marks the open tasks where the person is a current executor for the task
// giver to reassign, and tells each giver (BR-065, NTF-13).
func flagOpenTasks(ctx context.Context, tx pgx.Tx, id int64) (int64, error) {
	tag, err := tx.Exec(ctx,
		`with flagged as (
		     update task set needs_reassign = true
		      where completed_at is null and not needs_reassign
		        and id in (select task_id from task_executor
		                    where employee_id = $1 and removed_at is null and status is distinct from 'RELEASED')
		  returning id, giver_id, number)
		 insert into notification (recipient_id, type, task_id, payload)
		 select f.giver_id, 'NTF-13', f.id,
		        jsonb_build_object('number', f.number, 'employee', (select full_name from employee where id = $1))
		   from flagged f`, id)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// SetPassword sets a new local password, clears a lock and ends the person's sessions.
// Only administrators sign in with a password; everyone else uses urban.uz.
func (s *Service) SetPassword(ctx context.Context, actor, id int64, password string) error {
	if err := checkPassword(password); err != nil {
		return err
	}
	hash, err := s.hash(password)
	if err != nil {
		return err
	}
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var roles []string
		err := tx.QueryRow(ctx, `select `+userRolesExpr+` from employee p where p.id = $1`, id).Scan(&roles)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if !hasRole(roles, UserAdmin) {
			return httpx.Conflict("only administrators have a password")
		}
		if _, err := tx.Exec(ctx,
			`update employee set password_hash = $2, failed_logins = 0, locked_until = null, updated_at = now() where id = $1`, id, hash); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update auth_session set revoked_at = now(), provider_token = null where employee_id = $1 and revoked_at is null`, id)
		return err
	})
	if err != nil {
		return err
	}
	s.log(ctx, actor, "employee", id, "password set", nil)
	return nil
}

// RevokeSessions signs the person out everywhere.
func (s *Service) RevokeSessions(ctx context.Context, actor, id int64) (int64, error) {
	tag, err := s.pool.Exec(ctx,
		`update auth_session set revoked_at = now(), provider_token = null where employee_id = $1 and revoked_at is null`, id)
	if err != nil {
		return 0, err
	}
	s.log(ctx, actor, "employee", id, "sessions revoked", map[string]any{"count": tag.RowsAffected()})
	return tag.RowsAffected(), nil
}

// activeAdmins counts active people holding a currently valid ADMIN role, leaving out
// one assignment and/or one employee (0 = leave nothing out).
func activeAdmins(ctx context.Context, tx pgx.Tx, exceptAssignment, exceptEmployee int64) (int, error) {
	var n int
	err := tx.QueryRow(ctx,
		`select count(distinct r.employee_id)
		   from role_assignment r join employee p on p.id = r.employee_id
		  where r.role = 'ADMIN' and p.status = 'ACTIVE'
		    and (r.valid_from is null or r.valid_from <= edo_today())
		    and (r.valid_to is null or r.valid_to >= edo_today())
		    and r.id <> $1 and p.id <> $2`, exceptAssignment, exceptEmployee).Scan(&n)
	return n, err
}

// ---------- linked sign-in accounts ----------

// LinkIdentity ties an account at an outside sign-in provider to this employee.
func (s *Service) LinkIdentity(ctx context.Context, actor, employeeID, providerID int64, subject string, lang string) (*EmployeeDetail, error) {
	subject = strings.TrimSpace(subject)
	if subject == "" || len(subject) > 200 {
		return nil, httpx.Invalid("externalSubject: 1–200 characters")
	}
	var ok bool
	if err := s.pool.QueryRow(ctx,
		`select exists (select 1 from auth_provider where id = $1 and type <> 'LOCAL')`, providerID).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, httpx.Invalid("providerId: no such outside provider")
	}
	_, err := s.pool.Exec(ctx,
		`insert into employee_identity (employee_id, provider_id, external_subject) values ($1, $2, $3)`,
		employeeID, providerID, subject)
	if _, dup := httpx.IsUnique(err); dup {
		return nil, httpx.Conflict("this account is already linked to an employee")
	}
	if httpx.IsInUse(err) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "employee", employeeID, "identity linked", map[string]any{"providerId": providerID})
	return s.Employee(ctx, employeeID, lang)
}

func (s *Service) UnlinkIdentity(ctx context.Context, actor, identityID int64) error {
	var employeeID int64
	err := s.pool.QueryRow(ctx, `delete from employee_identity where id = $1 returning employee_id`, identityID).Scan(&employeeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.NotFound()
	}
	if err != nil {
		return err
	}
	s.log(ctx, actor, "employee", employeeID, "identity unlinked", nil)
	return nil
}

// ---------- leaving ----------

// freeIdentifiers releases what is unique to a person (login, PINFL, e-mail) and their
// password, for the update of someone who left. The login becomes "~left-<id>", which no
// sign-in form accepts as a real one.
const freeIdentifiers = `login = '~left-' || id, pinfl = null, email = null, password_hash = null`

// DismissResult tells the administrator what the dismissal touched.
type DismissResult struct {
	// TasksToReassign: open tasks where the person was an executor; they are now flagged
	// for the task giver to reassign (BR-065).
	TasksToReassign int64 `json:"tasksToReassign"`
	SessionsEnded   int64 `json:"sessionsEnded"`
}

// Dismiss removes a person: they can no longer sign in by any method, their workplaces are
// closed today, their open tasks are flagged for reassignment, and they are no longer
// listed anywhere. The record stays only under old tasks and history (BR-085); it gives up
// its login, PINFL, e-mail, password and linked accounts, so the same person can be added
// again as a new employee.
func (s *Service) Dismiss(ctx context.Context, actor, id int64) (*DismissResult, error) {
	res := &DismissResult{}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		var status string
		err := tx.QueryRow(ctx, `select status from employee where id = $1 for update`, id).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if status != "ACTIVE" {
			return httpx.Conflict("the employee has already left")
		}
		left, err := activeAdmins(ctx, tx, 0, id)
		if err != nil {
			return err
		}
		var isAdmin bool
		if err := tx.QueryRow(ctx,
			`select exists (select 1 from role_assignment where employee_id = $1 and role = 'ADMIN'
			                   and (valid_to is null or valid_to >= edo_today()))`, id).Scan(&isAdmin); err != nil {
			return err
		}
		if isAdmin && left == 0 {
			return &response.AppError{Status: http.StatusConflict, Code: i18n.MsgLastAdmin}
		}
		if _, err := tx.Exec(ctx, `update employee set status = 'LEFT', `+freeIdentifiers+`, updated_at = now() where id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `delete from employee_identity where employee_id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`update employment set end_date = greatest(edo_today(), start_date) where employee_id = $1 and end_date is null`, id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx,
			`update auth_session set revoked_at = now(), provider_token = null where employee_id = $1 and revoked_at is null`, id)
		if err != nil {
			return err
		}
		res.SessionsEnded = tag.RowsAffected()
		if _, err := tx.Exec(ctx, `update employee_channel set enabled = false where employee_id = $1`, id); err != nil {
			return err
		}
		res.TasksToReassign, err = flagOpenTasks(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "employee", id, "dismissed", map[string]any{"tasksToReassign": res.TasksToReassign})
	return res, nil
}

// UnitEmployees lists the active people working in a unit — and, when recursive, in
// every unit below it. With executors, only people who can be given tasks (BR-012, BR-013).
func (s *Service) UnitEmployees(ctx context.Context, unitID int64, recursive, executors bool, lang string) ([]*Employee, error) {
	rows, err := s.pool.Query(ctx, employeeSelect+`
		 where p.status = 'ACTIVE'
		   and ($4 = false or `+executorCond+`)
		   and exists (select 1 from employment e join org_unit_closure c on c.descendant_id = e.unit_id
		                where e.employee_id = p.id and e.start_date <= edo_today() and (e.end_date is null or e.end_date >= edo_today()) and c.ancestor_id = $2 and ($3 or c.depth = 0))
		 order by p.full_name, p.id`, lang, unitID, recursive, executors)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Employee, error) { return scanEmployee(r) })
}
