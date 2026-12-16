// Package notify serves a person's in-app notifications. Other packages create them by
// inserting into the notification table inside their own transactions, so a notification
// exists exactly when the action it reports was committed.
package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

type Notification struct {
	ID     int64  `json:"id"`
	Type   string `json:"type"` // NTF-01 ... NTF-17
	TaskID *int64 `json:"taskId"`
	// Text is the message in the reader's language.
	Text      string          `json:"text"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"createdAt"`
	Read      bool            `json:"read"`
}

type Service struct {
	pool *pgxpool.Pool
	v    *crypt.Vault
}

func NewService(pool *pgxpool.Pool, v *crypt.Vault) *Service { return &Service{pool: pool, v: v} }

// Text renders a notification's message: the template for its type with the payload's
// values in the {placeholders}.
func Text(lang, typ string, payload []byte) string {
	raw := map[string]any{}
	json.Unmarshal(payload, &raw)
	params := map[string]string{}
	for k, v := range raw {
		switch x := v.(type) {
		case string:
			params[k] = x
		case float64:
			params[k] = fmt.Sprintf("%v", x)
		}
	}
	return i18n.T(lang, typ, params)
}

// List returns the person's notifications, newest first.
func (s *Service) List(ctx context.Context, employeeID int64, unreadOnly bool, lang string, page, size int) ([]Notification, int64, error) {
	var total int64
	if err := s.pool.QueryRow(ctx,
		`select count(*) from notification where recipient_id = $1 and (not $2 or read_at is null)`,
		employeeID, unreadOnly).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx,
		`select id, type, task_id, payload, created_at, read_at is not null
		   from notification where recipient_id = $1 and (not $2 or read_at is null)
		  order by id desc limit $3 offset $4`, employeeID, unreadOnly, size, page*size)
	if err != nil {
		return nil, 0, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (n Notification, err error) {
		var payload []byte
		if err = r.Scan(&n.ID, &n.Type, &n.TaskID, &payload, &n.CreatedAt, &n.Read); err != nil {
			return
		}
		// A comment or a reason in the payload is sealed (D7); the reader may read it.
		if payload, err = s.v.OpenFields(crypt.NotificationValue, payload); err != nil {
			return
		}
		n.Payload = payload
		n.Text = Text(lang, n.Type, payload)
		return
	})
	return list, total, err
}

func (s *Service) UnreadCount(ctx context.Context, employeeID int64) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `select count(*) from notification where recipient_id = $1 and read_at is null`, employeeID).Scan(&n)
	return n, err
}

// MarkRead marks one of the person's own notifications as read.
func (s *Service) MarkRead(ctx context.Context, employeeID, id int64) error {
	tag, err := s.pool.Exec(ctx,
		`update notification set read_at = coalesce(read_at, now()) where id = $1 and recipient_id = $2`, id, employeeID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return httpx.NotFound()
	}
	return nil
}

func (s *Service) MarkAllRead(ctx context.Context, employeeID int64) (int64, error) {
	tag, err := s.pool.Exec(ctx, `update notification set read_at = now() where recipient_id = $1 and read_at is null`, employeeID)
	return tag.RowsAffected(), err
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Routes(r chi.Router) {
	r.Route("/notifications", func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Get("/", h.list)
		r.Get("/unread-count", h.unread)
		r.Post("/read-all", h.readAll)
		r.Post("/{id}/read", h.read)
	})
}

func me(r *http.Request) int64 { return auth.PrincipalFrom(r.Context()).EmployeeID }

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	page, size := httpx.Page(r)
	list, total, err := h.svc.List(r.Context(), me(r), r.URL.Query().Get("unread") == "true", i18n.LangFrom(r.Context()), page, size)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.Page(w, r, list, &response.Paging{Page: page, Size: size, Total: total})
}

func (h *Handler) unread(w http.ResponseWriter, r *http.Request) {
	n, err := h.svc.UnreadCount(r.Context(), me(r))
	httpx.Write(w, r, map[string]int64{"count": n}, err)
}

func (h *Handler) read(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	httpx.Write(w, r, true, h.svc.MarkRead(r.Context(), me(r), id))
}

func (h *Handler) readAll(w http.ResponseWriter, r *http.Request) {
	n, err := h.svc.MarkAllRead(r.Context(), me(r))
	httpx.Write(w, r, map[string]int64{"marked": n}, err)
}
