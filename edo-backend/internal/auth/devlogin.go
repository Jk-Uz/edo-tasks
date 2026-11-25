package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"edo-backend/internal/db"
	"edo-backend/internal/history"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

// Development sign-in: a list of the installation's people with their roles, and signing
// in as any of them without a password, so a tester can switch between a task giver, an
// executor, a head and an administrator in one browser. It exists only when the
// configuration turns it on (auth.dev-login, EDO_DEV_LOGIN=true); otherwise the routes are
// not mounted at all. Never turn it on where real people work.

// DevUser is one person offered for development sign-in.
type DevUser struct {
	Login    string   `json:"login"`
	FullName string   `json:"fullName"`
	Roles    []string `json:"roles"`
	Position *string  `json:"position,omitempty"`
}

// DevRoutes mounts /auth/dev/*. The caller mounts them only when development sign-in is on.
func (h *Handler) DevRoutes(r chi.Router) {
	r.Get("/auth/dev/users", h.devUsers)
	r.Post("/auth/dev/login", h.devLogin)
}

func (h *Handler) devUsers(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.DevUsers(r.Context(), i18n.LangFrom(r.Context()))
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.OK(w, r, list)
}

func (h *Handler) devLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Login string `json:"login"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || strings.TrimSpace(req.Login) == "" {
		response.Error(w, r, response.BadRequest(i18n.CodeBadRequest))
		return
	}
	// Switching from inside the system: the current session ends, a new one starts.
	if old := h.readCookie(r); old != "" {
		if err := h.svc.Logout(r.Context(), old, clientIP(r)); err != nil {
			response.Error(w, r, err)
			return
		}
	}
	token, p, err := h.svc.DevLogin(r.Context(), req.Login, clientIP(r), r.UserAgent())
	if err != nil {
		response.Error(w, r, err)
		return
	}
	h.setCookie(w, token, int(h.cfg.TTL.Seconds()))
	response.OK(w, r, p)
}

// DevUsers lists active people who hold at least one role today, with their main position.
func (s *Service) DevUsers(ctx context.Context, lang string) ([]DevUser, error) {
	rows, err := s.pool.Query(ctx,
		`select e.login, e.full_name,
		        array_agg(distinct ra.role order by ra.role),
		        (select coalesce(p.name->>$1, p.name->>'uz') from employment m join job_position p on p.id = m.position_id
		          where m.employee_id = e.id and m.is_primary and (m.end_date is null or m.end_date >= edo_today()) limit 1)
		   from employee e
		   join role_assignment ra on ra.employee_id = e.id
		  where e.status = 'ACTIVE' and e.login is not null
		    and (ra.valid_from is null or ra.valid_from <= edo_today())
		    and (ra.valid_to is null or ra.valid_to >= edo_today())
		  group by e.id
		  order by e.full_name`, lang)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DevUser, error) {
		var u DevUser
		return u, row.Scan(&u.Login, &u.FullName, &u.Roles, &u.Position)
	})
	if list == nil {
		list = []DevUser{}
	}
	return list, err
}

// DevLogin opens a session for an active person without a password. Recorded in the audit
// log like any sign-in, marked as a development one.
func (s *Service) DevLogin(ctx context.Context, login, ip, userAgent string) (string, *Principal, error) {
	var providerID int64
	if err := s.pool.QueryRow(ctx, `select id from auth_provider where code = $1`, localProviderCode).Scan(&providerID); err != nil {
		return "", nil, err
	}
	var employeeID int64
	err := s.pool.QueryRow(ctx, `select id from employee where lower(login) = lower($1) and status = 'ACTIVE'`, strings.TrimSpace(login)).Scan(&employeeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, response.Unauthorized(i18n.CodeInvalidCredentials)
	}
	if err != nil {
		return "", nil, err
	}
	var token string
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		token, err = s.openSession(ctx, tx, employeeID, providerID, "", ip, userAgent)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionLogin, IP: ip,
		Details: map[string]any{"provider": "dev"}})
	p, err := s.Resolve(ctx, token)
	if err != nil {
		return "", nil, err
	}
	return token, p, nil
}
