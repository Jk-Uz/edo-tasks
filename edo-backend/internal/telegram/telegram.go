// Package telegram sends a person's notifications to their Telegram chat as well.
//
// One bot per installation; the administrator stores its token in settings. A person
// links their chat from their profile with a one-time link. The bot receives updates by
// long polling, so the installation needs no public address — only outbound access to
// the Telegram API.
package telegram

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/db"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/notify"
	"edo-backend/internal/secret"
)

const (
	linkTTL     = 15 * time.Minute
	maxAttempts = 5
	batchSize   = 50
)

// backoff before the 2nd, 3rd ... attempt.
var backoff = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

type Service struct {
	pool      *pgxpool.Pool
	box       *secret.Box
	http      *http.Client
	apiURL    string // https://api.telegram.org
	publicURL string // for links back to a task
	// PollTimeout is the long-polling wait in seconds.
	PollTimeout int

	mu      sync.Mutex
	botName map[string]string // token → bot username
}

func NewService(pool *pgxpool.Pool, box *secret.Box, client *http.Client, apiURL, publicURL string) *Service {
	if client == nil {
		client = &http.Client{Timeout: 40 * time.Second} // longer than the polling wait
	}
	if apiURL == "" {
		apiURL = "https://api.telegram.org"
	}
	return &Service{pool: pool, box: box, http: client, apiURL: strings.TrimRight(apiURL, "/"),
		publicURL: strings.TrimRight(publicURL, "/"), PollTimeout: 25, botName: map[string]string{}}
}

// settings as they are right now, so an administrator's change applies without a restart.
type settings struct {
	enabled bool
	token   string
	full    bool // detail level FULL: include the task text
}

func (s *Service) settings(ctx context.Context) (settings, error) {
	var st settings
	var sealed, detail *string
	var enabled *bool
	err := s.pool.QueryRow(ctx, `
		select (select (value #>> '{}')::boolean from system_setting where key = 'telegram.enabled'),
		       (select value #>> '{}' from system_setting where key = 'telegram.bot_token'),
		       (select value #>> '{}' from system_setting where key = 'telegram.detail_level')`).
		Scan(&enabled, &sealed, &detail)
	if err != nil {
		return st, err
	}
	st.full = detail != nil && *detail == "FULL"
	if enabled == nil || !*enabled || sealed == nil || *sealed == "" || s.box == nil {
		return st, nil
	}
	token, err := s.box.Open(*sealed)
	if err != nil {
		return st, fmt.Errorf("telegram.bot_token: %w", err)
	}
	st.enabled, st.token = true, token
	return st, nil
}

// apiError is a refusal from the Telegram API.
type apiError struct {
	Code        int
	Description string
}

func (e *apiError) Error() string { return fmt.Sprintf("telegram %d: %s", e.Code, e.Description) }

// call invokes a Bot API method. The token is part of the URL, so errors never include the URL.
func (s *Service) call(ctx context.Context, token, method string, params, result any) error {
	body, _ := json.Marshal(params)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.apiURL+"/bot"+token+"/"+method, bytes.NewReader(body))
	if err != nil {
		return errors.New("telegram: bad request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("telegram: request failed")
	}
	defer resp.Body.Close()
	var env struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return &apiError{Code: resp.StatusCode, Description: "unreadable answer"}
	}
	if !env.OK {
		if env.ErrorCode == 0 {
			env.ErrorCode = resp.StatusCode
		}
		return &apiError{Code: env.ErrorCode, Description: env.Description}
	}
	if result != nil {
		return json.Unmarshal(env.Result, result)
	}
	return nil
}

func (s *Service) send(ctx context.Context, token, chatID, text string) error {
	return s.call(ctx, token, "sendMessage", map[string]any{
		"chat_id": chatID, "text": text, "disable_web_page_preview": true}, nil)
}

func (s *Service) username(ctx context.Context, token string) (string, error) {
	s.mu.Lock()
	name, ok := s.botName[token]
	s.mu.Unlock()
	if ok {
		return name, nil
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := s.call(ctx, token, "getMe", map[string]any{}, &me); err != nil {
		return "", err
	}
	s.mu.Lock()
	s.botName[token] = me.Username
	s.mu.Unlock()
	return me.Username, nil
}

func hashCode(code string) []byte {
	sum := sha256.Sum256([]byte(code))
	return sum[:]
}

// ---------- linking ----------

type Status struct {
	Available bool `json:"available"` // the installation has Telegram switched on
	Linked    bool `json:"linked"`
}

func (s *Service) Status(ctx context.Context, employeeID int64) (*Status, error) {
	st, err := s.settings(ctx)
	if err != nil {
		return nil, err
	}
	out := &Status{Available: st.enabled}
	err = s.pool.QueryRow(ctx,
		`select exists (select 1 from employee_channel where employee_id = $1 and channel = 'TELEGRAM' and enabled)`,
		employeeID).Scan(&out.Linked)
	return out, err
}

// Link returns a one-time address that opens the bot; pressing Start there ties that
// chat to the person. The code lives for fifteen minutes and works once.
func (s *Service) Link(ctx context.Context, employeeID int64) (string, error) {
	st, err := s.settings(ctx)
	if err != nil {
		return "", err
	}
	if !st.enabled {
		return "", httpx.Conflict("Telegram notifications are not set up for this installation")
	}
	name, err := s.username(ctx, st.token)
	if err != nil {
		slog.WarnContext(ctx, "telegram getMe failed", "err", err)
		return "", httpx.Conflict("the Telegram bot is not reachable; check the token")
	}
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(raw) // letters, digits, - and _: what a start parameter allows
	if _, err := s.pool.Exec(ctx,
		`insert into channel_link_code (employee_id, code_hash, expires_at) values ($1, $2, now() + $3::interval)`,
		employeeID, hashCode(code), linkTTL.String()); err != nil {
		return "", err
	}
	return "https://t.me/" + name + "?start=" + code, nil
}

func (s *Service) Unlink(ctx context.Context, employeeID int64) error {
	_, err := s.pool.Exec(ctx, `delete from employee_channel where employee_id = $1 and channel = 'TELEGRAM'`, employeeID)
	return err
}

// ---------- the bot ----------

type update struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Text string `json:"text"`
		Chat struct {
			ID   int64  `json:"id"`
			Type string `json:"type"`
		} `json:"chat"`
	} `json:"message"`
}

// Poll receives messages for the bot until ctx is cancelled. While Telegram is switched
// off it just waits, so switching it on in settings needs no restart.
func (s *Service) Poll(ctx context.Context) {
	var offset int64
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	for ctx.Err() == nil {
		st, err := s.settings(ctx)
		if err != nil || !st.enabled {
			if err != nil {
				slog.WarnContext(ctx, "telegram settings", "err", err)
			}
			if !wait(30 * time.Second) {
				return
			}
			continue
		}
		var updates []update
		err = s.call(ctx, st.token, "getUpdates", map[string]any{
			"offset": offset, "timeout": s.PollTimeout, "allowed_updates": []string{"message"}}, &updates)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.WarnContext(ctx, "telegram getUpdates failed", "err", err)
			if !wait(5 * time.Second) {
				return
			}
			continue
		}
		for _, u := range updates {
			offset = u.UpdateID + 1
			if err := s.handle(ctx, st.token, u); err != nil {
				slog.WarnContext(ctx, "telegram update failed", "err", err)
			}
		}
	}
}

// handle answers one message. Only private chats are served: a link made in a group
// would send one person's notifications to everyone there.
func (s *Service) handle(ctx context.Context, token string, u update) error {
	if u.Message == nil || u.Message.Chat.Type != "private" {
		return nil
	}
	chat := fmt.Sprint(u.Message.Chat.ID)
	text := strings.TrimSpace(u.Message.Text)
	reply := func(lang, code string) error { return s.send(ctx, token, chat, i18n.T(lang, code, nil)) }

	switch {
	case strings.HasPrefix(text, "/start"):
		code := strings.TrimSpace(strings.TrimPrefix(text, "/start"))
		lang, ok, err := s.redeem(ctx, code, chat)
		if err != nil {
			return err
		}
		if !ok {
			return reply(i18n.Default, i18n.TgBadCode)
		}
		return reply(lang, i18n.TgLinked)
	case text == "/stop":
		var lang string
		err := s.pool.QueryRow(ctx,
			`with gone as (delete from employee_channel where channel = 'TELEGRAM' and address = $1 returning employee_id)
			 select coalesce((select e.locale from employee e join gone g on g.employee_id = e.id), 'uz')`, chat).Scan(&lang)
		if err != nil {
			return err
		}
		return reply(lang, i18n.TgStopped)
	default:
		return reply(i18n.Default, i18n.TgHelp)
	}
}

// redeem uses a link code: the chat becomes the person's Telegram channel. A chat serves
// one person, and a person has one chat.
func (s *Service) redeem(ctx context.Context, code, chat string) (lang string, ok bool, err error) {
	if code == "" {
		return "", false, nil
	}
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var employeeID int64
		err := tx.QueryRow(ctx,
			`update channel_link_code c set used_at = now()
			   from employee e
			  where c.code_hash = $1 and c.used_at is null and c.expires_at > now()
			    and e.id = c.employee_id and e.status = 'ACTIVE'
			returning e.id, e.locale`, hashCode(code)).Scan(&employeeID, &lang)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`delete from employee_channel where channel = 'TELEGRAM' and address = $1 and employee_id <> $2`, chat, employeeID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`insert into employee_channel (employee_id, channel, address) values ($1, 'TELEGRAM', $2)
			 on conflict (employee_id, channel) do update set address = excluded.address, enabled = true, linked_at = now()`,
			employeeID, chat)
		ok = err == nil
		return err
	})
	return lang, ok, err
}

// ---------- delivery ----------

// Deliver queues new notifications for people with a linked chat and sends what is due.
// It is run by the job runner on every tick.
func (s *Service) Deliver(ctx context.Context) error {
	st, err := s.settings(ctx)
	if err != nil || !st.enabled {
		return err
	}
	// Queue: one delivery per notification created after the chat was linked.
	if _, err := s.pool.Exec(ctx, `
		insert into notification_delivery (notification_id, channel)
		select n.id, 'TELEGRAM'
		  from notification n
		  join employee_channel c on c.employee_id = n.recipient_id and c.channel = 'TELEGRAM' and c.enabled
		 where n.created_at >= c.linked_at and n.created_at > now() - interval '1 day'
		   and not exists (select 1 from notification_delivery d
		                    where d.notification_id = n.id and d.channel = 'TELEGRAM')`); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `
		select d.id, d.attempts, n.type, n.payload, n.task_id, e.locale, c.address, c.enabled,
		       coalesce(left(regexp_replace(t.text, '\[\[img:[0-9]+\]\]', '🖼', 'g'), 300), '')
		  from notification_delivery d
		  join notification n on n.id = d.notification_id
		  join employee e on e.id = n.recipient_id
		  left join employee_channel c on c.employee_id = e.id and c.channel = 'TELEGRAM'
		  left join task t on t.id = n.task_id
		 where d.channel = 'TELEGRAM' and d.status = 'PENDING' and d.next_try_at <= now()
		 order by d.id limit $1`, batchSize)
	if err != nil {
		return err
	}
	type item struct {
		id, attempts int64
		typ          string
		payload      []byte
		taskID       *int64
		locale       string
		chat         *string
		enabled      *bool
		summary      string
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (it item, err error) {
		err = r.Scan(&it.id, &it.attempts, &it.typ, &it.payload, &it.taskID, &it.locale, &it.chat, &it.enabled, &it.summary)
		return
	})
	if err != nil {
		return err
	}
	finish := func(id int64, status, errText string, retryIn time.Duration) {
		_, err := s.pool.Exec(ctx, `
			update notification_delivery
			   set status = $2, attempts = attempts + 1, error = nullif($3, ''),
			       sent_at = case when $2 = 'SENT' then now() end,
			       next_try_at = now() + $4::interval
			 where id = $1`, id, status, errText, retryIn.String())
		if err != nil {
			slog.ErrorContext(ctx, "telegram delivery update failed", "err", err)
		}
	}
	for _, it := range items {
		if it.chat == nil || it.enabled == nil || !*it.enabled {
			finish(it.id, "FAILED", "chat is no longer linked", 0)
			continue
		}
		text := notify.Text(it.locale, it.typ, it.payload)
		if st.full && it.summary != "" {
			text += "\n\n" + it.summary
		}
		if it.taskID != nil && s.publicURL != "" {
			text += fmt.Sprintf("\n%s/tasks/%d", s.publicURL, *it.taskID)
		}
		err := s.send(ctx, st.token, *it.chat, text)
		var ae *apiError
		switch {
		case err == nil:
			finish(it.id, "SENT", "", 0)
		case errors.As(err, &ae) && (ae.Code == 403 || ae.Code == 400):
			// The person blocked the bot or the chat is gone: stop writing to it.
			if _, derr := s.pool.Exec(ctx,
				`update employee_channel set enabled = false where channel = 'TELEGRAM' and address = $1`, *it.chat); derr != nil {
				slog.ErrorContext(ctx, "telegram channel disable failed", "err", derr)
			}
			finish(it.id, "FAILED", ae.Error(), 0)
		case int(it.attempts)+1 >= maxAttempts:
			finish(it.id, "FAILED", err.Error(), 0)
		default:
			finish(it.id, "PENDING", err.Error(), backoff[min(int(it.attempts), len(backoff)-1)])
		}
	}
	return nil
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Routes(r chi.Router) {
	r.Route("/me/telegram", func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			st, err := h.svc.Status(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID)
			httpx.Write(w, r, st, err)
		})
		r.Post("/link", func(w http.ResponseWriter, r *http.Request) {
			url, err := h.svc.Link(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID)
			httpx.Write(w, r, map[string]any{"url": url, "expiresInSeconds": int(linkTTL.Seconds())}, err)
		})
		r.Delete("/", func(w http.ResponseWriter, r *http.Request) {
			httpx.Write(w, r, true, h.svc.Unlink(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID))
		})
	})
}
