package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/auth/provider"
	"edo-backend/internal/history"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
	"edo-backend/internal/secret"
)

// flowTTL is how long a person has to finish signing in at the provider.
const flowTTL = 10 * time.Minute

// Ways to link a provider account to an employee on first sign-in (config key "auto_link").
const (
	autoLinkPINFL = "pinfl"
	autoLinkEmail = "email"
)

type providerRow struct {
	ID        int64
	Code      string
	Type      string
	Config    json.RawMessage // secrets still encrypted
	Enabled   bool
	UpdatedAt time.Time
}

type builtProvider struct {
	updatedAt time.Time
	p         provider.Provider
}

// flowState travels in an encrypted cookie between the redirect to the provider and the callback.
type flowState struct {
	Provider string `json:"p"`
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	ReturnTo string `json:"r"`
	Expires  int64  `json:"e"`
}

func ssoNotConfigured(err error) error {
	return &response.AppError{Status: http.StatusServiceUnavailable, Code: i18n.CodeSSONotConfigured, Err: err}
}

// ssoProvider loads an enabled outside provider by code and returns it ready to use.
func (s *Service) ssoProvider(ctx context.Context, code string) (*providerRow, provider.Provider, error) {
	if s.box == nil {
		return nil, nil, ssoNotConfigured(secret.ErrNoKey)
	}
	if s.cfg.PublicURL == "" {
		return nil, nil, ssoNotConfigured(errors.New("auth.public-url is empty"))
	}
	row := &providerRow{}
	err := s.pool.QueryRow(ctx,
		`select id, code, type, config, enabled, updated_at from auth_provider where code = $1`, code).
		Scan(&row.ID, &row.Code, &row.Type, &row.Config, &row.Enabled, &row.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (!row.Enabled || row.Type == provider.TypeLocal) {
		return nil, nil, response.NotFound(i18n.CodeProviderNotFound)
	}
	if err != nil {
		return nil, nil, err
	}
	p, err := s.build(row)
	if err != nil {
		return nil, nil, ssoNotConfigured(err)
	}
	return row, p, nil
}

// build returns the provider for row, reusing the previous instance while the row is unchanged.
func (s *Service) build(row *providerRow) (provider.Provider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b, ok := s.built[row.ID]; ok && b.updatedAt.Equal(row.UpdatedAt) {
		return b.p, nil
	}
	plain, err := s.openSecrets(row.Config)
	if err != nil {
		return nil, err
	}
	p, err := provider.Build(row.Type, plain, s.httpClient)
	if err != nil {
		return nil, err
	}
	s.built[row.ID] = builtProvider{updatedAt: row.UpdatedAt, p: p}
	return p, nil
}

// openSecrets returns cfg with its encrypted fields decrypted.
func (s *Service) openSecrets(cfg json.RawMessage) (json.RawMessage, error) {
	m := map[string]any{}
	if err := json.Unmarshal(cfg, &m); err != nil {
		return nil, err
	}
	for _, f := range provider.SecretFields {
		if v, ok := m[f].(string); ok && secret.IsSealed(v) {
			plain, err := s.box.Open(v)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
			m[f] = plain
		}
	}
	return json.Marshal(m)
}

func (s *Service) callbackURL(code string) string {
	return strings.TrimRight(s.cfg.PublicURL, "/") + "/api/v1/auth/callback/" + code
}

// BeginSSO starts a sign-in at an outside provider. It returns the address to send the
// browser to and the value of the flow cookie that must come back with the callback.
func (s *Service) BeginSSO(ctx context.Context, code, returnTo string) (redirectURL, flowCookie string, err error) {
	_, p, err := s.ssoProvider(ctx, code)
	if err != nil {
		return "", "", err
	}
	fs := flowState{
		Provider: code, State: randomString(24), Nonce: randomString(24), Verifier: randomString(48),
		ReturnTo: safeReturnTo(returnTo), Expires: time.Now().Add(flowTTL).Unix(),
	}
	raw, _ := json.Marshal(fs)
	flowCookie, err = s.box.Seal(string(raw))
	if err != nil {
		return "", "", err
	}
	redirectURL = p.AuthorizeURL(provider.Flow{
		State: fs.State, Nonce: fs.Nonce, Verifier: fs.Verifier, RedirectURI: s.callbackURL(code),
	})
	if redirectURL == "" {
		return "", "", &response.AppError{Status: http.StatusServiceUnavailable, Code: i18n.CodeSSOUnavailable}
	}
	return redirectURL, flowCookie, nil
}

// CompleteSSO finishes a sign-in: checks the flow, asks the provider who signed in, finds
// that person among our employees and opens a session. returnTo is where to send the browser.
func (s *Service) CompleteSSO(ctx context.Context, code, flowCookie, state, authCode, ip, userAgent string) (token, returnTo string, err error) {
	row, p, err := s.ssoProvider(ctx, code)
	if err != nil {
		return "", "", err
	}
	failed := func(reason string) error {
		s.audit.Write(ctx, history.Entry{Action: history.ActionLoginFailed, IP: ip,
			Details: map[string]any{"provider": code, "reason": reason}})
		return response.Unauthorized(i18n.CodeSSOFailed)
	}

	// The flow cookie proves this browser started the sign-in a few minutes ago.
	raw, err := s.box.Open(flowCookie)
	if err != nil {
		return "", "", failed("no sign-in in progress")
	}
	var fs flowState
	if json.Unmarshal([]byte(raw), &fs) != nil || fs.Provider != code || time.Now().Unix() > fs.Expires {
		return "", "", failed("sign-in expired")
	}
	if p.ChecksState() && subtle.ConstantTimeCompare([]byte(state), []byte(fs.State)) != 1 {
		return "", "", failed("state mismatch")
	}
	if authCode == "" {
		return "", "", failed("no authorization code")
	}

	id, err := p.Exchange(ctx, provider.Flow{
		State: fs.State, Nonce: fs.Nonce, Verifier: fs.Verifier, RedirectURI: s.callbackURL(code),
	}, authCode)
	switch {
	case errors.Is(err, provider.ErrUnavailable):
		slog.WarnContext(ctx, "sso provider unavailable", "provider", code, "err", err)
		return "", "", &response.AppError{Status: http.StatusServiceUnavailable, Code: i18n.CodeSSOUnavailable}
	case err != nil:
		slog.WarnContext(ctx, "sso sign-in rejected", "provider", code, "err", err)
		return "", "", failed("provider rejected the sign-in")
	}

	employeeID, err := s.employeeFor(ctx, row, id, ip)
	if err != nil {
		return "", "", err
	}
	token, err = s.openSession(ctx, s.pool, employeeID, row.ID, id.Token, ip, userAgent)
	if err != nil {
		return "", "", err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionLogin, IP: ip,
		Details: map[string]any{"provider": code}})
	return token, fs.ReturnTo, nil
}

// employeeFor finds the active employee behind a provider identity. An account already
// linked is used as is; otherwise the provider's auto_link setting may link it by PINFL
// or e-mail. Nobody is ever created here: the administrator registers staff first.
func (s *Service) employeeFor(ctx context.Context, row *providerRow, id *provider.Identity, ip string) (int64, error) {
	refuse := func(reason string) (int64, error) {
		s.audit.Write(ctx, history.Entry{Action: history.ActionLoginRefused, IP: ip, Details: map[string]any{
			"provider": row.Code, "subject": id.Subject, "name": id.Name, "reason": reason}})
		return 0, response.Forbidden(i18n.CodeNotRegistered)
	}

	var employeeID int64
	var status string
	err := s.pool.QueryRow(ctx,
		`select e.id, e.status from employee_identity i join employee e on e.id = i.employee_id
		  where i.provider_id = $1 and i.external_subject = $2`, row.ID, id.Subject).Scan(&employeeID, &status)
	switch {
	case err == nil && status != "ACTIVE":
		return refuse("employee is not active")
	case err == nil:
		return employeeID, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, err
	}

	var cfg struct {
		AutoLink string `json:"auto_link"`
	}
	json.Unmarshal(row.Config, &cfg)
	var query, value string
	switch cfg.AutoLink {
	case autoLinkPINFL:
		query, value = `select id from employee where pinfl = $1 and status = 'ACTIVE'`, id.PINFL
	case autoLinkEmail:
		query, value = `select id from employee where lower(email) = lower($1) and status = 'ACTIVE'`, id.Email
	default:
		return refuse("account is not linked")
	}
	if value == "" {
		return refuse("provider gave no " + cfg.AutoLink)
	}
	// pinfl and e-mail are unique, so at most one employee matches.
	err = s.pool.QueryRow(ctx, query, value).Scan(&employeeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse("no active employee with this " + cfg.AutoLink)
	}
	if err != nil {
		return 0, err
	}
	if _, err := s.pool.Exec(ctx,
		`insert into employee_identity (employee_id, provider_id, external_subject) values ($1, $2, $3)
		 on conflict (provider_id, external_subject) do nothing`, employeeID, row.ID, id.Subject); err != nil {
		return 0, err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &employeeID, Action: history.ActionIdentityLinked, IP: ip,
		ObjectType: "employee", ObjectID: fmt.Sprint(employeeID),
		Details: map[string]any{"provider": row.Code, "by": cfg.AutoLink}})
	return employeeID, nil
}

// providerLogout ends the provider's own session. Best effort: failures are only logged.
func (s *Service) providerLogout(ctx context.Context, providerID int64, sealedToken string) {
	token, err := s.box.Open(sealedToken)
	if err != nil {
		slog.WarnContext(ctx, "provider token unreadable", "err", err)
		return
	}
	row := &providerRow{}
	err = s.pool.QueryRow(ctx,
		`select id, code, type, config, enabled, updated_at from auth_provider where id = $1`, providerID).
		Scan(&row.ID, &row.Code, &row.Type, &row.Config, &row.Enabled, &row.UpdatedAt)
	if err != nil || row.Type == provider.TypeLocal {
		return
	}
	p, err := s.build(row)
	if err != nil {
		return
	}
	if err := p.Logout(ctx, token); err != nil {
		slog.WarnContext(ctx, "provider logout failed", "provider", row.Code, "err", err)
	}
}

// safeReturnTo keeps only local paths, so the callback cannot be used to send people to another site.
func safeReturnTo(p string) string {
	if len(p) == 0 || p[0] != '/' || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n") {
		return "/"
	}
	return p
}

func randomString(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system random source failing is not recoverable
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
