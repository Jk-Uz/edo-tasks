package auth

// The urban.uz sign-in (user-api), accepted the way urban-operator-api and
// urban-concil-application-api accept it:
//
//   - the SSO access token comes in the urban_at cookie (the urban services on one host share
//     it, so a person signed in to one of them is signed in here too) or, when allowed, in
//     Authorization: Bearer — the header wins;
//   - the token is checked at account-uri (Authorization: Bearer + App-Client-Id) and the
//     answer is trusted for cache-ttl;
//   - GET /auth/ticket/{code} exchanges an authorization code for a token and stores it in the
//     cookie, for a frontend that runs the redirect itself; /auth/login/urban and
//     /auth/callback/urban run the redirect on the server.
//
// Unlike those services, EDO keeps its own people and units: the account is matched to an
// active employee by PINFL, and nobody is created here. Roles come only from urban.uz: the
// EDO_* roles of the account are copied at sign-in (urban_roles.go), and an account without
// one is refused with AUTH-NO-ROLE.

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/config"
	"edo-backend/internal/history"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

// UrbanProviderCode is the sign-in method's code in /auth/providers and in the
// /auth/login/{provider} and /auth/callback/{provider} addresses.
const UrbanProviderCode = "urban"

var (
	errUrbanInvalidToken = errors.New("urban sso: token is not valid")
	errUrbanUnavailable  = errors.New("urban sso: unavailable")
)

// UrbanAccount is the part of the user-api account this service uses.
type UrbanAccount struct {
	UserLegacyID string     `json:"userLegacyId"`
	PINFL        string     `json:"pinfl"`
	Username     string     `json:"username"`
	Name         string     `json:"name"`
	Roles        urbanRoles `json:"roles"`
}

// UrbanToken is user-api's answer to the code exchange; /auth/ticket returns it, as the
// other urban services do, for a frontend that sends Authorization: Bearer.
type UrbanToken struct {
	AccessToken      string `json:"access_token"`
	TokenType        string `json:"token_type,omitempty"`
	ExpiresIn        int    `json:"expires_in,omitempty"`
	RefreshToken     string `json:"refresh_token,omitempty"`
	RefreshExpiresIn int    `json:"refresh_expires_in,omitempty"`
}

type urbanCached struct {
	acc   *UrbanAccount
	until time.Time
}

type urbanSSO struct {
	cfg  config.UrbanSSO
	http *http.Client

	mu    sync.Mutex
	cache map[[32]byte]urbanCached // by sha-256 of the token
}

func newUrbanSSO(cfg config.UrbanSSO, client *http.Client) *urbanSSO {
	if cfg.ClientIDHeaderName == "" {
		cfg.ClientIDHeaderName = "App-Client-Id"
	}
	if cfg.Cookie.Name == "" {
		cfg.Cookie.Name = "urban_at"
	}
	if cfg.Cookie.Expiration <= 0 {
		cfg.Cookie.Expiration = 6 * time.Hour
	}
	if cfg.Timeout > 0 {
		c := *client
		c.Timeout = cfg.Timeout
		client = &c
	}
	return &urbanSSO{cfg: cfg, http: client, cache: map[[32]byte]urbanCached{}}
}

func (u *urbanSSO) cached(token string) *UrbanAccount {
	if u.cfg.CacheTTL <= 0 {
		return nil
	}
	key := sha256.Sum256([]byte(token))
	u.mu.Lock()
	defer u.mu.Unlock()
	c, ok := u.cache[key]
	if !ok || time.Now().After(c.until) {
		return nil
	}
	return c.acc
}

func (u *urbanSSO) remember(token string, acc *UrbanAccount) {
	if u.cfg.CacheTTL <= 0 {
		return
	}
	now := time.Now()
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.cache) >= 10000 {
		for k, c := range u.cache {
			if now.After(c.until) {
				delete(u.cache, k)
			}
		}
	}
	u.cache[sha256.Sum256([]byte(token))] = urbanCached{acc: acc, until: now.Add(u.cfg.CacheTTL)}
}

func (u *urbanSSO) forget(token string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	delete(u.cache, sha256.Sum256([]byte(token)))
}

func (u *urbanSSO) request(ctx context.Context, rawURL, token string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(u.cfg.ClientIDHeaderName, u.cfg.ClientID)
	}
	resp, err := u.http.Do(req)
	if err != nil {
		// err may contain the URL, which for the token request holds the client secret.
		slog.WarnContext(ctx, "urban sso request failed", "endpoint", endpointName(rawURL))
		return nil, errUrbanUnavailable
	}
	return resp, nil
}

func endpointName(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil {
		return u.Host + u.Path
	}
	return "?"
}

// account asks user-api who owns token; fresh is false when the answer came from the cache.
func (u *urbanSSO) account(ctx context.Context, token string) (acc *UrbanAccount, fresh bool, err error) {
	if acc := u.cached(token); acc != nil {
		return acc, false, nil
	}
	resp, err := u.request(ctx, u.cfg.AccountURI, token)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 500:
		return nil, false, errUrbanUnavailable
	case resp.StatusCode != http.StatusOK:
		return nil, false, errUrbanInvalidToken
	}
	acc = &UrbanAccount{}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(acc); err != nil || acc.UserLegacyID == "" {
		return nil, false, errUrbanInvalidToken
	}
	u.remember(token, acc)
	return acc, true, nil
}

// exchange trades an authorization code for an access token.
func (u *urbanSSO) exchange(ctx context.Context, code string) (*UrbanToken, error) {
	q := url.Values{
		"client_id":     {u.cfg.ClientID},
		"client_secret": {u.cfg.ClientSecret},
		"grant_type":    {"authorization_code"},
		"code":          {code},
	}
	// The secret travels in the query string because that is what user-api expects; never log this URL.
	resp, err := u.request(ctx, u.cfg.TokenURI+"?"+q.Encode(), "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return nil, errUrbanUnavailable
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		// user-api says why (wrong secret, used code, other redirect address…): keep it for the log.
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		slog.WarnContext(ctx, "urban sso refused the sign-in code", "status", resp.StatusCode,
			"body", strings.TrimSpace(string(body)), "secretSet", u.cfg.ClientSecret != "")
		return nil, errUrbanInvalidToken
	}
	var tok UrbanToken
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tok) != nil || tok.AccessToken == "" {
		return nil, errUrbanInvalidToken
	}
	return &tok, nil
}

// logout ends the SSO session of token. Failures are only logged: signing out here goes on.
func (u *urbanSSO) logout(ctx context.Context, token string) {
	u.forget(token)
	if u.cfg.LogoutURI == "" {
		return
	}
	resp, err := u.request(ctx, u.cfg.LogoutURI, token)
	if err != nil {
		return
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		slog.WarnContext(ctx, "urban sso logout refused", "status", resp.StatusCode)
	}
}

// ---------- service ----------

// UrbanEnabled reports whether the urban.uz sign-in is on.
func (s *Service) UrbanEnabled() bool { return s.urban != nil }

// UrbanConfig returns the urban.uz sign-in settings (meaningful only when enabled).
func (s *Service) UrbanConfig() config.UrbanSSO {
	if s.urban == nil {
		return config.UrbanSSO{}
	}
	return s.urban.cfg
}

func urbanError(err error) error {
	switch {
	case errors.Is(err, errUrbanInvalidToken):
		return response.Unauthorized(i18n.CodeNoSession)
	case errors.Is(err, errUrbanUnavailable):
		return &response.AppError{Status: http.StatusServiceUnavailable, Code: i18n.CodeSSOUnavailable}
	}
	return err
}

// ResolveUrban returns the person behind an urban.uz access token. A token user-api does not
// accept gives errUrbanInvalidToken (unwrapped, so the caller can drop the cookie); an
// account with no active employee of that PINFL gives 403 AUTH-NOT-REGISTERED.
func (s *Service) ResolveUrban(ctx context.Context, token string) (*Principal, error) {
	acc, fresh, err := s.urban.account(ctx, token)
	if err != nil {
		if errors.Is(err, errUrbanInvalidToken) {
			return nil, err
		}
		return nil, urbanError(err)
	}
	if acc.PINFL == "" {
		return nil, response.Forbidden(i18n.CodeNotRegistered)
	}
	p := &Principal{}
	err = s.pool.QueryRow(ctx,
		`select id, full_name, login, locale from employee where pinfl = $1 and status = 'ACTIVE'`,
		acc.PINFL).Scan(&p.EmployeeID, &p.FullName, &p.Login, &p.Locale)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, response.Forbidden(i18n.CodeNotRegistered)
	}
	if err != nil {
		return nil, err
	}
	if fresh {
		// Once per cache period, not on every request.
		if err := s.syncUrbanRole(ctx, p.EmployeeID, acc.Roles); err != nil {
			return nil, err
		}
	}
	if p.Roles, err = s.roles(ctx, p.EmployeeID); err != nil {
		return nil, err
	}
	if len(p.Roles) == 0 {
		// Registered here, but the SSO administrator has not given them an EDO_* role.
		return nil, response.Forbidden(i18n.CodeNoRole)
	}
	return p, nil
}

// UrbanAuthorizeURL is the SSO sign-in page to send the browser to.
func (s *Service) UrbanAuthorizeURL() string {
	u, err := url.Parse(s.urban.cfg.AuthorizeURI)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Set("client_id", s.urban.cfg.ClientID)
	q.Set("redirect_uri", s.urbanRedirectURI())
	q.Set("response_type", "code")
	u.RawQuery = q.Encode()
	return u.String()
}

func (s *Service) urbanRedirectURI() string {
	if s.urban.cfg.RedirectURI != "" {
		return s.urban.cfg.RedirectURI
	}
	return strings.TrimRight(s.cfg.PublicURL, "/") + callbackPath + "/" + UrbanProviderCode
}

// UrbanTicket exchanges an authorization code for an access token and finds the person.
// The sign-in, or the refusal, is written to the audit log.
func (s *Service) UrbanTicket(ctx context.Context, code, ip string) (*UrbanToken, *Principal, error) {
	if code == "" {
		return nil, nil, response.BadRequest(i18n.CodeBadRequest)
	}
	tok, err := s.urban.exchange(ctx, code)
	if err != nil {
		if errors.Is(err, errUrbanInvalidToken) {
			return nil, nil, response.Unauthorized(i18n.CodeSSOFailed)
		}
		return nil, nil, urbanError(err)
	}
	token := tok.AccessToken
	p, err := s.ResolveUrban(ctx, token)
	if err != nil {
		var ae *response.AppError
		if errors.As(err, &ae) && (ae.Code == i18n.CodeNotRegistered || ae.Code == i18n.CodeNoRole) {
			details := map[string]any{"provider": UrbanProviderCode, "reason": "no active employee with this pinfl"}
			if ae.Code == i18n.CodeNoRole {
				details["reason"] = "no EDO_* role in urban.uz"
			}
			if acc := s.urban.cached(token); acc != nil {
				details["subject"], details["name"] = acc.UserLegacyID, acc.Name
			}
			s.audit.Write(ctx, history.Entry{Action: history.ActionLoginRefused, IP: ip, Details: details})
		}
		if errors.Is(err, errUrbanInvalidToken) {
			err = response.Unauthorized(i18n.CodeSSOFailed)
		}
		return nil, nil, err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &p.EmployeeID, Action: history.ActionLogin, IP: ip,
		Details: map[string]any{"provider": UrbanProviderCode}})
	return tok, p, nil
}

// UrbanLogout ends the SSO session behind token.
func (s *Service) UrbanLogout(ctx context.Context, token string, employeeID *int64, ip string) {
	s.urban.logout(ctx, token)
	if employeeID != nil {
		s.audit.Write(ctx, history.Entry{ActorID: employeeID, Action: history.ActionLogout, IP: ip,
			Details: map[string]any{"provider": UrbanProviderCode}})
	}
}
