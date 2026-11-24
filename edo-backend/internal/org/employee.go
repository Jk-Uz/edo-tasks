package org

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/db"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

var (
	loginRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{2,59}$`)
	pinflRe = regexp.MustCompile(`^[0-9]{14}$`)
	emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)
)

const minPassword = 10

type Employee struct {
	ID       int64   `json:"id"`
	FullName string  `json:"fullName"`
	Login    string  `json:"login"`
	Email    *string `json:"email"`
	Phone    *string `json:"phone"`
	PINFL    *string `json:"pinfl"`
	Locale   string  `json:"locale"`
	Status   string  `json:"status"` // ACTIVE | LEFT
	// HasPassword: the person can sign in with login and password (not only through SSO).
	HasPassword bool `json:"hasPassword"`
	// Primary workplace, if any.
	UnitID       *int64  `json:"unitId"`
	UnitName     *string `json:"unitName"`
	PositionID   *int64  `json:"positionId"`
	PositionName *string `json:"positionName"`
	// OrganizationName: the organisation of the primary workplace's unit.
	OrganizationName *string `json:"organizationName"`
}

type EmployeeInput struct {
	FullName *string `json:"fullName"`
	Login    *string `json:"login"`
	Email    *string `json:"email"` // "" clears
	Phone    *string `json:"phone"`
	PINFL    *string `json:"pinfl"`
	Locale   *string `json:"locale"`
	Password *string `json:"password"` // create only; change with SetPassword
}

type Employment struct {
	ID           int64   `json:"id"`
	UnitID       int64   `json:"unitId"`
	UnitName     string  `json:"unitName"`
	PositionID   int64   `json:"positionId"`
	PositionName string  `json:"positionName"`
	StartDate    string  `json:"startDate"`
	EndDate      *string `json:"endDate"`
	IsPrimary    bool    `json:"isPrimary"`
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
       w.position_id, coalesce(nullif(j.name ->> $1, ''), j.name ->> 'uz'),
       (select coalesce(nullif(o.short_name ->> $1, ''), nullif(o.short_name ->> 'uz', ''), nullif(o.name ->> $1, ''), o.name ->> 'uz')
          from organization o where o.id = u.organization_id)
  from employee p
  left join employment w on w.employee_id = p.id and w.is_primary and w.start_date <= edo_today() and (w.end_date is null or w.end_date >= edo_today())
  left join org_unit u on u.id = w.unit_id
  left join job_position j on j.id = w.position_id`

func scanEmployee(row pgx.Row) (*Employee, error) {
	e := &Employee{}
	err := row.Scan(&e.ID, &e.FullName, &e.Login, &e.Email, &e.Phone, &e.PINFL, &e.Locale, &e.Status, &e.HasPassword,
		&e.UnitID, &e.UnitName, &e.PositionID, &e.PositionName, &e.OrganizationName)
	return e, err
}

// EmployeeFilter narrows the employee list. UnitID includes every unit below it.
type EmployeeFilter struct {
	Query  string
	UnitID int64
	Status string // "", ACTIVE or LEFT
}

func (s *Service) Employees(ctx context.Context, f EmployeeFilter, lang string, page, size int) ([]*Employee, int64, error) {
	if f.Status != "" && f.Status != "ACTIVE" && f.Status != "LEFT" {
		return nil, 0, httpx.Invalid("status must be ACTIVE or LEFT")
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

// employeeWhere builds the filter; its parameters follow those already in args.
func employeeWhere(f EmployeeFilter, args []any) (string, []any) {
	add := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	conds := []string{"true"}
	if f.Status != "" {
		conds = append(conds, "p.status = "+add(f.Status))
	}
	if f.UnitID != 0 {
		conds = append(conds, `exists (select 1 from employment e join org_unit_closure c on c.descendant_id = e.unit_id
			where e.employee_id = p.id and e.start_date <= edo_today() and (e.end_date is null or e.end_date >= edo_today()) and c.ancestor_id = `+add(f.UnitID)+`)`)
	}
	// Every word must match something about the person: name, login, PINFL, or the position,
	// unit or organisation of a current workplace, in any language (FR-004).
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
		conds = append(conds, `(p.full_name `+like+` or p.login `+like+` or p.pinfl = `+w+`
			or exists (select 1 from employment e
			             join org_unit u2 on u2.id = e.unit_id
			             join organization o2 on o2.id = u2.organization_id
			             left join job_position j2 on j2.id = e.position_id
			            where e.employee_id = p.id and e.start_date <= edo_today() and (e.end_date is null or e.end_date >= edo_today())
			              and (`+named("u2.name")+` or `+named("o2.name")+` or o2.code collate "pg_c_utf8" ilike `+w+`
			                   or (j2.id is not null and `+named("j2.name")+`))))`)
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
		        w.position_id, coalesce(nullif(j.name ->> $1, ''), j.name ->> 'uz'),
		        to_char(w.start_date, 'YYYY-MM-DD'), to_char(w.end_date, 'YYYY-MM-DD'), w.is_primary
		   from employment w join org_unit u on u.id = w.unit_id join job_position j on j.id = w.position_id
		  where w.employee_id = $2 order by w.end_date nulls first, w.start_date desc, w.id desc`, lang, id)
	if err != nil {
		return nil, err
	}
	if d.Employments, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (w Employment, err error) {
		err = r.Scan(&w.ID, &w.UnitID, &w.UnitName, &w.PositionID, &w.PositionName, &w.StartDate, &w.EndDate, &w.IsPrimary)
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

func checkEmployeeFields(in EmployeeInput) error {
	if in.FullName != nil {
		n := strings.TrimSpace(*in.FullName)
		if n == "" || utf8.RuneCountInString(n) > 200 {
			return httpx.Invalid("fullName: 1–200 characters")
		}
	}
	if in.Email != nil && *in.Email != "" && !emailRe.MatchString(*in.Email) {
		return httpx.Invalid("email is not a valid address")
	}
	if in.PINFL != nil && *in.PINFL != "" && !pinflRe.MatchString(*in.PINFL) {
		return httpx.Invalid("pinfl must be 14 digits")
	}
	if in.Locale != nil && !i18n.Valid(*in.Locale) {
		return httpx.Invalid("locale must be uz, uz-Cyrl or ru")
	}
	if in.Phone != nil && len(*in.Phone) > 30 {
		return httpx.Invalid("phone is too long")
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
	case "employee_login_uq":
		return &response.AppError{Status: http.StatusBadRequest, Code: i18n.MsgCodeTaken}
	case "employee_email_uq":
		return &response.AppError{Status: http.StatusBadRequest, Code: i18n.MsgCodeTaken}
	case "employee_pinfl_uq":
		return httpx.Invalid("pinfl is already used by another employee")
	}
	return err
}

// CreateEmployee registers a person. Without a password they can sign in only through SSO.
func (s *Service) CreateEmployee(ctx context.Context, actor int64, lang string, in EmployeeInput) (*EmployeeDetail, error) {
	if in.FullName == nil || in.Login == nil {
		return nil, httpx.Invalid("fullName and login are required")
	}
	if !loginRe.MatchString(*in.Login) {
		return nil, httpx.Invalid("login: 3–60 letters, digits, '.', '_', '-' or '@'")
	}
	if err := checkEmployeeFields(in); err != nil {
		return nil, err
	}
	var hash *string
	if in.Password != nil && *in.Password != "" {
		if err := checkPassword(*in.Password); err != nil {
			return nil, err
		}
		h, err := s.hash(*in.Password)
		if err != nil {
			return nil, err
		}
		hash = &h
	}
	locale := i18n.Default
	if in.Locale != nil {
		locale = *in.Locale
	}
	var id int64
	err := s.pool.QueryRow(ctx,
		`insert into employee (full_name, login, email, phone, pinfl, locale, password_hash)
		 values ($1, $2, $3, $4, $5, $6, $7) returning id`,
		strings.TrimSpace(*in.FullName), *in.Login, emptyToNil(in.Email), emptyToNil(in.Phone), emptyToNil(in.PINFL), locale, hash).Scan(&id)
	if err != nil {
		return nil, uniqueEmployeeError(err)
	}
	s.log(ctx, actor, "employee", id, "created", map[string]any{"login": *in.Login})
	return s.Employee(ctx, id, lang)
}

// UpdateEmployee changes personal data. Login is fixed: it is how the audit log names the person.
func (s *Service) UpdateEmployee(ctx context.Context, actor, id int64, lang string, in EmployeeInput) (*EmployeeDetail, error) {
	if in.Login != nil {
		return nil, httpx.Invalid("login cannot be changed")
	}
	if in.Password != nil {
		return nil, httpx.Invalid("use the password endpoint to set a password")
	}
	if err := checkEmployeeFields(in); err != nil {
		return nil, err
	}
	if in.FullName != nil {
		n := strings.TrimSpace(*in.FullName)
		in.FullName = &n
	}
	tag, err := s.pool.Exec(ctx,
		`update employee
		    set full_name = coalesce($2, full_name),
		        email = case when $3::text is null then email else nullif($3, '') end,
		        phone = case when $4::text is null then phone else nullif($4, '') end,
		        pinfl = case when $5::text is null then pinfl else nullif($5, '') end,
		        locale = coalesce($6, locale), updated_at = now()
		  where id = $1`, id, in.FullName, in.Email, in.Phone, in.PINFL, in.Locale)
	if err != nil {
		return nil, uniqueEmployeeError(err)
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound()
	}
	s.log(ctx, actor, "employee", id, "updated", nil)
	return s.Employee(ctx, id, lang)
}

// SetPassword sets a new local password, clears a lock and ends the person's sessions.
func (s *Service) SetPassword(ctx context.Context, actor, id int64, password string) error {
	if err := checkPassword(password); err != nil {
		return err
	}
	hash, err := s.hash(password)
	if err != nil {
		return err
	}
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx,
			`update employee set password_hash = $2, failed_logins = 0, locked_until = null, updated_at = now() where id = $1`, id, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound()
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

// ---------- workplaces ----------

type EmploymentInput struct {
	UnitID     int64   `json:"unitId"`
	PositionID int64   `json:"positionId"`
	StartDate  string  `json:"startDate"` // default: today
	IsPrimary  *bool   `json:"isPrimary"` // default: true
	EndDate    *string `json:"endDate"`   // update only
}

// EmploymentResult is the new workplace plus the role the position suggests (BR-087);
// the administrator decides whether to assign it.
type EmploymentResult struct {
	Employee      *EmployeeDetail `json:"employee"`
	SuggestedRole *string         `json:"suggestedRole"`
}

// AddEmployment appoints a person to a unit and position. A new primary workplace is a
// transfer: the previous primary one is closed the day before, and stays in the history (BR-083).
func (s *Service) AddEmployment(ctx context.Context, actor, employeeID int64, lang string, in EmploymentInput) (*EmploymentResult, error) {
	if err := checkDate("startDate", &in.StartDate); err != nil {
		return nil, err
	}
	primary := in.IsPrimary == nil || *in.IsPrimary
	var suggested *string
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		var status string
		err := tx.QueryRow(ctx, `select status from employee where id = $1`, employeeID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if status != "ACTIVE" {
			return httpx.Conflict("the employee has left")
		}
		var unitOK, posOK bool
		if err := tx.QueryRow(ctx,
			`select exists (select 1 from org_unit where id = $1 and active),
			        exists (select 1 from job_position where id = $2 and active),
			        (select default_role from job_position where id = $2)`,
			in.UnitID, in.PositionID).Scan(&unitOK, &posOK, &suggested); err != nil {
			return err
		}
		if !unitOK {
			return httpx.Invalid("unitId: no such active unit")
		}
		if !posOK {
			return httpx.Invalid("positionId: no such active position")
		}
		start := `coalesce(nullif($1, '')::date, edo_today())`
		if primary {
			var badOrder bool
			if err := tx.QueryRow(ctx,
				`select exists (select 1 from employment where employee_id = $2 and is_primary and end_date is null
				                   and start_date >= `+start+`)`, in.StartDate, employeeID).Scan(&badOrder); err != nil {
				return err
			}
			if badOrder {
				return httpx.Invalid("startDate must be after the start of the current primary workplace")
			}
			if _, err := tx.Exec(ctx,
				`update employment set end_date = `+start+` - 1
				  where employee_id = $2 and is_primary and end_date is null`, in.StartDate, employeeID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx,
			`insert into employment (employee_id, unit_id, position_id, start_date, is_primary)
			 values ($2, $3, $4, `+start+`, $5)`, in.StartDate, employeeID, in.UnitID, in.PositionID, primary)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "employee", employeeID, "workplace added", map[string]any{"unitId": in.UnitID, "positionId": in.PositionID, "primary": primary})
	d, err := s.Employee(ctx, employeeID, lang)
	return &EmploymentResult{Employee: d, SuggestedRole: suggested}, err
}

// EndEmployment closes a workplace on endDate (default: today).
func (s *Service) EndEmployment(ctx context.Context, actor, employmentID int64, endDate *string) error {
	if err := checkDate("endDate", endDate); err != nil {
		return err
	}
	var employeeID int64
	err := s.pool.QueryRow(ctx,
		`update employment set end_date = coalesce(nullif($2, '')::date, edo_today())
		  where id = $1 and end_date is null and start_date <= coalesce(nullif($2, '')::date, edo_today())
		returning employee_id`, employmentID, endDate).Scan(&employeeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.Conflict("no open workplace with this id, or endDate is before its start")
	}
	if err != nil {
		return err
	}
	s.log(ctx, actor, "employee", employeeID, "workplace ended", map[string]any{"employmentId": employmentID})
	return nil
}

// ---------- roles ----------

type RoleInput struct {
	Role        string  `json:"role"`
	ScopeUnitID *int64  `json:"scopeUnitId"`
	ValidFrom   *string `json:"validFrom"`
	ValidTo     *string `json:"validTo"`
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

// AddRole gives a person a role. A scope unit limits the role to that unit and everything
// below it; without one it covers the whole organisation (BR-086). Executor and
// administrator roles take no scope: an executor sees own tasks, an administrator manages the system.
func (s *Service) AddRole(ctx context.Context, actor, employeeID int64, lang string, in RoleInput) (*EmployeeDetail, error) {
	if !validRole(in.Role) {
		return nil, httpx.Invalid("role must be GIVER, EXECUTOR, HEAD or ADMIN")
	}
	if in.ScopeUnitID != nil && (in.Role == "EXECUTOR" || in.Role == "ADMIN") {
		return nil, httpx.Invalid("the %s role has no scope unit", in.Role)
	}
	if err := checkDate("validFrom", in.ValidFrom); err != nil {
		return nil, err
	}
	if err := checkDate("validTo", in.ValidTo); err != nil {
		return nil, err
	}
	if in.ValidFrom != nil && in.ValidTo != nil && *in.ValidFrom != "" && *in.ValidTo != "" && *in.ValidTo < *in.ValidFrom {
		return nil, httpx.Invalid("validTo is before validFrom")
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		var status string
		err := tx.QueryRow(ctx, `select status from employee where id = $1`, employeeID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if status != "ACTIVE" {
			return httpx.Conflict("the employee has left")
		}
		if in.ScopeUnitID != nil {
			var ok bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from org_unit where id = $1 and active)`, *in.ScopeUnitID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return httpx.Invalid("scopeUnitId: no such active unit")
			}
		}
		var dup bool
		if err := tx.QueryRow(ctx,
			`select exists (select 1 from role_assignment
			                 where employee_id = $1 and role = $2 and scope_unit_id is not distinct from $3
			                   and (valid_to is null or valid_to >= edo_today()))`,
			employeeID, in.Role, in.ScopeUnitID).Scan(&dup); err != nil {
			return err
		}
		if dup {
			return httpx.Conflict("the employee already has this role with this scope")
		}
		_, err = tx.Exec(ctx,
			`insert into role_assignment (employee_id, role, scope_unit_id, valid_from, valid_to, created_by)
			 values ($1, $2, $3, nullif($4, '')::date, nullif($5, '')::date, $6)`,
			employeeID, in.Role, in.ScopeUnitID, in.ValidFrom, in.ValidTo, actor)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "employee", employeeID, "role added", map[string]any{"role": in.Role, "scopeUnitId": in.ScopeUnitID})
	return s.Employee(ctx, employeeID, lang)
}

// RemoveRole takes a role away. The last active administrator keeps theirs (BR-088).
func (s *Service) RemoveRole(ctx context.Context, actor, assignmentID int64) error {
	var employeeID int64
	var role string
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `select employee_id, role from role_assignment where id = $1`, assignmentID).Scan(&employeeID, &role)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if role == "ADMIN" {
			left, err := activeAdmins(ctx, tx, assignmentID, 0)
			if err != nil {
				return err
			}
			if left == 0 {
				return &response.AppError{Status: http.StatusConflict, Code: i18n.MsgLastAdmin}
			}
		}
		_, err = tx.Exec(ctx, `delete from role_assignment where id = $1`, assignmentID)
		return err
	})
	if err != nil {
		return err
	}
	s.log(ctx, actor, "employee", employeeID, "role removed", map[string]any{"role": role})
	return nil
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

// DismissResult tells the administrator what the dismissal touched.
type DismissResult struct {
	// TasksToReassign: open tasks where the person was an executor; they are now flagged
	// for the task giver to reassign (BR-065).
	TasksToReassign int64 `json:"tasksToReassign"`
	SessionsEnded   int64 `json:"sessionsEnded"`
}

// Dismiss marks a person as having left: they can no longer sign in by any method, their
// workplaces are closed today, and their open tasks are flagged for reassignment. The
// person and their history stay in the system (BR-085).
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
		if _, err := tx.Exec(ctx, `update employee set status = 'LEFT', updated_at = now() where id = $1`, id); err != nil {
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
		// Flag the open tasks and tell each one's giver, in one statement (BR-065, NTF-13).
		tag, err = tx.Exec(ctx,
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
			return err
		}
		res.TasksToReassign = tag.RowsAffected()
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "employee", id, "dismissed", map[string]any{"tasksToReassign": res.TasksToReassign})
	return res, nil
}

// UnitEmployees lists the active people working in a unit — and, when recursive, in
// every unit below it — for picking task executors (BR-012, BR-013).
func (s *Service) UnitEmployees(ctx context.Context, unitID int64, recursive bool, lang string) ([]*Employee, error) {
	rows, err := s.pool.Query(ctx, employeeSelect+`
		 where p.status = 'ACTIVE'
		   and exists (select 1 from employment e join org_unit_closure c on c.descendant_id = e.unit_id
		                where e.employee_id = p.id and e.start_date <= edo_today() and (e.end_date is null or e.end_date >= edo_today()) and c.ancestor_id = $2 and ($3 or c.depth = 0))
		 order by p.full_name, p.id`, lang, unitID, recursive)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Employee, error) { return scanEmployee(r) })
}
