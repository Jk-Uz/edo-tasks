package auth

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"github.com/go-chi/chi/v5"

	"edo-backend/internal/config"
	"edo-backend/internal/db"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

// Handler serves /auth/* and /me and provides the authentication middleware.
type Handler struct {
	svc *Service
	cfg config.Session
}

func NewHandler(svc *Service, cfg config.Session) *Handler {
	return &Handler{svc: svc, cfg: cfg}
}

// Routes mounts the endpoints. Providers and login are public.
func (h *Handler) Routes(r chi.Router) {
	r.Get("/auth/providers", h.providers)
	r.Post("/auth/login", h.login)
	r.Post("/auth/logout", h.logout)
	r.Get("/auth/logout", h.logout) // as in the other urban services
	r.Get("/auth/ticket/{code}", h.urbanTicket)
	r.Get("/auth/login/{provider}", h.ssoLogin)
	r.Get("/auth/callback/{provider}", h.ssoCallback)
	r.Post("/auth/callback/{provider}", h.ssoCallback)
	r.With(RequireAuth).Get("/me", h.me)
	r.With(RequireAuth).Patch("/me", h.updateMe)
	h.AdminRoutes(r)
}

func (h *Handler) providers(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Providers(r.Context(), i18n.LangFrom(r.Context()))
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.OK(w, r, list)
}

type loginRequest struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil ||
		req.Login == "" || req.Password == "" {
		response.Error(w, r, response.BadRequest(i18n.CodeBadRequest))
		return
	}
	token, p, err := h.svc.Login(r.Context(), req.Login, req.Password, clientIP(r), r.UserAgent())
	if err != nil {
		response.Error(w, r, err)
		return
	}
	h.setCookie(w, token, int(h.cfg.TTL.Seconds()))
	response.OK(w, r, p)
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Logout(r.Context(), h.readCookie(r), clientIP(r)); err != nil {
		response.Error(w, r, err)
		return
	}
	h.setCookie(w, "", -1)
	if h.svc.UrbanEnabled() {
		if token, _ := h.urbanToken(r); token != "" {
			var who *int64
			if p := PrincipalFrom(r.Context()); p != nil {
				who = &p.EmployeeID
			}
			h.svc.UrbanLogout(r.Context(), token, who, clientIP(r))
			h.setUrbanCookie(w, "", -1)
		}
	}
	response.OK(w, r, true)
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	response.OK(w, r, PrincipalFrom(r.Context()))
}

// updateMe saves the person's interface language; notifications sent outside the system
// (Telegram) use it too.
func (h *Handler) updateMe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Locale string `json:"locale"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || !i18n.Valid(req.Locale) {
		response.Error(w, r, response.BadRequest(i18n.CodeBadRequest))
		return
	}
	p := PrincipalFrom(r.Context())
	if err := h.svc.SetLocale(r.Context(), p.EmployeeID, req.Locale); err != nil {
		response.Error(w, r, err)
		return
	}
	p.Locale = req.Locale
	response.OK(w, r, p)
}

// Authenticate resolves the session cookie and picks the request language: ?lang=,
// then a supported Accept-Language, then the person's saved language, then Uzbek Latin.
// It never rejects on its own — RequireAuth / RequireRole decide — so public routes
// keep working with a stale cookie.
func (h *Handler) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		// A file download is a page navigation and carries no language header, so it may
		// name the language in the address (?lang=ru); that wins over the header.
		lang, explicit := i18n.Parse(r.URL.Query().Get("lang"))
		if !explicit {
			lang, explicit = i18n.Parse(r.Header.Get("Accept-Language"))
		}

		if token := h.readCookie(r); token != "" && !h.bearerWins(r) {
			p, err := h.svc.Resolve(ctx, token)
			switch {
			case err != nil:
				slog.ErrorContext(ctx, "session lookup failed", "err", err)
				response.Error(w, r.WithContext(i18n.WithLang(ctx, lang)), err)
				return
			case p == nil:
				h.setCookie(w, "", -1) // expired or revoked: drop it, continue anonymous
			default:
				ctx = WithPrincipal(ctx, p)
				if !explicit {
					lang = p.Locale
				}
			}
		}
		// No session of our own: the urban.uz token (Bearer header, then urban_at cookie).
		if PrincipalFrom(ctx) == nil && h.svc.UrbanEnabled() {
			if token, fromCookie := h.urbanToken(r); token != "" {
				p, err := h.svc.ResolveUrban(ctx, token)
				switch {
				case err == nil:
					ctx = WithPrincipal(ctx, p)
					if !explicit {
						lang = p.Locale
					}
				case errors.Is(err, errUrbanInvalidToken) && fromCookie:
					h.setUrbanCookie(w, "", -1) // expired: drop it, continue anonymous
				case errors.Is(err, errUrbanInvalidToken):
					ctx = withFailure(ctx, response.Unauthorized(i18n.CodeNoSession))
				default:
					ctx = withFailure(ctx, err) // not registered here, or the SSO is down
				}
			}
		}
		// Who the database changes of this request are logged under (data_change).
		actor := db.Actor{Source: db.SourceApp, IP: clientIP(r), Request: truncate(r.Method+" "+r.URL.Path, 300)}
		if p := PrincipalFrom(ctx); p != nil {
			actor.EmployeeID = p.EmployeeID
		}
		ctx = db.WithActor(ctx, actor)
		next.ServeHTTP(w, r.WithContext(i18n.WithLang(ctx, lang)))
	})
}

type failureKey struct{}

// withFailure remembers why the caller could not be identified; RequireAuth answers with it.
func withFailure(ctx context.Context, err error) context.Context {
	return context.WithValue(ctx, failureKey{}, err)
}

// noPrincipal is the answer to a request that needs a signed-in person and has none.
func noPrincipal(ctx context.Context) error {
	if err, _ := ctx.Value(failureKey{}).(error); err != nil {
		return err
	}
	return response.Unauthorized(i18n.CodeNoSession)
}

// RequireAuth rejects requests without a session.
func RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if PrincipalFrom(r.Context()) == nil {
			response.Error(w, r, noPrincipal(r.Context()))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireRole rejects requests whose caller has none of roles.
func RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := PrincipalFrom(r.Context())
			switch {
			case p == nil:
				response.Error(w, r, noPrincipal(r.Context()))
			case !p.HasRole(roles...):
				response.Error(w, r, response.Forbidden(i18n.CodeForbidden))
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

func (h *Handler) readCookie(r *http.Request) string {
	c, err := r.Cookie(h.cfg.CookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

// setCookie writes the session cookie; maxAge < 0 removes it. SameSite=Strict keeps other
// sites from sending it, which is what protects the JSON API from cross-site requests.
func (h *Handler) setCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     h.cfg.CookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.cfg.Secure,
		SameSite: http.SameSiteStrictMode,
	})
}

// clientIP is the peer address. Behind a reverse proxy this is the proxy's address until
// trusted-proxy handling is configured.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
