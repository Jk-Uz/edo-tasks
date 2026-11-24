// Package auditlog lets the administrator read the audit log (section 12.2): sign-ins,
// file downloads, refused access, and changes to references, roles and settings.
// The log itself is written by package history and can never be changed.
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

type Service struct{ pool *pgxpool.Pool }

func NewService(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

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
		err = r.Scan(&l.ID, &l.At, &l.ActorID, &l.Actor, &l.Action, &l.ObjectType, &l.ObjectID, &details, &l.IP)
		l.Details = details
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
	})
}
