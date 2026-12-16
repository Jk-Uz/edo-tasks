// Package settings manages the installation's settings: the administrator changes them
// through the API, each key with its own validation.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"time"
	_ "time/tzdata" // time zone names must resolve on any host

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/numbering"
	"edo-backend/internal/response"
	"edo-backend/internal/secret"
)

// Keys.
const (
	KeyTimezone       = "app.timezone"
	KeyNumberTemplate = "task.number_template"
	KeyMaxExecutors   = "task.max_executors"
	KeyReminderTime   = "reminder.time"
	KeyLateInterval   = "reminder.late_interval_days"
	// KeyLateRecipients: who gets late reminders (FR-033): EXECUTORS (each executor still
	// owing a result, daily), GIVER (a daily digest of their overdue tasks), HEADS (a daily
	// digest of the overdue tasks in their vertical). At least one.
	KeyLateRecipients = "reminder.late_recipients"
	KeyFileMaxSizeMB  = "file.max_size_mb"
	KeyFileTypes      = "file.allowed_types"
	KeySystemName     = "branding.system_name"
	KeyTelegramOn     = "telegram.enabled"
	KeyTelegramDetail = "telegram.detail_level"
	// KeyTelegramToken is stored encrypted and never returned; "" removes it.
	KeyTelegramToken = "telegram.bot_token"
)

const secretMask = "********"

// secretKeys are stored encrypted and shown masked.
var secretKeys = map[string]bool{KeyTelegramToken: true}

var (
	timeRe  = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	tokenRe = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{20,100}$`)
	extRe   = regexp.MustCompile(`^[a-z0-9]{1,10}$`)
)

// problem is a refused value, as a message code (SET-...) the administrator reads in
// their own language.
type problem struct {
	code   string
	params map[string]string
}

func (p problem) Error() string { return p.code }

// bad makes a problem; kv are parameter name and value pairs.
func bad(code string, kv ...string) error {
	p := problem{code: code, params: map[string]string{}}
	for i := 0; i+1 < len(kv); i += 2 {
		p.params[kv[i]] = kv[i+1]
	}
	return p
}

func intBetween(lo, hi int) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		var n int
		if json.Unmarshal(raw, &n) != nil || n < lo || n > hi {
			return bad("SET-NUMBER", "min", fmt.Sprint(lo), "max", fmt.Sprint(hi))
		}
		return nil
	}
}

func str(check func(string) error) func(json.RawMessage) error {
	return func(raw json.RawMessage) error {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return bad("SET-TEXT")
		}
		return check(s)
	}
}

// validators: a key not listed here cannot be set through the API.
var validators = map[string]func(json.RawMessage) error{
	KeyTimezone: str(func(s string) error {
		if _, err := time.LoadLocation(s); err != nil || s == "" || s == "Local" {
			return bad("SET-TIMEZONE")
		}
		return nil
	}),
	KeyNumberTemplate: str(func(s string) error {
		if _, err := numbering.Parse(s); err != nil {
			return bad("SET-TEMPLATE")
		}
		return nil
	}),
	KeyMaxExecutors: intBetween(1, 500),
	KeyReminderTime: str(func(s string) error {
		if !timeRe.MatchString(s) {
			return bad("SET-TIME")
		}
		return nil
	}),
	KeyLateInterval: intBetween(1, 30),
	KeyLateRecipients: func(raw json.RawMessage) error {
		var list []string
		if json.Unmarshal(raw, &list) != nil || len(list) == 0 {
			return bad("SET-RECIPIENTS")
		}
		seen := map[string]bool{}
		for _, r := range list {
			if (r != "EXECUTORS" && r != "GIVER" && r != "HEADS") || seen[r] {
				return bad("SET-RECIPIENTS")
			}
			seen[r] = true
		}
		return nil
	},
	KeyFileMaxSizeMB: intBetween(1, 1024),
	KeyFileTypes: func(raw json.RawMessage) error {
		var list []string
		if json.Unmarshal(raw, &list) != nil || len(list) == 0 || len(list) > 50 {
			return bad("SET-EXTS")
		}
		for _, e := range list {
			if !extRe.MatchString(e) {
				return bad("SET-EXT", "ext", e)
			}
		}
		return nil
	},
	KeySystemName: func(raw json.RawMessage) error {
		var t i18n.Text
		if json.Unmarshal(raw, &t) != nil || t.Validate("value") != nil {
			return bad("SET-NAME")
		}
		return nil
	},
	KeyTelegramOn: func(raw json.RawMessage) error {
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return bad("SET-BOOL")
		}
		return nil
	},
	KeyTelegramToken: str(func(s string) error {
		if s != "" && !tokenRe.MatchString(s) {
			return bad("SET-TOKEN")
		}
		return nil
	}),
	// Still accepted, so the settings screen keeps working, but it changes nothing: the
	// task text never goes to Telegram, only the notice and a link (data-encryption.md, D36).
	KeyTelegramDetail: str(func(s string) error {
		if s != "MINIMAL" && s != "FULL" {
			return bad("SET-DETAIL")
		}
		return nil
	}),
}

type Service struct {
	pool  *pgxpool.Pool
	audit *history.Audit
	box   *secret.Box // nil: secret settings cannot be stored
}

func NewService(pool *pgxpool.Pool, audit *history.Audit, box *secret.Box) *Service {
	return &Service{pool: pool, audit: audit, box: box}
}

// All returns every setting the API manages.
func (s *Service) All(ctx context.Context) (map[string]json.RawMessage, error) {
	rows, err := s.pool.Query(ctx, `select key, value from system_setting`)
	if err != nil {
		return nil, err
	}
	out := map[string]json.RawMessage{}
	var key string
	var value []byte
	_, err = pgx.ForEachRow(rows, []any{&key, &value}, func() error {
		if _, known := validators[key]; known {
			out[key] = append(json.RawMessage(nil), value...)
			if secretKeys[key] {
				out[key] = json.RawMessage(`"` + secretMask + `"`)
				if string(value) == `""` {
					out[key] = json.RawMessage(`""`)
				}
			}
		}
		return nil
	})
	return out, err
}

// Get reads one setting into v. A missing key leaves v untouched.
func (s *Service) Get(ctx context.Context, key string, v any) error {
	var raw []byte
	err := s.pool.QueryRow(ctx, `select value from system_setting where key = $1`, key).Scan(&raw)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// Set validates and stores one setting.
func (s *Service) Set(ctx context.Context, actor int64, key string, value json.RawMessage) error {
	check, ok := validators[key]
	if !ok {
		return httpx.NotFound()
	}
	if len(value) == 0 {
		return httpx.Invalid("value is required")
	}
	if secretKeys[key] && string(value) == `"`+secretMask+`"` {
		return nil // the masked value sent back unchanged: keep what is stored
	}
	if err := check(value); err != nil {
		var p problem
		if errors.As(err, &p) {
			return &response.AppError{Status: http.StatusBadRequest, Code: p.code, Params: p.params}
		}
		return httpx.Invalid("%s: %v", key, err)
	}
	if key == KeyTimezone {
		// The database computes "today" in this zone, so it must know the name too.
		var tz string
		json.Unmarshal(value, &tz)
		var known bool
		if err := s.pool.QueryRow(ctx, `select exists (select 1 from pg_timezone_names where name = $1)`, tz).Scan(&known); err != nil {
			return err
		}
		if !known {
			return &response.AppError{Status: http.StatusBadRequest, Code: "SET-TIMEZONE"}
		}
	}
	if secretKeys[key] {
		var plain string
		json.Unmarshal(value, &plain)
		if plain != "" {
			sealed, err := s.box.Seal(plain)
			if errors.Is(err, secret.ErrNoKey) {
				return &response.AppError{Status: http.StatusServiceUnavailable, Code: i18n.CodeSSONotConfigured, Err: err}
			}
			if err != nil {
				return err
			}
			value, _ = json.Marshal(sealed)
		}
	}
	var old []byte
	err := s.pool.QueryRow(ctx,
		`with prev as (select value from system_setting where key = $1)
		 insert into system_setting (key, value, updated_by, updated_at) values ($1, $2, $3, now())
		 on conflict (key) do update set value = excluded.value, updated_by = excluded.updated_by, updated_at = now()
		 returning (select value from prev)`, key, []byte(value), actor).Scan(&old)
	if err != nil {
		return err
	}
	details := map[string]any{"old": json.RawMessage(old), "new": value}
	if secretKeys[key] {
		details = map[string]any{"secret": true} // never write a secret to the audit log
	}
	s.audit.Write(ctx, history.Entry{ActorID: &actor, Action: history.ActionSettingChanged,
		ObjectType: "system_setting", ObjectID: key, Details: details})
	return nil
}

// Branding is what the login page shows before anyone signs in.
type Branding struct {
	SystemName string    `json:"systemName"` // in the request language
	Names      i18n.Text `json:"names"`
	// LogoURL is where the logo image is, or empty when the installation has none.
	LogoURL string `json:"logoUrl,omitempty"`
}

func (s *Service) Branding(ctx context.Context, lang string) (*Branding, error) {
	b := &Branding{Names: i18n.Text{i18n.Uz: "EDO"}}
	if err := s.Get(ctx, KeySystemName, &b.Names); err != nil {
		return nil, err
	}
	b.SystemName = b.Names.In(lang)
	var logo int64
	if err := s.Get(ctx, "branding.logo_file_id", &logo); err != nil {
		return nil, err
	}
	if logo != 0 {
		b.LogoURL = fmt.Sprintf("/api/v1/public/logo?v=%d", logo) // a new logo gets a new address, so caches refresh
	}
	return b, nil
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Routes(r chi.Router) {
	r.Get("/public/branding", h.branding)
	r.Route("/settings", func(r chi.Router) {
		r.Use(auth.RequireRole(auth.RoleAdmin))
		r.Get("/", h.all)
		r.Put("/{key}", h.set)
		r.Post("/number-template/preview", h.previewTemplate)
	})
}

func (h *Handler) branding(w http.ResponseWriter, r *http.Request) {
	b, err := h.svc.Branding(r.Context(), i18n.LangFrom(r.Context()))
	httpx.Write(w, r, b, err)
}

func (h *Handler) all(w http.ResponseWriter, r *http.Request) {
	all, err := h.svc.All(r.Context())
	httpx.Write(w, r, all, err)
}

func (h *Handler) set(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Value json.RawMessage `json:"value"`
	}
	if !httpx.Decode(w, r, &body) {
		return
	}
	err := h.svc.Set(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID, chi.URLParam(r, "key"), body.Value)
	httpx.Write(w, r, true, err)
}

// previewTemplate shows what numbers a template would produce, before it is saved.
func (h *Handler) previewTemplate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Template string `json:"template"`
		DocCode  string `json:"docCode"`
	}
	if !httpx.Decode(w, r, &body) {
		return
	}
	tpl, err := numbering.Parse(body.Template)
	if err != nil {
		response.Error(w, r, httpx.Invalid("%v", err))
		return
	}
	if body.DocCode == "" {
		body.DocCode = "RT"
	}
	now := time.Now()
	examples := []string{tpl.Render(body.DocCode, now, 1), tpl.Render(body.DocCode, now, 142)}
	response.OK(w, r, map[string]any{"examples": examples})
}

// Keys lists the setting keys the API accepts (for documentation and tests).
func Keys() []string {
	out := make([]string, 0, len(validators))
	for k := range validators {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
