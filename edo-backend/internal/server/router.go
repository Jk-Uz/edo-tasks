// Package server builds the HTTP router and wires the services behind it.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auditlog"
	"edo-backend/internal/auth"
	"edo-backend/internal/config"
	"edo-backend/internal/crypt"
	"edo-backend/internal/customfield"
	"edo-backend/internal/dashboard"
	"edo-backend/internal/file"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/notify"
	"edo-backend/internal/org"
	"edo-backend/internal/reestr"
	"edo-backend/internal/reference"
	"edo-backend/internal/report"
	"edo-backend/internal/response"
	"edo-backend/internal/secret"
	"edo-backend/internal/settings"
	"edo-backend/internal/task"
	"edo-backend/internal/telegram"
)

// Deps is everything the router needs.
type Deps struct {
	Pool     *pgxpool.Pool
	Auth     *auth.Service
	Session  config.Session
	Audit    *history.Audit
	Box      *secret.Box       // nil when the installation has no secret key
	Vault    *crypt.Vault      // seals and opens the task content; required
	Tasks    *task.Service     // nil: created here
	Telegram *telegram.Service // nil: no Telegram endpoints
	Files    *file.Service
	Version  string
	DevLogin bool           // development sign-in without a password (config auth.dev-login)
	Reestr   *reestr.Client // population register for the name by PINFL; nil: lookup off
	CORS     config.CORS
}

// New returns the application's HTTP handler.
func New(d Deps) http.Handler {
	authH := auth.NewHandler(d.Auth, d.Session)
	refs := reference.NewService(d.Pool, d.Audit)
	fields := customfield.NewService(d.Pool, d.Audit, d.Vault)

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(recoverer)
	r.Use(accessLog)
	if len(d.CORS.AllowedOrigins) > 0 {
		r.Use(cors.Handler(cors.Options{
			AllowedOrigins:   d.CORS.AllowedOrigins,
			AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
			AllowedHeaders:   []string{"*"},
			ExposedHeaders:   []string{"Content-Disposition", "X-Request-Id"},
			AllowCredentials: true,
			MaxAge:           3600,
		}))
	}

	// Liveness/readiness for Docker and Kubernetes; no session needed.
	r.Get("/healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := d.Pool.Ping(ctx); err != nil {
			response.JSON(w, http.StatusServiceUnavailable, map[string]string{"status": "down"})
			return
		}
		response.JSON(w, http.StatusOK, map[string]string{"status": "up", "version": d.Version})
	})

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(authH.Authenticate)
		authH.Routes(r)
		if d.DevLogin {
			authH.DevRoutes(r)
		}
		settings.NewHandler(settings.NewService(d.Pool, d.Audit, d.Box)).Routes(r)
		reference.NewHandler(refs).Routes(r)
		customfield.NewHandler(fields).Routes(r)
		org.NewHandler(org.NewService(d.Pool, d.Audit, auth.HashPassword).WithRolesFromUrban(d.Auth.UrbanEnabled()).WithReestr(d.Reestr)).Routes(r)
		tasks := d.Tasks
		if tasks == nil {
			tasks = task.NewService(d.Pool, d.Audit, fields, d.Vault)
		}
		task.NewHandler(tasks).Routes(r)
		dash := dashboard.NewService(d.Pool, tasks)
		dashboard.NewHandler(dash).Routes(r)
		report.NewHandler(report.NewService(d.Pool, tasks, fields, dash)).Routes(r)
		if d.Telegram != nil {
			telegram.NewHandler(d.Telegram).Routes(r)
		}
		file.NewHandler(d.Files).Routes(r)
		auditlog.NewHandler(auditlog.NewService(d.Pool, d.Vault)).Routes(r)
		notify.NewHandler(notify.NewService(d.Pool, d.Vault)).Routes(r)

		// Everything the task form and the list filters need, in one call.
		r.With(auth.RequireAuth).Get("/task-form", func(w http.ResponseWriter, r *http.Request) {
			lang := i18n.LangFrom(r.Context())
			out := map[string]any{}
			for name, kind := range map[string]string{"docTypes": "DOC_TYPE", "taskTypes": "TASK_TYPE", "taskForms": "TASK_FORM"} {
				list, err := refs.List(r.Context(), kind, lang, false)
				if err != nil {
					response.Error(w, r, err)
					return
				}
				out[name] = list
			}
			custom, err := fields.List(r.Context(), false)
			if err != nil {
				response.Error(w, r, err)
				return
			}
			out["customFields"] = custom
			// The executor limit (BR-010), so the form can warn before sending.
			var limit int
			err = d.Pool.QueryRow(r.Context(),
				`select coalesce((select (value #>> '{}')::int from system_setting where key = 'task.max_executors'), 50)`).Scan(&limit)
			out["maxExecutors"] = limit
			httpx.Write(w, r, out, err)
		})

		r.NotFound(func(w http.ResponseWriter, r *http.Request) {
			response.Error(w, r, response.NotFound(i18n.CodeNotFound))
		})
		r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			response.Fail(w, r, http.StatusMethodNotAllowed, i18n.CodeMethodNotAllowed, nil)
		})
	})
	return r
}

// recoverer turns a panic into a 500 envelope and logs the stack.
func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				slog.ErrorContext(r.Context(), "panic", "path", r.URL.Path, "panic", rec, "stack", string(debug.Stack()))
				response.Fail(w, r, http.StatusInternalServerError, i18n.CodeInternal, nil)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		slog.InfoContext(r.Context(), "request",
			"method", r.Method, "path", r.URL.Path, "status", ww.Status(),
			"ms", time.Since(start).Milliseconds(), "id", middleware.GetReqID(r.Context()))
	})
}
