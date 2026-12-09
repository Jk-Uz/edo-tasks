// Package config loads configs/application.yml, lays the profile file over it and
// expands ${ENV_VAR:default} placeholders.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	App        App        `yaml:"app"`
	Server     Server     `yaml:"server"`
	Log        Log        `yaml:"log"`
	Datasource Datasource `yaml:"datasource"`
	Migrations Migrations `yaml:"migrations"`
	Auth       Auth       `yaml:"auth"`
	Jobs       Jobs       `yaml:"jobs"`
	Files      Files      `yaml:"files"`
	Telegram   Telegram   `yaml:"telegram"`
	Reestr     Reestr     `yaml:"reestr"`
	CORS       CORS       `yaml:"cors"`
}

// CORS: the browser origins that may call the API with credentials, as in the other urban
// services (a frontend on localhost:3000 against the staging API). Patterns like
// https://*.urban.uz are allowed. Empty: same-origin only.
type CORS struct {
	AllowedOrigins []string `yaml:"allowed-origins"`
}

// Files: where attached files are kept and how they are scanned. Size and type limits
// are settings the administrator changes at run time, not configuration.
type Files struct {
	Storage string `yaml:"storage"` // filesystem (default) | s3
	Path    string `yaml:"path"`    // filesystem: the directory
	S3      S3     `yaml:"s3"`
	// ClamAV: host:port of a clamd daemon; empty means files are not scanned.
	ClamAV string `yaml:"clamav"`
}

type S3 struct {
	Endpoint  string `yaml:"endpoint"` // empty for AWS itself
	Region    string `yaml:"region"`
	Bucket    string `yaml:"bucket"`
	Prefix    string `yaml:"prefix"`
	AccessKey string `yaml:"access-key"`
	SecretKey string `yaml:"secret-key"`
	PathStyle bool   `yaml:"path-style"` // most self-hosted stores need true
}

// Jobs: scheduled work (overdue marks, reminders, Telegram delivery).
type Jobs struct {
	Enabled bool          `yaml:"enabled"`
	Every   time.Duration `yaml:"every"`
}

// Telegram: where the Bot API is. The token itself is a setting the administrator
// stores through the API, not configuration.
type Telegram struct {
	APIURL string `yaml:"api-url"`
}

// Reestr: the state population register, asked for a person's name by PINFL when an
// administrator adds an employee (the same register urban-dashboard-api reads for
// /api/exchange/fiz-own). Without the URLs or the credentials the lookup is off.
type Reestr struct {
	LoginURL   string        `yaml:"login-url"`   // reestr-user-api/anonymous/login
	ServiceURL string        `yaml:"service-url"` // reestr-indv-admin-api/individual/get-individual-full-data
	Username   string        `yaml:"username"`
	Password   string        `yaml:"password"`
	Timeout    time.Duration `yaml:"timeout"`
}

type App struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
}

type Server struct {
	Port            int           `yaml:"port"`
	ReadTimeout     time.Duration `yaml:"read-timeout"`
	WriteTimeout    time.Duration `yaml:"write-timeout"`
	ShutdownTimeout time.Duration `yaml:"shutdown-timeout"`
}

type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

type Datasource struct {
	Host            string `yaml:"host"`
	Port            int    `yaml:"port"`
	Database        string `yaml:"database"`
	Username        string `yaml:"username"`
	Password        string `yaml:"password"`
	Schema          string `yaml:"schema"`
	SSLMode         string `yaml:"ssl-mode"`
	MaxConns        int    `yaml:"max-conns"`
	ApplicationName string `yaml:"application-name"`
}

// URL builds the PostgreSQL connection string; search_path is set to Schema.
func (d Datasource) URL() string {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(d.Username, d.Password),
		Host:   fmt.Sprintf("%s:%d", d.Host, d.Port),
		Path:   "/" + d.Database,
	}
	q := url.Values{}
	q.Set("sslmode", d.SSLMode)
	if d.Schema != "" {
		q.Set("search_path", d.Schema)
	}
	if d.ApplicationName != "" {
		q.Set("application_name", d.ApplicationName)
	}
	if d.MaxConns > 0 {
		q.Set("pool_max_conns", fmt.Sprint(d.MaxConns))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

type Migrations struct {
	Auto bool `yaml:"auto"`
}

type Auth struct {
	// PublicURL is the address users open in the browser (https://edo.example.uz).
	// SSO callback URLs are built from it.
	PublicURL string `yaml:"public-url"`
	// SecretKey: 32 random bytes, base64. Encrypts SSO client secrets and provider tokens.
	// Required only when an SSO provider is used.
	SecretKey      string         `yaml:"secret-key"`
	Session        Session        `yaml:"session"`
	Local          Local          `yaml:"local"`
	BootstrapAdmin BootstrapAdmin `yaml:"bootstrap-admin"`
	// DevLogin turns on development sign-in: anyone who opens the site can sign in as any
	// person without a password. Only for a local or test stand, never with real people.
	DevLogin bool `yaml:"dev-login"`
	// UrbanSSO: the urban.uz sign-in shared with urban-operator-api and the other urban
	// services (user-api). Its access token is accepted from the urban_at cookie or an
	// Authorization: Bearer header.
	UrbanSSO UrbanSSO `yaml:"urban-sso"`
}

type UrbanSSO struct {
	Enabled            bool   `yaml:"enabled"`
	AuthorizeURI       string `yaml:"authorize-uri"` // opened in the browser
	TokenURI           string `yaml:"token-uri"`
	AccountURI         string `yaml:"account-uri"`
	LogoutURI          string `yaml:"logout-uri"`
	ClientID           string `yaml:"client-id"`
	ClientSecret       string `yaml:"client-secret"`
	ClientIDHeaderName string `yaml:"client-id-header-name"`
	// RedirectURI: where the SSO sends the browser back with ?code. Empty: <public-url>/api/v1/auth/callback/urban.
	RedirectURI string        `yaml:"redirect-uri"`
	Timeout     time.Duration `yaml:"timeout"`
	// CacheTTL: how long a checked token is trusted before user-api is asked again.
	CacheTTL          time.Duration `yaml:"cache-ttl"`
	Cookie            UrbanCookie   `yaml:"cookie"`
	AllowBearerHeader bool          `yaml:"allow-bearer-header"`
}

type UrbanCookie struct {
	Name       string        `yaml:"name"`
	Secure     bool          `yaml:"secure"`
	Expiration time.Duration `yaml:"expiration"`
}

type Session struct {
	CookieName string        `yaml:"cookie-name"`
	Secure     bool          `yaml:"secure"`
	TTL        time.Duration `yaml:"ttl"`
}

type Local struct {
	MaxFailedLogins int           `yaml:"max-failed-logins"`
	LockDuration    time.Duration `yaml:"lock-duration"`
}

type BootstrapAdmin struct {
	Login    string `yaml:"login"`
	Password string `yaml:"password"`
	FullName string `yaml:"full-name"`
}

// Load reads <dir>/application.yml and, when profile is not empty, <dir>/application-<profile>.yml over it.
func Load(dir, profile string) (*Config, error) {
	cfg := &Config{}
	if err := loadFile(filepath.Join(dir, "application.yml"), cfg); err != nil {
		return nil, err
	}
	if profile != "" {
		err := loadFile(filepath.Join(dir, "application-"+profile+".yml"), cfg)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func loadFile(path string, into *Config) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	if err := yaml.Unmarshal([]byte(Expand(string(raw), os.LookupEnv)), into); err != nil {
		return fmt.Errorf("config %s: %w", path, err)
	}
	return nil
}

var placeholder = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(?::([^}]*))?\}`)

// Expand replaces ${NAME:default} with the value of NAME, or the default when NAME is not set.
func Expand(s string, lookup func(string) (string, bool)) string {
	return placeholder.ReplaceAllStringFunc(s, func(m string) string {
		parts := placeholder.FindStringSubmatch(m)
		if v, ok := lookup(parts[1]); ok {
			return v
		}
		return parts[2]
	})
}

func (c *Config) validate() error {
	switch {
	case c.Server.Port <= 0:
		return errors.New("config: server.port is required")
	case c.Datasource.Host == "" || c.Datasource.Database == "" || c.Datasource.Username == "":
		return errors.New("config: datasource host, database and username are required")
	case c.Auth.Session.CookieName == "":
		return errors.New("config: auth.session.cookie-name is required")
	case c.Auth.Session.TTL <= 0:
		return errors.New("config: auth.session.ttl must be positive")
	}
	return nil
}
