// Package org manages who works where: organisations, the unit tree, positions,
// employees, their workplaces and roles (sections 2.3–2.8 of the requirements).
package org

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/db"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

type Service struct {
	pool  *pgxpool.Pool
	audit *history.Audit
	// hash makes a password hash; injected so this package does not depend on auth.
	hash func(password string) (string, error)
}

func NewService(pool *pgxpool.Pool, audit *history.Audit, hash func(string) (string, error)) *Service {
	return &Service{pool: pool, audit: audit, hash: hash}
}

var codeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,29}$`)

func (s *Service) log(ctx context.Context, actor int64, objectType string, id int64, op string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["op"] = op
	s.audit.Write(ctx, history.Entry{ActorID: &actor, Action: history.ActionOrgChanged,
		ObjectType: objectType, ObjectID: fmt.Sprint(id), Details: details})
}

// lockStructure serialises changes to the structure and to roles within a transaction,
// so checks like "no cycle" or "one administrator remains" cannot race.
func lockStructure(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('edo.org.structure'))`)
	return err
}

// checkDate validates an optional yyyy-mm-dd date.
func checkDate(field string, d *string) error {
	if d == nil || *d == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", *d); err != nil {
		return httpx.Invalid("%s must be a date like 2026-12-31", field)
	}
	return nil
}

func emptyToNil(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// refActive checks that id is an active value of a reference list.
func refActive(ctx context.Context, q pgx.Tx, id int64, kind, field string) error {
	var ok bool
	if err := q.QueryRow(ctx,
		`select exists (select 1 from reference_item where id = $1 and kind = $2 and active)`, id, kind).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid("%s: no such active value", field)
	}
	return nil
}

// ---------- organisations ----------

type Organization struct {
	ID            int64     `json:"id"`
	Code          string    `json:"code"`
	Name          i18n.Text `json:"name"`
	ShortName     i18n.Text `json:"shortName,omitempty"`
	Label         string    `json:"label"`
	ShortLabel    string    `json:"shortLabel"` // the short name in the reader's language; "" when there is none
	TypeID        int64     `json:"typeId"`
	ParentID      *int64    `json:"parentId"`
	CuratorUnitID *int64    `json:"curatorUnitId"`
	InStaff       bool      `json:"inStaff"`
	Active        bool      `json:"active"`
}

type OrganizationInput struct {
	Code          *string   `json:"code"`
	Name          i18n.Text `json:"name"`
	ShortName     i18n.Text `json:"shortName"`
	TypeID        *int64    `json:"typeId"`
	ParentID      *int64    `json:"parentId"`
	CuratorUnitID *int64    `json:"curatorUnitId"`
	InStaff       *bool     `json:"inStaff"`
	Active        *bool     `json:"active"`
}

const orgColumns = `id, code, name, short_name, type_id, parent_id, curator_unit_id, in_staff, active`

func scanOrg(row pgx.Row, lang string) (*Organization, error) {
	o := &Organization{}
	var name, short []byte
	if err := row.Scan(&o.ID, &o.Code, &name, &short, &o.TypeID, &o.ParentID, &o.CuratorUnitID, &o.InStaff, &o.Active); err != nil {
		return nil, err
	}
	json.Unmarshal(name, &o.Name)
	json.Unmarshal(short, &o.ShortName)
	o.Label = o.Name.In(lang)
	o.ShortLabel = o.ShortName.In(lang)
	return o, nil
}

func (s *Service) Organizations(ctx context.Context, lang string) ([]*Organization, error) {
	rows, err := s.pool.Query(ctx, `select `+orgColumns+` from organization order by parent_id nulls first, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Organization, error) { return scanOrg(r, lang) })
}

// checkCurator: a subordinate organisation is attached to one unit of the main
// organisation; its staff's tasks are visible in that unit's vertical (BR-078).
func checkCurator(ctx context.Context, tx pgx.Tx, unitID *int64) error {
	if unitID == nil {
		return httpx.Invalid("curatorUnitId is required for a subordinate organisation")
	}
	var ok bool
	err := tx.QueryRow(ctx,
		`select exists (select 1 from org_unit u join organization o on o.id = u.organization_id
		                 where u.id = $1 and u.active and o.parent_id is null)`, *unitID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid("curatorUnitId must be an active unit of the main organisation")
	}
	return nil
}

func (s *Service) CreateOrganization(ctx context.Context, actor int64, lang string, in OrganizationInput) (*Organization, error) {
	if in.Code == nil || !codeRe.MatchString(*in.Code) {
		return nil, httpx.Invalid("code: 1–30 letters, digits, '-' or '_'")
	}
	if err := in.Name.Validate("name"); err != nil {
		return nil, httpx.Invalid("%v", err)
	}
	if in.ShortName != nil {
		if err := in.ShortName.Validate("shortName"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
	}
	if in.TypeID == nil {
		return nil, httpx.Invalid("typeId is required")
	}
	var out *Organization
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		if err := refActive(ctx, tx, *in.TypeID, "ORG_TYPE", "typeId"); err != nil {
			return err
		}
		if in.ParentID == nil {
			var hasRoot bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from organization where parent_id is null)`).Scan(&hasRoot); err != nil {
				return err
			}
			if hasRoot {
				return httpx.Invalid("parentId is required: the main organisation already exists")
			}
			if in.CuratorUnitID != nil {
				return httpx.Invalid("the main organisation has no curator unit")
			}
		} else {
			var ok bool
			if err := tx.QueryRow(ctx, `select exists (select 1 from organization where id = $1 and active)`, *in.ParentID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return httpx.Invalid("parentId: no such active organisation")
			}
			if err := checkCurator(ctx, tx, in.CuratorUnitID); err != nil {
				return err
			}
		}
		name, _ := json.Marshal(in.Name)
		var short []byte
		if in.ShortName != nil {
			short, _ = json.Marshal(in.ShortName)
		}
		var err error
		out, err = scanOrg(tx.QueryRow(ctx,
			`insert into organization (code, name, short_name, type_id, parent_id, curator_unit_id, in_staff, active)
			 values ($1, $2, $3, $4, $5, $6, $7, $8) returning `+orgColumns,
			*in.Code, name, short, *in.TypeID, in.ParentID, in.CuratorUnitID,
			in.InStaff == nil || *in.InStaff, in.Active == nil || *in.Active), lang)
		if _, dup := httpx.IsUnique(err); dup {
			return &response.AppError{Status: http.StatusBadRequest, Code: i18n.MsgCodeTaken}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "organization", out.ID, "created", map[string]any{"code": out.Code})
	return out, nil
}

// UpdateOrganization changes an organisation. Code and parent are fixed; an organisation
// is never deleted, only made inactive (BR-075).
func (s *Service) UpdateOrganization(ctx context.Context, actor, id int64, lang string, in OrganizationInput) (*Organization, error) {
	if in.Code != nil || in.ParentID != nil {
		return nil, httpx.Invalid("code and parentId cannot be changed")
	}
	if in.Name != nil {
		if err := in.Name.Validate("name"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
	}
	if in.ShortName != nil {
		if err := in.ShortName.Validate("shortName"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
	}
	var out *Organization
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		var isRoot bool
		err := tx.QueryRow(ctx, `select parent_id is null from organization where id = $1`, id).Scan(&isRoot)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if in.TypeID != nil {
			if err := refActive(ctx, tx, *in.TypeID, "ORG_TYPE", "typeId"); err != nil {
				return err
			}
		}
		if in.CuratorUnitID != nil {
			if isRoot {
				return httpx.Invalid("the main organisation has no curator unit")
			}
			if err := checkCurator(ctx, tx, in.CuratorUnitID); err != nil {
				return err
			}
		}
		if in.Active != nil && !*in.Active && isRoot {
			return httpx.Invalid("the main organisation cannot be made inactive")
		}
		var name, short []byte
		if in.Name != nil {
			name, _ = json.Marshal(in.Name)
		}
		if in.ShortName != nil {
			short, _ = json.Marshal(in.ShortName)
		}
		out, err = scanOrg(tx.QueryRow(ctx,
			`update organization
			    set name = coalesce($2, name), short_name = coalesce($3, short_name), type_id = coalesce($4, type_id),
			        curator_unit_id = coalesce($5, curator_unit_id), in_staff = coalesce($6, in_staff),
			        active = coalesce($7, active), updated_at = now()
			  where id = $1 returning `+orgColumns,
			id, name, short, in.TypeID, in.CuratorUnitID, in.InStaff, in.Active), lang)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "organization", id, "updated", nil)
	return out, nil
}

// ---------- positions ----------

type Position struct {
	ID          int64     `json:"id"`
	Code        string    `json:"code"`
	Name        i18n.Text `json:"name"`
	Label       string    `json:"label"`
	Category    string    `json:"category"` // HEAD | SPECIALIST | ASSISTANT
	Rank        int       `json:"rank"`
	DefaultRole *string   `json:"defaultRole"` // role suggested when someone is appointed (BR-087)
	Active      bool      `json:"active"`
}

type PositionInput struct {
	Code        *string   `json:"code"`
	Name        i18n.Text `json:"name"`
	Category    *string   `json:"category"`
	Rank        *int      `json:"rank"`
	DefaultRole *string   `json:"defaultRole"` // "" clears
	Active      *bool     `json:"active"`
}

const positionColumns = `id, code, name, category, rank, default_role, active`

func scanPosition(row pgx.Row, lang string) (*Position, error) {
	p := &Position{}
	var name []byte
	if err := row.Scan(&p.ID, &p.Code, &name, &p.Category, &p.Rank, &p.DefaultRole, &p.Active); err != nil {
		return nil, err
	}
	json.Unmarshal(name, &p.Name)
	p.Label = p.Name.In(lang)
	return p, nil
}

func validCategory(c string) bool { return c == "HEAD" || c == "SPECIALIST" || c == "ASSISTANT" }

func validRole(r string) bool {
	return r == "GIVER" || r == "EXECUTOR" || r == "HEAD" || r == "ADMIN"
}

func (s *Service) Positions(ctx context.Context, lang string, all bool) ([]*Position, error) {
	rows, err := s.pool.Query(ctx, `select `+positionColumns+` from job_position where active or $1 order by rank, id`, all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Position, error) { return scanPosition(r, lang) })
}

func (s *Service) CreatePosition(ctx context.Context, actor int64, lang string, in PositionInput) (*Position, error) {
	if in.Code == nil || !codeRe.MatchString(*in.Code) {
		return nil, httpx.Invalid("code: 1–30 letters, digits, '-' or '_'")
	}
	if err := in.Name.Validate("name"); err != nil {
		return nil, httpx.Invalid("%v", err)
	}
	if in.Category == nil || !validCategory(*in.Category) {
		return nil, httpx.Invalid("category must be HEAD, SPECIALIST or ASSISTANT")
	}
	if in.DefaultRole != nil && *in.DefaultRole != "" && !validRole(*in.DefaultRole) {
		return nil, httpx.Invalid("defaultRole must be GIVER, EXECUTOR, HEAD or ADMIN")
	}
	rank := 0
	if in.Rank != nil {
		rank = *in.Rank
	}
	name, _ := json.Marshal(in.Name)
	p, err := scanPosition(s.pool.QueryRow(ctx,
		`insert into job_position (code, name, category, rank, default_role, active)
		 values ($1, $2, $3, $4, $5, $6) returning `+positionColumns,
		*in.Code, name, *in.Category, rank, emptyToNil(in.DefaultRole), in.Active == nil || *in.Active), lang)
	if _, dup := httpx.IsUnique(err); dup {
		return nil, &response.AppError{Status: http.StatusBadRequest, Code: i18n.MsgCodeTaken}
	}
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "job_position", p.ID, "created", map[string]any{"code": p.Code})
	return p, nil
}

func (s *Service) UpdatePosition(ctx context.Context, actor, id int64, lang string, in PositionInput) (*Position, error) {
	if in.Code != nil {
		return nil, httpx.Invalid("code cannot be changed")
	}
	if in.Name != nil {
		if err := in.Name.Validate("name"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
	}
	if in.Category != nil && !validCategory(*in.Category) {
		return nil, httpx.Invalid("category must be HEAD, SPECIALIST or ASSISTANT")
	}
	if in.DefaultRole != nil && *in.DefaultRole != "" && !validRole(*in.DefaultRole) {
		return nil, httpx.Invalid("defaultRole must be GIVER, EXECUTOR, HEAD or ADMIN")
	}
	var name []byte
	if in.Name != nil {
		name, _ = json.Marshal(in.Name)
	}
	p, err := scanPosition(s.pool.QueryRow(ctx,
		`update job_position
		    set name = coalesce($2, name), category = coalesce($3, category), rank = coalesce($4, rank),
		        default_role = case when $5::text is null then default_role else nullif($5, '') end,
		        active = coalesce($6, active), updated_at = now()
		  where id = $1 returning `+positionColumns,
		id, name, in.Category, in.Rank, in.DefaultRole, in.Active), lang)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "job_position", id, "updated", nil)
	return p, nil
}

// DeletePosition removes a position nobody was ever appointed to; otherwise deactivate it (BR-082).
func (s *Service) DeletePosition(ctx context.Context, actor, id int64) error {
	tag, err := s.pool.Exec(ctx, `delete from job_position where id = $1`, id)
	switch {
	case httpx.IsInUse(err):
		return httpx.Conflict("the position is in use; make it inactive instead")
	case err != nil:
		return err
	case tag.RowsAffected() == 0:
		return httpx.NotFound()
	}
	s.log(ctx, actor, "job_position", id, "deleted", nil)
	return nil
}

// ---------- units ----------

type Unit struct {
	ID             int64     `json:"id"`
	OrganizationID int64     `json:"organizationId"`
	ParentID       *int64    `json:"parentId"`
	Name           i18n.Text `json:"name"`
	Label          string    `json:"label"`
	TypeID         int64     `json:"typeId"`
	HeadPositionID *int64    `json:"headPositionId"`
	// StaffCount is the planned number, for information; ActualCount is who works there
	// now. Actual above planned is a warning for the administrator, not an error (BR-081).
	StaffCount  *int    `json:"staffCount"`
	ActualCount int     `json:"actualCount"`
	SortOrder   int     `json:"sortOrder"`
	ValidFrom   *string `json:"validFrom"`
	ValidTo     *string `json:"validTo"`
	Active      bool    `json:"active"`
	Depth       int     `json:"depth"` // 0 for a top unit
}

type UnitInput struct {
	OrganizationID *int64    `json:"organizationId"`
	ParentID       *int64    `json:"parentId"`
	Name           i18n.Text `json:"name"`
	TypeID         *int64    `json:"typeId"`
	HeadPositionID *int64    `json:"headPositionId"` // 0 clears
	StaffCount     *int      `json:"staffCount"`
	SortOrder      *int      `json:"sortOrder"`
	ValidFrom      *string   `json:"validFrom"`
	ValidTo        *string   `json:"validTo"`
	Active         *bool     `json:"active"`
}

const unitSelect = `
select u.id, u.organization_id, u.parent_id, u.name, u.type_id, u.head_position_id, u.staff_count,
       (select count(*) from employment e join employee p on p.id = e.employee_id
         where e.unit_id = u.id and e.start_date <= edo_today() and (e.end_date is null or e.end_date >= edo_today()) and p.status = 'ACTIVE'),
       u.sort_order, to_char(u.valid_from, 'YYYY-MM-DD'), to_char(u.valid_to, 'YYYY-MM-DD'), u.active,
       (select max(c.depth) from org_unit_closure c where c.descendant_id = u.id)
  from org_unit u`

func scanUnit(row pgx.Row, lang string) (*Unit, error) {
	u := &Unit{}
	var name []byte
	if err := row.Scan(&u.ID, &u.OrganizationID, &u.ParentID, &name, &u.TypeID, &u.HeadPositionID, &u.StaffCount,
		&u.ActualCount, &u.SortOrder, &u.ValidFrom, &u.ValidTo, &u.Active, &u.Depth); err != nil {
		return nil, err
	}
	json.Unmarshal(name, &u.Name)
	u.Label = u.Name.In(lang)
	return u, nil
}

// Units returns an organisation's units as a flat list (parents before children); the
// caller builds the tree from parentId.
func (s *Service) Units(ctx context.Context, organizationID int64, lang string, all bool) ([]*Unit, error) {
	rows, err := s.pool.Query(ctx, unitSelect+`
		 where u.organization_id = $1 and (u.active or $2)
		 order by (select max(c.depth) from org_unit_closure c where c.descendant_id = u.id), u.sort_order, u.id`,
		organizationID, all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Unit, error) { return scanUnit(r, lang) })
}

func checkUnitFields(ctx context.Context, tx pgx.Tx, in UnitInput) error {
	if in.TypeID != nil {
		if err := refActive(ctx, tx, *in.TypeID, "UNIT_TYPE", "typeId"); err != nil {
			return err
		}
	}
	if in.HeadPositionID != nil && *in.HeadPositionID != 0 {
		var ok bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from job_position where id = $1 and active)`, *in.HeadPositionID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return httpx.Invalid("headPositionId: no such active position")
		}
	}
	if in.StaffCount != nil && *in.StaffCount < 0 {
		return httpx.Invalid("staffCount cannot be negative")
	}
	if err := checkDate("validFrom", in.ValidFrom); err != nil {
		return err
	}
	return checkDate("validTo", in.ValidTo)
}

func zeroToNil(id *int64) *int64 {
	if id == nil || *id == 0 {
		return nil
	}
	return id
}

func (s *Service) CreateUnit(ctx context.Context, actor int64, lang string, in UnitInput) (*Unit, error) {
	if in.OrganizationID == nil || in.TypeID == nil {
		return nil, httpx.Invalid("organizationId and typeId are required")
	}
	if err := in.Name.Validate("name"); err != nil {
		return nil, httpx.Invalid("%v", err)
	}
	var id int64
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		var orgOK bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from organization where id = $1 and active)`, *in.OrganizationID).Scan(&orgOK); err != nil {
			return err
		}
		if !orgOK {
			return httpx.Invalid("organizationId: no such active organisation")
		}
		if in.ParentID != nil {
			var sameOrg bool
			if err := tx.QueryRow(ctx,
				`select exists (select 1 from org_unit where id = $1 and organization_id = $2 and active)`,
				*in.ParentID, *in.OrganizationID).Scan(&sameOrg); err != nil {
				return err
			}
			if !sameOrg {
				return httpx.Invalid("parentId must be an active unit of the same organisation")
			}
		}
		if err := checkUnitFields(ctx, tx, in); err != nil {
			return err
		}
		name, _ := json.Marshal(in.Name)
		sortOrder := 0
		if in.SortOrder != nil {
			sortOrder = *in.SortOrder
		}
		if err := tx.QueryRow(ctx,
			`insert into org_unit (organization_id, parent_id, name, type_id, head_position_id, staff_count, sort_order, valid_from, valid_to, active)
			 values ($1, $2, $3, $4, $5, $6, $7, $8::date, $9::date, $10) returning id`,
			*in.OrganizationID, in.ParentID, name, *in.TypeID, zeroToNil(in.HeadPositionID), in.StaffCount, sortOrder,
			emptyToNil(in.ValidFrom), emptyToNil(in.ValidTo), in.Active == nil || *in.Active).Scan(&id); err != nil {
			return err
		}
		// Closure: the unit itself, plus one row for every ancestor of the parent.
		if _, err := tx.Exec(ctx, `insert into org_unit_closure (ancestor_id, descendant_id, depth) values ($1, $1, 0)`, id); err != nil {
			return err
		}
		if in.ParentID != nil {
			_, err := tx.Exec(ctx,
				`insert into org_unit_closure (ancestor_id, descendant_id, depth)
				 select ancestor_id, $1, depth + 1 from org_unit_closure where descendant_id = $2`, id, *in.ParentID)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "org_unit", id, "created", nil)
	return scanUnit(s.pool.QueryRow(ctx, unitSelect+` where u.id = $1`, id), lang)
}

// UpdateUnit changes a unit's own fields. A unit with active staff or active sub-units
// cannot be made inactive: move the people first (BR-080).
func (s *Service) UpdateUnit(ctx context.Context, actor, id int64, lang string, in UnitInput) (*Unit, error) {
	if in.OrganizationID != nil || in.ParentID != nil {
		return nil, httpx.Invalid("organizationId and parentId cannot be changed here; use move")
	}
	if in.Name != nil {
		if err := in.Name.Validate("name"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		if err := checkUnitFields(ctx, tx, in); err != nil {
			return err
		}
		if in.Active != nil && !*in.Active {
			var staff, children int
			if err := tx.QueryRow(ctx,
				`select (select count(*) from employment e join employee p on p.id = e.employee_id
				          where e.unit_id = $1 and (e.end_date is null or e.end_date >= edo_today()) and p.status = 'ACTIVE'),
				        (select count(*) from org_unit where parent_id = $1 and active)`, id).Scan(&staff, &children); err != nil {
				return err
			}
			if staff > 0 || children > 0 {
				return &response.AppError{Status: http.StatusConflict, Code: i18n.MsgUnitBusy} // BR-080
			}
		}
		var name []byte
		if in.Name != nil {
			name, _ = json.Marshal(in.Name)
		}
		tag, err := tx.Exec(ctx,
			`update org_unit
			    set name = coalesce($2, name), type_id = coalesce($3, type_id),
			        head_position_id = case when $4::bigint is null then head_position_id else nullif($4, 0) end,
			        staff_count = coalesce($5, staff_count), sort_order = coalesce($6, sort_order),
			        valid_from = case when $7::text is null then valid_from else nullif($7, '')::date end,
			        valid_to = case when $8::text is null then valid_to else nullif($8, '')::date end,
			        active = coalesce($9, active), updated_at = now()
			  where id = $1`,
			id, name, in.TypeID, in.HeadPositionID, in.StaffCount, in.SortOrder, in.ValidFrom, in.ValidTo, in.Active)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "org_unit", id, "updated", nil)
	return scanUnit(s.pool.QueryRow(ctx, unitSelect+` where u.id = $1`, id), lang)
}

// MoveUnit puts a unit (with everything below it) under another parent of the same
// organisation, or at the top when newParent is nil. Role scopes follow at once (BR-092).
func (s *Service) MoveUnit(ctx context.Context, actor, id int64, newParent *int64, lang string) (*Unit, error) {
	var oldParent *int64
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		var orgID int64
		err := tx.QueryRow(ctx, `select organization_id, parent_id from org_unit where id = $1`, id).Scan(&orgID, &oldParent)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if newParent != nil {
			var sameOrg, inSubtree bool
			if err := tx.QueryRow(ctx,
				`select exists (select 1 from org_unit where id = $1 and organization_id = $2 and active),
				        exists (select 1 from org_unit_closure where ancestor_id = $3 and descendant_id = $1)`,
				*newParent, orgID, id).Scan(&sameOrg, &inSubtree); err != nil {
				return err
			}
			if !sameOrg {
				return httpx.Invalid("parentId must be an active unit of the same organisation")
			}
			if inSubtree {
				return &response.AppError{Status: http.StatusBadRequest, Code: i18n.MsgUnitCycle} // BR-079
			}
		}
		if _, err := tx.Exec(ctx, `update org_unit set parent_id = $2, updated_at = now() where id = $1`, id, newParent); err != nil {
			return err
		}
		// Cut the subtree off its old ancestors...
		if _, err := tx.Exec(ctx,
			`delete from org_unit_closure
			  where descendant_id in (select descendant_id from org_unit_closure where ancestor_id = $1)
			    and ancestor_id not in (select descendant_id from org_unit_closure where ancestor_id = $1)`, id); err != nil {
			return err
		}
		// ...and attach it to the new parent's ancestors.
		if newParent != nil {
			_, err = tx.Exec(ctx,
				`insert into org_unit_closure (ancestor_id, descendant_id, depth)
				 select up.ancestor_id, down.descendant_id, up.depth + down.depth + 1
				   from org_unit_closure up cross join org_unit_closure down
				  where up.descendant_id = $2 and down.ancestor_id = $1`, id, *newParent)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "org_unit", id, "moved", map[string]any{"from": oldParent, "to": newParent})
	return scanUnit(s.pool.QueryRow(ctx, unitSelect+` where u.id = $1`, id), lang)
}
