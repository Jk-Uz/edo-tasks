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
	"edo-backend/internal/reestr"
	"edo-backend/internal/response"
)

type Service struct {
	pool  *pgxpool.Pool
	audit *history.Audit
	// hash makes a password hash; injected so this package does not depend on auth.
	hash func(password string) (string, error)
	// rolesFromUrban: roles come only from urban.uz (the EDO_* roles, copied at sign-in), so the
	// staff form does not set them. On when the urban.uz sign-in is on.
	rolesFromUrban bool
	// reestr: the population register, for the name by PINFL; nil means the lookup is off.
	reestr *reestr.Client
}

// WithReestr lets administrators look a person up by PINFL (GET /employees/lookup).
func (s *Service) WithReestr(c *reestr.Client) *Service {
	s.reestr = c
	return s
}

// WithRolesFromUrban makes urban.uz the only source of roles: the staff form's roles are ignored.
func (s *Service) WithRolesFromUrban(on bool) *Service {
	s.rolesFromUrban = on
	return s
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

// validCategory and validRole check the position columns of the one-time structure import.
func validCategory(c string) bool { return c == "HEAD" || c == "SPECIALIST" || c == "ASSISTANT" }

func validRole(r string) bool {
	return r == "GIVER" || r == "EXECUTOR" || r == "HEAD" || r == "ADMIN"
}

// ---------- units ----------

// The structure is one organisation with a two-level tree: blocks at the top, bo'lims
// below them (docs/employee-roles-spec.md). A person may work in either.

type Unit struct {
	ID             int64     `json:"id"`
	OrganizationID int64     `json:"organizationId"`
	ParentID       *int64    `json:"parentId"`
	Name           i18n.Text `json:"name"`
	Label          string    `json:"label"`
	TypeID         int64     `json:"typeId"`
	HeadPositionID *int64    `json:"headPositionId"`
	StaffCount     *int      `json:"staffCount"`
	// ActualCount: the people working in this unit now (its members).
	ActualCount int     `json:"actualCount"`
	SortOrder   int     `json:"sortOrder"`
	ValidFrom   *string `json:"validFrom"`
	ValidTo     *string `json:"validTo"`
	Active      bool    `json:"active"`
	Depth       int     `json:"depth"` // 0 for a block, 1 for a bo'lim
}

type UnitInput struct {
	// ParentID, create only: the block (rais o'rinbosari) a bo'lim is under. Required for a
	// bo'lim; a block is created with Block true and no ParentID.
	ParentID  *int64    `json:"parentId"`
	Block     bool      `json:"block"`
	Name      i18n.Text `json:"name"`
	SortOrder *int      `json:"sortOrder"`
	Active    *bool     `json:"active"` // update only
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

// Units returns the tree as a flat list, blocks before bo'lims; the caller builds the tree
// from parentId.
func (s *Service) Units(ctx context.Context, lang string, all bool) ([]*Unit, error) {
	rows, err := s.pool.Query(ctx, unitSelect+`
		 where u.organization_id = (select id from organization where parent_id is null) and (u.active or $1)
		 order by (select max(c.depth) from org_unit_closure c where c.descendant_id = u.id), u.sort_order, u.id`, all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Unit, error) { return scanUnit(r, lang) })
}

// rootOrganization returns the one organisation, creating it on a fresh installation,
// named after the system.
func rootOrganization(ctx context.Context, tx pgx.Tx) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `select id from organization where parent_id is null`).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, err
	}
	if _, err := tx.Exec(ctx,
		`insert into reference_item (kind, code, name) values ('ORG_TYPE', 'MAIN', '{"uz": "Tashkilot", "uz-Cyrl": "Ташкилот", "ru": "Организация"}')
		 on conflict (kind, code) do nothing`); err != nil {
		return 0, err
	}
	err = tx.QueryRow(ctx,
		`insert into organization (code, name, type_id)
		 values ('MAIN',
		         coalesce((select value from system_setting where key = 'branding.system_name' and jsonb_typeof(value) = 'object'),
		                  '{"uz": "Tashkilot"}'),
		         (select id from reference_item where kind = 'ORG_TYPE' and code = 'MAIN'))
		 returning id`).Scan(&id)
	return id, err
}

// unitType is the reference value for a block (top) or a bo'lim.
func unitType(ctx context.Context, tx pgx.Tx, block bool) (int64, error) {
	code := "DEPARTMENT"
	if block {
		code = "BLOCK"
	}
	var id int64
	err := tx.QueryRow(ctx, `select id from reference_item where kind = 'UNIT_TYPE' and code = $1`, code).Scan(&id)
	return id, err
}

// isActiveBlock: id is an active top unit of the tree.
func isActiveBlock(ctx context.Context, tx pgx.Tx, id int64) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx,
		`select exists (select 1 from org_unit u join organization o on o.id = u.organization_id
		                 where u.id = $1 and u.active and u.parent_id is null and o.parent_id is null)`, id).Scan(&ok)
	return ok, err
}

// CreateUnit adds a block (no parent) or a bo'lim of a block.
func (s *Service) CreateUnit(ctx context.Context, actor int64, lang string, in UnitInput) (*Unit, error) {
	switch {
	case in.Block && in.ParentID != nil:
		return nil, httpx.Invalid("a block has no parentId")
	case !in.Block && in.ParentID == nil:
		return nil, httpx.Invalid(`parentId is required: the block (rais o'rinbosari) the bo'lim is under; a block is created with "block": true`)
	}
	if err := in.Name.ValidateAll("name"); err != nil {
		return nil, httpx.Invalid("%v", err)
	}
	var id int64
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		orgID, err := rootOrganization(ctx, tx)
		if err != nil {
			return err
		}
		if in.ParentID != nil {
			ok, err := isActiveBlock(ctx, tx, *in.ParentID)
			if err != nil {
				return err
			}
			if !ok {
				return httpx.Invalid("parentId must be an active block: a bo'lim cannot contain another bo'lim")
			}
		}
		typeID, err := unitType(ctx, tx, in.ParentID == nil)
		if err != nil {
			return err
		}
		name, _ := json.Marshal(in.Name)
		// Without an order the unit goes last among its siblings.
		var sortOrder int
		if in.SortOrder != nil {
			sortOrder = *in.SortOrder
		} else if err := tx.QueryRow(ctx,
			`select coalesce(max(sort_order) + 1, 0) from org_unit where parent_id is not distinct from $1`, in.ParentID).Scan(&sortOrder); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx,
			`insert into org_unit (organization_id, parent_id, name, type_id, sort_order)
			 values ($1, $2, $3, $4, $5) returning id`,
			orgID, in.ParentID, name, typeID, sortOrder).Scan(&id); err != nil {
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

// UpdateUnit changes a unit's name, order or active flag. A unit with members or active
// bo'lims cannot be made inactive: move them first (BR-080).
func (s *Service) UpdateUnit(ctx context.Context, actor, id int64, lang string, in UnitInput) (*Unit, error) {
	if in.ParentID != nil {
		return nil, httpx.Invalid("parentId cannot be changed here; use move")
	}
	if in.Name != nil {
		if err := in.Name.ValidateAll("name"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
	}
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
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
		if in.Active != nil && *in.Active {
			// A bo'lim comes back only under an active block.
			var parentActive bool
			if err := tx.QueryRow(ctx,
				`select coalesce((select p.active from org_unit u join org_unit p on p.id = u.parent_id where u.id = $1), true)`, id).Scan(&parentActive); err != nil {
				return err
			}
			if !parentActive {
				return httpx.Invalid("move the bo'lim to an active block first")
			}
		}
		var name []byte
		if in.Name != nil {
			name, _ = json.Marshal(in.Name)
		}
		tag, err := tx.Exec(ctx,
			`update org_unit
			    set name = coalesce($2, name), sort_order = coalesce($3, sort_order),
			        active = coalesce($4, active), updated_at = now()
			  where id = $1`,
			id, name, in.SortOrder, in.Active)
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

// MoveUnit puts a bo'lim under another block. Blocks stay at the top: moving one under a
// block would make a third level. Role scopes follow at once (BR-092).
func (s *Service) MoveUnit(ctx context.Context, actor, id int64, newParent *int64, lang string) (*Unit, error) {
	var oldParent *int64
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockStructure(ctx, tx); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `select parent_id from org_unit where id = $1`, id).Scan(&oldParent)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		if oldParent == nil {
			return httpx.Invalid("a block cannot be moved; only a bo'lim moves to another block")
		}
		if newParent == nil {
			return httpx.Invalid("parentId must be an active block")
		}
		ok, err := isActiveBlock(ctx, tx, *newParent)
		if err != nil {
			return err
		}
		if !ok {
			return httpx.Invalid("parentId must be an active block")
		}
		if _, err := tx.Exec(ctx, `update org_unit set parent_id = $2, updated_at = now() where id = $1`, id, *newParent); err != nil {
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
		_, err = tx.Exec(ctx,
			`insert into org_unit_closure (ancestor_id, descendant_id, depth)
			 select up.ancestor_id, down.descendant_id, up.depth + down.depth + 1
			   from org_unit_closure up cross join org_unit_closure down
			  where up.descendant_id = $2 and down.ancestor_id = $1`, id, *newParent)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, "org_unit", id, "moved", map[string]any{"from": oldParent, "to": newParent})
	return scanUnit(s.pool.QueryRow(ctx, unitSelect+` where u.id = $1`, id), lang)
}
