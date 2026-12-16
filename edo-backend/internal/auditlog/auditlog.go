// Package auditlog lets the administrator read the audit log (section 12.2): sign-ins,
// file downloads, refused access, and changes to references, roles and settings; and
// the data_change log, where the database itself records every changed row.
// The audit log is written by package history, data_change by triggers (migration 20);
// neither can be changed.
package auditlog

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/httpx"
	"edo-backend/internal/response"
)

type Line struct {
	ID         int64           `json:"id"`
	At         time.Time       `json:"at"`
	ActorID    *int64          `json:"actorId"`
	Actor      *string         `json:"actor"` // null: the system or someone unknown
	Action     string          `json:"action"`
	ObjectType *string         `json:"objectType"`
	ObjectID   *string         `json:"objectId"`
	Details    json.RawMessage `json:"details"`
	IP         *string         `json:"ip"`
}

type Filter struct {
	Action  string
	ActorID int64
	From    string // yyyy-mm-dd, inclusive
	To      string
}

type Service struct {
	pool *pgxpool.Pool
	v    *crypt.Vault
}

func NewService(pool *pgxpool.Pool, v *crypt.Vault) *Service { return &Service{pool: pool, v: v} }

func (s *Service) List(ctx context.Context, f Filter, page, size int) ([]Line, int64, error) {
	for _, d := range []string{f.From, f.To} {
		if d == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", d); err != nil {
			return nil, 0, httpx.Invalid("from and to must be dates like 2026-12-31")
		}
	}
	// Days are the installation's days.
	tz := `(select coalesce((select value #>> '{}' from system_setting where key = 'app.timezone'), 'Asia/Tashkent'))`
	where := `($1 = '' or l.action = $1) and ($2 = 0 or l.actor_id = $2)
		and ($3 = '' or l.at >= $3::date::timestamp at time zone ` + tz + `)
		and ($4 = '' or l.at < ($4::date + 1)::timestamp at time zone ` + tz + `)`
	args := []any{f.Action, f.ActorID, f.From, f.To}
	var total int64
	if err := s.pool.QueryRow(ctx, `select count(*) from audit_log l where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		select l.id, l.at, l.actor_id, e.full_name, l.action, l.object_type, l.object_id, l.details, l.ip
		  from audit_log l left join employee e on e.id = l.actor_id
		 where `+where+` order by l.id desc limit $5 offset $6`, append(args, size, page*size)...)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (l Line, err error) {
		var details []byte
		if err = r.Scan(&l.ID, &l.At, &l.ActorID, &l.Actor, &l.Action, &l.ObjectType, &l.ObjectID, &details, &l.IP); err != nil {
			return
		}
		l.Details, err = s.v.OpenFields(crypt.AuditDetailsValue, details) // a file name is sealed
		return
	})
	return list, total, err
}

// Actions lists the actions that occur in the log, for the filter.
func (s *Service) Actions(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `select distinct action from audit_log order by action`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Change is one line of the data_change log: one row of one table, before and after.
type Change struct {
	ID         int64           `json:"id"`
	At         time.Time       `json:"at"`
	TxID       int64           `json:"txId"` // changes made together share it
	Table      string          `json:"table"`
	Op         string          `json:"op"` // INSERT, UPDATE, DELETE, TRUNCATE
	RowID      *string         `json:"rowId"`
	OldRow     json.RawMessage `json:"oldRow"`
	NewRow     json.RawMessage `json:"newRow"`
	ActorID    *int64          `json:"actorId"`
	Actor      *string         `json:"actor"`
	Source     string          `json:"source"` // APP, SYSTEM, DB (directly in the database)
	Request    *string         `json:"request"`
	IP         *string         `json:"ip"`
	DBUser     string          `json:"dbUser"`
	AppName    *string         `json:"appName"`
	ClientAddr *string         `json:"clientAddr"`
}

type ChangeFilter struct {
	Table   string
	RowID   string
	Op      string
	Source  string
	ActorID int64
	From    string // yyyy-mm-dd, inclusive
	To      string
}

// Changes lists the data_change log, newest first.
func (s *Service) Changes(ctx context.Context, f ChangeFilter, page, size int) ([]Change, int64, error) {
	for _, d := range []string{f.From, f.To} {
		if d == "" {
			continue
		}
		if _, err := time.Parse("2006-01-02", d); err != nil {
			return nil, 0, httpx.Invalid("from and to must be dates like 2026-12-31")
		}
	}
	tz := `(select coalesce((select value #>> '{}' from system_setting where key = 'app.timezone'), 'Asia/Tashkent'))`
	where := `($1 = '' or c.table_name = $1) and ($2 = '' or c.row_id = $2) and ($3 = '' or c.op = $3)
		and ($4 = '' or c.source = $4) and ($5 = 0 or c.actor_id = $5)
		and ($6 = '' or c.at >= $6::date::timestamp at time zone ` + tz + `)
		and ($7 = '' or c.at < ($7::date + 1)::timestamp at time zone ` + tz + `)`
	args := []any{f.Table, f.RowID, f.Op, f.Source, f.ActorID, f.From, f.To}
	var total int64
	if err := s.pool.QueryRow(ctx, `select count(*) from data_change c where `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, `
		select c.id, c.at, c.tx_id, c.table_name, c.op, c.row_id, c.old_row, c.new_row, c.actor_id, e.full_name,
		       c.source, c.request, c.ip, c.db_user, c.app_name, host(c.client_addr)
		  from data_change c left join employee e on e.id = c.actor_id
		 where `+where+` order by c.id desc limit $8 offset $9`, append(args, size, page*size)...)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (c Change, err error) {
		var oldRow, newRow []byte
		err = r.Scan(&c.ID, &c.At, &c.TxID, &c.Table, &c.Op, &c.RowID, &oldRow, &newRow, &c.ActorID, &c.Actor,
			&c.Source, &c.Request, &c.IP, &c.DBUser, &c.AppName, &c.ClientAddr)
		if oldRow != nil {
			c.OldRow = oldRow
		}
		if newRow != nil {
			c.NewRow = newRow
		}
		return
	})
	return list, total, err
}

// ChangedTables lists the tables that occur in the data_change log, for the filter.
func (s *Service) ChangedTables(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `select distinct table_name from data_change order by table_name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Routes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireRole(auth.RoleAdmin))
		r.Get("/audit-log", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			actor, _ := strconv.ParseInt(q.Get("actorId"), 10, 64)
			page, size := httpx.Page(r)
			list, total, err := h.svc.List(r.Context(), Filter{Action: q.Get("action"), ActorID: actor, From: q.Get("from"), To: q.Get("to")}, page, size)
			if err != nil {
				response.Error(w, r, err)
				return
			}
			response.Page(w, r, list, &response.Paging{Page: page, Size: size, Total: total})
		})
		r.Get("/audit-log/actions", func(w http.ResponseWriter, r *http.Request) {
			list, err := h.svc.Actions(r.Context())
			httpx.Write(w, r, list, err)
		})
		r.Get("/data-changes", func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			actor, _ := strconv.ParseInt(q.Get("actorId"), 10, 64)
			page, size := httpx.Page(r)
			list, total, err := h.svc.Changes(r.Context(), ChangeFilter{
				Table: q.Get("table"), RowID: q.Get("rowId"), Op: q.Get("op"), Source: q.Get("source"),
				ActorID: actor, From: q.Get("from"), To: q.Get("to"),
			}, page, size)
			if err != nil {
				response.Error(w, r, err)
				return
			}
			response.Page(w, r, list, &response.Paging{Page: page, Size: size, Total: total})
		})
		r.Get("/data-changes/tables", func(w http.ResponseWriter, r *http.Request) {
			list, err := h.svc.ChangedTables(r.Context())
			httpx.Write(w, r, list, err)
		})
	})
}
