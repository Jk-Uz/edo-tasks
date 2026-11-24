package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// oidcConfig is auth_provider.config for type OIDC (Okta, Keycloak, Microsoft Entra, ...).
type oidcConfig struct {
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	ClientSecret string   `json:"client_secret"`
	Scopes       []string `json:"scopes"` // default: openid profile email

	// Which token claims carry the person's data. Defaults in newOIDC.
	SubjectClaim  string `json:"subject_claim"`
	PINFLClaim    string `json:"pinfl_claim"`
	UsernameClaim string `json:"username_claim"`
	NameClaim     string `json:"name_claim"`
	EmailClaim    string `json:"email_claim"`
	PhoneClaim    string `json:"phone_claim"`
}

type oidcProvider struct {
	cfg    oidcConfig
	client *http.Client

	// Discovery calls the issuer, so it runs on first use, not when the row is saved.
	mu       sync.Mutex
	endpoint *oauth2.Endpoint
	verifier *oidc.IDTokenVerifier
}

func newOIDC(raw json.RawMessage, client *http.Client) (Provider, error) {
	var c oidcConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, configErrorf("not a JSON object")
	}
	u, err := url.Parse(c.Issuer)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, configErrorf("issuer must be an http(s) URL")
	}
	if c.ClientID == "" {
		return nil, configErrorf("client_id is required")
	}
	if c.ClientSecret == "" {
		return nil, configErrorf("client_secret is required")
	}
	if len(c.Scopes) == 0 {
		c.Scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	def := func(p *string, v string) {
		if *p == "" {
			*p = v
		}
	}
	def(&c.SubjectClaim, "sub")
	def(&c.PINFLClaim, "pinfl")
	def(&c.UsernameClaim, "preferred_username")
	def(&c.NameClaim, "name")
	def(&c.EmailClaim, "email")
	def(&c.PhoneClaim, "phone_number")
	return &oidcProvider{cfg: c, client: client}, nil
}

func (p *oidcProvider) ChecksState() bool { return true }

func (p *oidcProvider) discover(ctx context.Context) (*oauth2.Endpoint, *oidc.IDTokenVerifier, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.endpoint != nil {
		return p.endpoint, p.verifier, nil
	}
	prov, err := oidc.NewProvider(oidc.ClientContext(ctx, p.client), p.cfg.Issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: discovery: %v", ErrUnavailable, err)
	}
	ep := prov.Endpoint()
	p.endpoint = &ep
	p.verifier = prov.Verifier(&oidc.Config{ClientID: p.cfg.ClientID})
	return p.endpoint, p.verifier, nil
}

func (p *oidcProvider) oauth(ep oauth2.Endpoint, redirectURI string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: p.cfg.ClientID, ClientSecret: p.cfg.ClientSecret,
		Endpoint: ep, RedirectURL: redirectURI, Scopes: p.cfg.Scopes,
	}
}

func (p *oidcProvider) AuthorizeURL(f Flow) string {
	ep, _, err := p.discover(context.Background())
	if err != nil {
		return "" // the caller reports the provider as unavailable
	}
	return p.oauth(*ep, f.RedirectURI).AuthCodeURL(f.State,
		oidc.Nonce(f.Nonce), oauth2.S256ChallengeOption(f.Verifier))
}

func (p *oidcProvider) Exchange(ctx context.Context, f Flow, code string) (*Identity, error) {
	ep, verifier, err := p.discover(ctx)
	if err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, p.client)
	tok, err := p.oauth(*ep, f.RedirectURI).Exchange(ctx, code, oauth2.VerifierOption(f.Verifier))
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && re.Response != nil && re.Response.StatusCode < 500 {
			return nil, fmt.Errorf("%w: %v", ErrInvalidCode, re.ErrorCode)
		}
		return nil, fmt.Errorf("%w: token: %v", ErrUnavailable, err)
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		return nil, fmt.Errorf("%w: no id_token", ErrInvalidCode)
	}
	idToken, err := verifier.Verify(ctx, rawID) // signature, issuer, audience, expiry
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidCode, err)
	}
	if idToken.Nonce != f.Nonce {
		return nil, fmt.Errorf("%w: nonce mismatch", ErrInvalidCode)
	}
	var claims map[string]any
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("%w: claims: %v", ErrInvalidCode, err)
	}
	str := func(name string) string {
		switch v := claims[name].(type) {
		case string:
			return strings.TrimSpace(v)
		case float64:
			return fmt.Sprintf("%.0f", v)
		}
		return ""
	}
	id := &Identity{
		Subject:  str(p.cfg.SubjectClaim),
		PINFL:    str(p.cfg.PINFLClaim),
		Username: str(p.cfg.UsernameClaim),
		Name:     str(p.cfg.NameClaim),
		Email:    str(p.cfg.EmailClaim),
		Phone:    str(p.cfg.PhoneClaim),
	}
	// An address the provider has not verified must not be used to match a person.
	if verified, ok := claims["email_verified"].(bool); ok && !verified {
		id.Email = ""
	}
	if id.Subject == "" {
		return nil, fmt.Errorf("%w: claim %q is empty", ErrInvalidCode, p.cfg.SubjectClaim)
	}
	return id, nil
}

// Logout: the service only ends its own session; the provider's session is left alone.
func (p *oidcProvider) Logout(context.Context, string) error { return nil }
