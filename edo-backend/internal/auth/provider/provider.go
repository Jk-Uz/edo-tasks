// Package provider holds the outside sign-in systems (SSO) the service can use.
//
// A provider only proves who the person is. The service then opens its own session and
// takes roles from its own database, so nothing after sign-in depends on the provider.
//
// To support a new non-standard SSO, implement Provider and Register a driver for it.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
)

// Provider types stored in auth_provider.type.
const (
	TypeLocal  = "LOCAL"
	TypeOIDC   = "OIDC"
	TypeSAML2  = "SAML2"
	TypeCustom = "CUSTOM"
)

var (
	// ErrInvalidCode — the provider rejected the authorization code or returned no usable identity.
	ErrInvalidCode = errors.New("provider: invalid authorization code")
	// ErrUnavailable — the provider could not be reached or answered with a server error.
	ErrUnavailable = errors.New("provider: unavailable")
)

// Identity is what a provider tells us about the person who signed in.
type Identity struct {
	Subject  string // stable id of the account at the provider; required
	PINFL    string
	Username string
	Name     string
	Email    string
	Phone    string
	// Token is the provider's access token, kept (encrypted) only to end the provider session on logout.
	Token string
}

// Flow carries the values of one sign-in attempt between the redirect and the callback.
type Flow struct {
	State       string
	Nonce       string
	Verifier    string // PKCE code verifier
	RedirectURI string // our callback URL registered at the provider
}

// Provider is one configured sign-in system.
type Provider interface {
	// AuthorizeURL is where the browser is sent to sign in.
	AuthorizeURL(f Flow) string
	// Exchange turns the authorization code from the callback into a verified identity.
	Exchange(ctx context.Context, f Flow, code string) (*Identity, error)
	// Logout ends the session at the provider. Providers without such a call return nil.
	Logout(ctx context.Context, token string) error
	// ChecksState reports whether the provider returns our state value on the callback.
	// When false the service still requires its own flow cookie, but cannot compare state.
	ChecksState() bool
}

// Factory builds a provider from its configuration (auth_provider.config with secrets decrypted).
// It must validate the configuration without calling the network.
type Factory func(cfg json.RawMessage, client *http.Client) (Provider, error)

var customDrivers = map[string]Factory{}

// Register adds a CUSTOM driver. Call it from an init function.
func Register(driver string, f Factory) {
	if _, dup := customDrivers[driver]; dup {
		panic("provider: driver registered twice: " + driver)
	}
	customDrivers[driver] = f
}

// Drivers lists the registered CUSTOM drivers.
func Drivers() []string {
	out := make([]string, 0, len(customDrivers))
	for d := range customDrivers {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// ConfigError is a problem in a provider's configuration that the administrator can fix.
type ConfigError struct{ Msg string }

func (e *ConfigError) Error() string { return "provider config: " + e.Msg }

func configErrorf(format string, a ...any) error {
	return &ConfigError{Msg: fmt.Sprintf(format, a...)}
}

// Build creates the provider for a row of auth_provider.
func Build(typ string, cfg json.RawMessage, client *http.Client) (Provider, error) {
	if client == nil {
		client = http.DefaultClient
	}
	switch typ {
	case TypeOIDC:
		return newOIDC(cfg, client)
	case TypeCustom:
		var head struct {
			Driver string `json:"driver"`
		}
		if err := json.Unmarshal(cfg, &head); err != nil {
			return nil, configErrorf("not a JSON object")
		}
		f, ok := customDrivers[head.Driver]
		if !ok {
			return nil, configErrorf("unknown driver %q (available: %v)", head.Driver, Drivers())
		}
		return f(cfg, client)
	case TypeSAML2:
		return nil, configErrorf("SAML2 is not supported in this version")
	default:
		return nil, configErrorf("type %q has no sign-in redirect", typ)
	}
}

// SecretFields are the configuration keys that are stored encrypted and never returned by the API.
var SecretFields = []string{"client_secret"}
