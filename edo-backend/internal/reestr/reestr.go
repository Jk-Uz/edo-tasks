// Package reestr finds a person in the state population register by PINFL, the same
// register urban-dashboard-api reads for /api/exchange/fiz-own: a login at
// reestr-user-api gives a token, and reestr-indv-admin-api returns the person.
//
// Only the name is used by EDO. The register's answer carries far more (passport,
// address, contacts); it is never logged or stored.
package reestr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"edo-backend/internal/config"
)

var (
	// ErrOff: the register's address or credentials are not configured.
	ErrOff = errors.New("reestr: not configured")
	// ErrNotFound: the register has nobody with this PINFL.
	ErrNotFound = errors.New("reestr: person not found")
)

// Person is a person's name as the register has it.
type Person struct {
	PINFL      string
	LastName   Name
	FirstName  Name
	MiddleName Name
	BirthDate  string
}

// Name is one name in the register's languages.
type Name struct {
	Uz string `json:"uz"`
	Ru string `json:"ru"`
	En string `json:"en"`
}

// FullName joins the names in the order they are written in Uzbekistan:
// last, first, middle. lang "ru" takes the Russian spelling, anything else the Uzbek one.
// The register writes names in capitals; they come back as names are written in EDO:
// "ABDURAXIMOV MUXAMMADYUSUF MAXAMMATJON O'G'LI" → "Abduraximov Muxammadyusuf Maxammatjon o'g'li".
func (p *Person) FullName(lang string) string {
	pick := func(n Name) string {
		if lang == "ru" && n.Ru != "" {
			return n.Ru
		}
		if n.Uz != "" {
			return n.Uz
		}
		return n.Ru
	}
	var parts []string
	for _, n := range []Name{p.LastName, p.FirstName, p.MiddleName} {
		for _, w := range strings.Fields(pick(n)) {
			parts = append(parts, nameWord(w))
		}
	}
	return strings.Join(parts, " ")
}

// patronymic endings are written in small letters: "Maxammatjon o'g'li", "Aliyevna qizi".
var patronymic = map[string]bool{
	"o'g'li": true, "oʻgʻli": true, "o‘g‘li": true, "o’g’li": true, "ogli": true, "qizi": true,
	"угли": true, "ўғли": true, "кизи": true, "қизи": true, "оглы": true, "кызы": true,
}

// nameWord turns a word written in capitals into a name: first letter capital, the rest
// small (each part of a hyphenated name too). A word already in mixed case is kept.
func nameWord(w string) string {
	if strings.ToUpper(w) != w {
		return w
	}
	low := strings.ToLower(w)
	if patronymic[low] {
		return low
	}
	parts := strings.Split(low, "-")
	for i, s := range parts {
		r := []rune(s)
		if len(r) > 0 {
			r[0] = unicode.ToUpper(r[0])
		}
		parts[i] = string(r)
	}
	return strings.Join(parts, "-")
}

// Client talks to the register. The token from the login is kept and reused until the
// register refuses it.
type Client struct {
	cfg  config.Reestr
	http *http.Client

	mu    sync.Mutex
	token string
}

func New(cfg config.Reestr) *Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &Client{cfg: cfg, http: &http.Client{Timeout: timeout}}
}

// Enabled reports whether the register can be asked at all.
func (c *Client) Enabled() bool {
	return c != nil && c.cfg.LoginURL != "" && c.cfg.ServiceURL != "" && c.cfg.Username != "" && c.cfg.Password != ""
}

// Find returns the person with this PINFL.
func (c *Client) Find(ctx context.Context, pinfl string) (*Person, error) {
	if !c.Enabled() {
		return nil, ErrOff
	}
	token, err := c.login(ctx, false)
	if err != nil {
		return nil, err
	}
	p, status, err := c.find(ctx, token, pinfl)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		// The kept token has expired: log in again once.
		if token, err = c.login(ctx, true); err != nil {
			return nil, err
		}
		p, _, err = c.find(ctx, token, pinfl)
	}
	return p, err
}

func (c *Client) login(ctx context.Context, fresh bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && !fresh {
		return c.token, nil
	}
	token, err := c.loginOnce(ctx)
	if errors.Is(err, errLoginServer) {
		// The register's login now and then answers 500 to a first attempt; once more.
		token, err = c.loginOnce(ctx)
	}
	if err != nil {
		return "", err
	}
	c.token = token
	return token, nil
}

var errLoginServer = errors.New("reestr login: server error")

func (c *Client) loginOnce(ctx context.Context) (string, error) {
	// Sent as typed: no HTML escaping, so a password with & < > reaches the register as is.
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(map[string]string{"username": c.cfg.Username, "password": c.cfg.Password}); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.LoginURL, &body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("reestr login: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 500 {
		return "", fmt.Errorf("%w: HTTP %d", errLoginServer, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("reestr login: HTTP %d", resp.StatusCode)
	}
	// The login answers with the bare token.
	token := strings.Trim(strings.TrimSpace(string(raw)), `"`)
	if token == "" {
		return "", errors.New("reestr login: empty token")
	}
	return token, nil
}

func (c *Client) find(ctx context.Context, token, pinfl string) (*Person, int, error) {
	u, err := url.Parse(c.cfg.ServiceURL)
	if err != nil {
		return nil, 0, err
	}
	q := u.Query()
	q.Set("pinfl", pinfl)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("reestr: %w", err)
	}
	defer resp.Body.Close()
	var out struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
		Data    *struct {
			PINFL      flexString `json:"pinfl"` // a number in the register's answer
			LastName   Name       `json:"lastName"`
			FirstName  Name       `json:"firstName"`
			MiddleName Name       `json:"middleName"`
			BirthDate  flexString `json:"birthDate"`
		} `json:"data"`
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, resp.StatusCode, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("reestr: HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("reestr: bad answer: %w", err)
	}
	// The register answers success=false when it has nobody with the PINFL.
	if !out.Success || out.Data == nil || (out.Data.LastName == Name{} && out.Data.FirstName == Name{}) {
		return nil, resp.StatusCode, ErrNotFound
	}
	d := out.Data
	p := &Person{PINFL: string(d.PINFL), LastName: d.LastName, FirstName: d.FirstName, MiddleName: d.MiddleName, BirthDate: string(d.BirthDate)}
	if p.PINFL == "" {
		p.PINFL = pinfl
	}
	return p, resp.StatusCode, nil
}

// flexString takes a JSON string, number or null: the register sends the PINFL as a number.
type flexString string

func (f *flexString) UnmarshalJSON(b []byte) error {
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return err
	}
	switch x := v.(type) {
	case nil:
		*f = ""
	case string:
		*f = flexString(x)
	case json.Number:
		*f = flexString(x.String())
	default:
		*f = flexString(strings.Trim(string(b), `"`))
	}
	return nil
}
