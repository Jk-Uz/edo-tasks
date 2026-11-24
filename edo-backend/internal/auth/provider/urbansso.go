package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// UrbanLab SSO ("user-api"): sign-in with E-imzo happens on the SSO's own page; this
// service never sees the key. The protocol resembles OAuth2 but is not OIDC:
//
//  1. browser → authorize_uri                         → back to us with ?code=...
//  2. GET token_uri?client_id&client_secret&grant_type=authorization_code&code  → access_token
//  3. GET account_uri   (Authorization: Bearer, <client_id_header>: client_id)   → account JSON
//  4. GET logout_uri    (same headers)                                           → ends the SSO session
//
// The account is matched to our employee by PINFL. Roles in the account are ignored:
// EDO roles carry a unit scope and are managed by this installation's administrator.
func init() { Register("urbansso", newUrbanSSO) }

type urbanConfig struct {
	AuthorizeURI   string `json:"authorize_uri"`
	TokenURI       string `json:"token_uri"`
	AccountURI     string `json:"account_uri"`
	LogoutURI      string `json:"logout_uri"`
	ClientID       string `json:"client_id"`
	ClientSecret   string `json:"client_secret"`
	ClientIDHeader string `json:"client_id_header"` // default App-Client-Id
	// Extra query parameters for the authorize page, if the SSO needs any beyond
	// client_id, redirect_uri, response_type=code and state.
	AuthorizeParams map[string]string `json:"authorize_params"`
	// Set true only if the SSO returns our state parameter on the redirect back.
	ReturnsState bool `json:"returns_state"`
}

type urbanSSO struct {
	cfg    urbanConfig
	client *http.Client
}

func newUrbanSSO(raw json.RawMessage, client *http.Client) (Provider, error) {
	var c urbanConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, configErrorf("not a JSON object")
	}
	for name, v := range map[string]string{
		"authorize_uri": c.AuthorizeURI, "token_uri": c.TokenURI, "account_uri": c.AccountURI,
	} {
		u, err := url.Parse(v)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, configErrorf("%s must be an http(s) URL", name)
		}
	}
	if c.ClientID == "" || c.ClientSecret == "" {
		return nil, configErrorf("client_id and client_secret are required")
	}
	if c.ClientIDHeader == "" {
		c.ClientIDHeader = "App-Client-Id"
	}
	return &urbanSSO{cfg: c, client: client}, nil
}

func (p *urbanSSO) ChecksState() bool { return p.cfg.ReturnsState }

func (p *urbanSSO) AuthorizeURL(f Flow) string {
	u, _ := url.Parse(p.cfg.AuthorizeURI)
	q := u.Query()
	q.Set("client_id", p.cfg.ClientID)
	q.Set("redirect_uri", f.RedirectURI)
	q.Set("response_type", "code")
	q.Set("state", f.State)
	for k, v := range p.cfg.AuthorizeParams {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// urbanAccount is the part of the account JSON this service uses.
type urbanAccount struct {
	UserLegacyID string `json:"userLegacyId"`
	UserID       *int64 `json:"userId"`
	PINFL        string `json:"pinfl"`
	Username     string `json:"username"`
	Name         string `json:"name"`
	Phone        string `json:"phone"`
}

func (p *urbanSSO) Exchange(ctx context.Context, _ Flow, code string) (*Identity, error) {
	q := url.Values{
		"client_id":     {p.cfg.ClientID},
		"client_secret": {p.cfg.ClientSecret},
		"grant_type":    {"authorization_code"},
		"code":          {code},
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	// The secret travels in the query string because that is what this SSO expects;
	// never log this URL.
	if err := p.getJSON(ctx, p.cfg.TokenURI+"?"+q.Encode(), "", &tok); err != nil {
		return nil, err
	}
	if tok.AccessToken == "" {
		return nil, fmt.Errorf("%w: no access_token", ErrInvalidCode)
	}

	var acc urbanAccount
	if err := p.getJSON(ctx, p.cfg.AccountURI, tok.AccessToken, &acc); err != nil {
		return nil, err
	}
	// PINFL identifies the person across systems; fall back to the SSO's own ids.
	subject := acc.PINFL
	if subject == "" {
		subject = acc.UserLegacyID
	}
	if subject == "" && acc.UserID != nil {
		subject = fmt.Sprint(*acc.UserID)
	}
	if subject == "" {
		return nil, fmt.Errorf("%w: account has no identifier", ErrInvalidCode)
	}
	return &Identity{
		Subject: subject, PINFL: acc.PINFL, Username: acc.Username,
		Name: acc.Name, Phone: acc.Phone, Token: tok.AccessToken,
	}, nil
}

func (p *urbanSSO) Logout(ctx context.Context, token string) error {
	if p.cfg.LogoutURI == "" || token == "" {
		return nil
	}
	var out struct {
		Data bool `json:"data"`
	}
	return p.getJSON(ctx, p.cfg.LogoutURI, token, &out)
}

// getJSON performs a GET and decodes the JSON answer. bearer is optional.
func (p *urbanSSO) getJSON(ctx context.Context, rawURL, bearer string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
		req.Header.Set(p.cfg.ClientIDHeader, p.cfg.ClientID)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		// err may contain the URL with the client secret; do not wrap it.
		return fmt.Errorf("%w: request failed", ErrUnavailable)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 500:
		return fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return fmt.Errorf("%w: status %d", ErrInvalidCode, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(into); err != nil {
		return fmt.Errorf("%w: unreadable answer", ErrInvalidCode)
	}
	return nil
}
