package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/config"
	"edo-backend/internal/db"
	"edo-backend/internal/history"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
	"edo-backend/internal/secret"
)

const localProviderCode = "local"

// Service implements sign-in, sessions and the first-administrator bootstrap.
type Service struct {
	pool  *pgxpool.Pool
	cfg   config.Auth
	audit *history.Audit
	// dummyHash is verified when the login is unknown, so a wrong login takes as long as a wrong password.
	dummyHash string

	// SSO. box is nil when the installation has no secret key; SSO is then unavailable.
	box        *secret.Box
	httpClient *http.Client // calls to providers
	mu         sync.Mutex
	built      map[int64]builtProvider // providers by auth_provider.id, rebuilt when the row changes

	urban *urbanSSO // nil when the urban.uz sign-in is off
}

// NewService creates the service. box may be nil (no SSO). httpClient nil means a default
// client with a 10-second timeout.
func NewService(pool *pgxpool.Pool, cfg config.Auth, audit *history.Audit, box *secret.Box, httpClient *http.Client) (*Service, error) {
	dummy, err := HashPassword("not-a-real-password")
	if err != nil {
		return nil, err
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}
	s := &Service{pool: pool, cfg: cfg, audit: audit, dummyHash: dummy,
		box: box, httpClient: httpClient, built: map[int64]builtProvider{}}
	if u := cfg.UrbanSSO; u.Enabled {
		if u.AccountURI == "" || u.ClientID == "" {
			return nil, errors.New("auth.urban-sso: account-uri and client-id are required when it is enabled")
		}
		s.urban = newUrbanSSO(u, httpClient)
	}
	return s, nil
}

// Provider is a sign-in method offered on the login page.
type Provider struct {
	Code string `json:"code"`
	Type string `json:"type"`
	Name string `json:"name"`
}

// Providers lists the enabled sign-in methods, names in lang.
func (s *Service) Providers(ctx context.Context, lang string) ([]Provider, error) {
	rows, err := s.pool.Query(ctx,
		`select code, type, coalesce(nullif(display_name ->> $1, ''), display_name ->> 'uz')
		   from auth_provider where enabled order by sort_order, id`, lang)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Provider, error) {
		var p Provider
		return p, row.Scan(&p.Code, &p.Type, &p.Name)
	})
	if err != nil || s.urban == nil {
		return list, err
	}
	// Opened as /auth/login/urban, like any outside provider.
	return append(list, Provider{Code: UrbanProviderCode, Type: "URBAN_SSO", Name: i18n.T(lang, "AUTH-URBAN-SSO", nil)}), nil
}

// Login checks login and password and opens a session. It returns the cookie token.
func (s *Service) Login(ctx context.Context, login, password, ip, userAgent string) (string, *Principal, error) {
	login = strings.TrimSpace(login)

	var providerID int64
	var enabled bool
	err := s.pool.QueryRow(ctx, `select id, enabled from auth_provider where code = $1`, localProviderCode).
		Scan(&providerID, &enabled)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", nil, err
	}
	if !enabled {
		return "", nil, response.Forbidden(i18n.CodeLocalDisabled)
	}

	var (
		employeeID  int64
		hash        *string
		status      string
		lockedUntil *time.Time
	)
	err = s.pool.QueryRow(ctx,
		`select id, password_hash, status, locked_until from employee where lower(login) = lower($1)`, login).
		Scan(&employeeID, &hash, &status, &lockedUntil)
	switch {
	case errors.Is(err, pgx.ErrNoRows), err == nil && (hash == nil || status != "ACTIVE"):
		VerifyPassword(password, s.dummyHash) // keep the response time the same as for a wrong password
		s.audit.Write(ctx, history.Entry{Action: history.ActionLoginFailed, IP: ip,
			Details: map[string]any{"login": login, "reason": "unknown or inactive"}})
		return "", nil, response.Unauthorized(i18n.CodeInvalidCredentials)
	case err != nil:
		return "", nil, err
	}

	if lockedUntil != nil && lockedUntil.After(time.Now()) {
		minutes := int(math.Ceil(time.Until(*lockedUntil).Minutes()))
		return "", nil, &response.AppError{Status: http.StatusLocked, Code: i18n.CodeLocked,
			Params: map[string]string{"minutes": fmt.Sprint(minutes)}}
	}

	ok, err := VerifyPassword(password, *hash)
	if err != nil {
		return "", nil, fmt.Errorf("employee %d: %w", employeeID, err)
	}
	if !ok {
		return "", nil, s.failedAttempt(ctx, employeeID, login, ip)
	}
	// Only administrators sign in with a password; everyone else signs in through urban.uz
	// (docs/employee-roles-spec.md D7). The answer is the same as for a wrong password.
	var admin bool
	if err := s.pool.QueryRow(ctx,
		`select exists (select 1 from role_assignment where employee_id = $1 and role = 'ADMIN'
		                  and (valid_from is null or valid_from <= edo_today()) and (valid_to is null or valid_to >= edo_today()))`,
		employeeID).Scan(&admin); err != nil {
		return "", nil, err
	}
	if !admin {
		s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionLoginFailed, IP: ip,
			Details: map[string]any{"login": login, "reason": "password sign-in is for administrators only"}})
		return "", nil, response.Unauthorized(i18n.CodeInvalidCredentials)
	}

	var token string
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			`update employee set failed_logins = 0, locked_until = null where id = $1`, employeeID); err != nil {
			return err
		}
		token, err = s.openSession(ctx, tx, employeeID, providerID, "", ip, userAgent)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionLogin, IP: ip,
		Details: map[string]any{"provider": localProviderCode}})

	p, err := s.Resolve(ctx, token)
	if err != nil {
		return "", nil, err
	}
	return token, p, nil
}

// failedAttempt counts a wrong password and locks the account once the limit is reached.
func (s *Service) failedAttempt(ctx context.Context, employeeID int64, login, ip string) error {
	var locked bool
	err := s.pool.QueryRow(ctx,
		`update employee
		    set locked_until  = case when failed_logins + 1 >= $2 then now() + $3::interval else locked_until end,
		        failed_logins = case when failed_logins + 1 >= $2 then 0 else failed_logins + 1 end
		  where id = $1
		returning locked_until is not null and locked_until > now()`,
		employeeID, s.cfg.Local.MaxFailedLogins, s.cfg.Local.LockDuration.String()).Scan(&locked)
	if err != nil {
		return err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionLoginFailed, IP: ip,
		Details: map[string]any{"login": login, "reason": "wrong password"}})
	if locked {
		s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionAccountLocked, IP: ip})
	}
	return response.Unauthorized(i18n.CodeInvalidCredentials)
}

// Resolve returns the person behind a session token, or nil when the session is
// unknown, expired, revoked, or the person is no longer active.
func (s *Service) Resolve(ctx context.Context, token string) (*Principal, error) {
	if token == "" {
		return nil, nil
	}
	hash := sha256.Sum256([]byte(token))
	p := &Principal{}
	var stale bool
	err := s.pool.QueryRow(ctx,
		`select s.id, e.id, e.full_name, e.login, e.locale, s.last_seen_at < now() - interval '1 minute'
		   from auth_session s
		   join employee e on e.id = s.employee_id
		  where s.token_hash = $1 and s.revoked_at is null and s.expires_at > now() and e.status = 'ACTIVE'`,
		hash[:]).Scan(&p.SessionID, &p.EmployeeID, &p.FullName, &p.Login, &p.Locale, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	if p.Roles, err = s.roles(ctx, p.EmployeeID); err != nil {
		return nil, err
	}

	if stale {
		if _, err := s.pool.Exec(ctx, `update auth_session set last_seen_at = now() where id = $1`, p.SessionID); err != nil {
			slog.WarnContext(ctx, "session touch failed", "err", err)
		}
	}
	return p, nil
}

// roles returns the person's roles valid today.
func (s *Service) roles(ctx context.Context, employeeID int64) ([]Role, error) {
	rows, err := s.pool.Query(ctx,
		`select role, scope_unit_id
		   from role_assignment
		  where employee_id = $1
		    and (valid_from is null or valid_from <= edo_today())
		    and (valid_to is null or valid_to >= edo_today())
		  order by role, scope_unit_id nulls first`, employeeID)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Role, error) {
		var r Role
		return r, row.Scan(&r.Role, &r.ScopeUnitID)
	})
	if list == nil {
		list = []Role{}
	}
	return list, err
}

// execer is satisfied by both the pool and a transaction.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// openSession stores a new session and returns its cookie token. providerToken (may be
// empty) is the provider's own token, kept encrypted to end the provider session on logout.
func (s *Service) openSession(ctx context.Context, q execer, employeeID, providerID int64, providerToken, ip, userAgent string) (string, error) {
	token, tokenHash, err := newToken()
	if err != nil {
		return "", err
	}
	var sealed *string
	if providerToken != "" {
		v, err := s.box.Seal(providerToken)
		if err != nil {
			return "", err
		}
		sealed = &v
	}
	_, err = q.Exec(ctx,
		`insert into auth_session (employee_id, provider_id, token_hash, provider_token, expires_at, ip, user_agent)
		 values ($1, $2, $3, $4, now() + $5::interval, nullif($6, ''), nullif($7, ''))`,
		employeeID, providerID, tokenHash, sealed, s.cfg.Session.TTL.String(), ip, truncate(userAgent, 500))
	return token, err
}

// Logout revokes the session behind token and, when the provider supports it, ends the
// provider's session too. A provider failure does not keep our session alive.
func (s *Service) Logout(ctx context.Context, token, ip string) error {
	if token == "" {
		return nil
	}
	hash := sha256.Sum256([]byte(token))
	var employeeID, providerID int64
	var sealed *string
	// The provider token is read and erased in one statement: it is of no use after logout.
	err := s.pool.QueryRow(ctx,
		`with old as (select id, provider_token from auth_session
		               where token_hash = $1 and revoked_at is null for update)
		 update auth_session s set revoked_at = now(), provider_token = null
		   from old where s.id = old.id
		 returning s.employee_id, s.provider_id, old.provider_token`, hash[:]).
		Scan(&employeeID, &providerID, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionLogout, IP: ip})
	if sealed != nil {
		s.providerLogout(ctx, providerID, *sealed)
	}
	return nil
}

// BootstrapAdmin creates the first administrator from configuration, but only while the
// installation has no active administrator. It does nothing when login or password is empty.
func (s *Service) BootstrapAdmin(ctx context.Context) error {
	b := s.cfg.BootstrapAdmin
	if b.Login == "" || b.Password == "" {
		return nil
	}
	var exists bool
	err := s.pool.QueryRow(ctx,
		`select exists (
		     select 1 from role_assignment ra join employee e on e.id = ra.employee_id
		      where ra.role = 'ADMIN' and e.status = 'ACTIVE'
		        and (ra.valid_to is null or ra.valid_to >= edo_today()))`).Scan(&exists)
	if err != nil || exists {
		return err
	}
	hash, err := HashPassword(b.Password)
	if err != nil {
		return err
	}
	name := b.FullName
	if name == "" {
		name = "Administrator"
	}
	var id int64
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx,
			`insert into employee (full_name, login, password_hash) values ($1, $2, $3) returning id`,
			name, b.Login, hash).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `insert into role_assignment (employee_id, role) values ($1, 'ADMIN')`, id)
		return err
	})
	if err != nil {
		return fmt.Errorf("bootstrap admin: %w", err)
	}
	s.audit.Write(ctx, history.Entry{Action: history.ActionAdminBootstrap, ObjectType: "employee", ObjectID: fmt.Sprint(id)})
	slog.Info("first administrator created", "login", b.Login)
	return nil
}

// SetLocale saves a person's interface language.
func (s *Service) SetLocale(ctx context.Context, employeeID int64, locale string) error {
	_, err := s.pool.Exec(ctx, `update employee set locale = $2, updated_at = now() where id = $1`, employeeID, locale)
	return err
}

// newToken returns a random session token and the hash that is stored for it.
func newToken() (token string, hash []byte, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	return token, sum[:], nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
