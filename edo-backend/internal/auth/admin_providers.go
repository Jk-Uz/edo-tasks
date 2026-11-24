package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"edo-backend/internal/auth/provider"
	"edo-backend/internal/db"
	"edo-backend/internal/history"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
	"edo-backend/internal/secret"
)

// secretMask is shown instead of a stored secret; sending it back means "keep the stored value".
const secretMask = "********"

var providerCodeRe = regexp.MustCompile(`^[a-z][a-z0-9-]{1,30}$`)

// ProviderAdmin is a sign-in provider as the administrator sees it.
type ProviderAdmin struct {
	ID          int64             `json:"id"`
	Code        string            `json:"code"`
	Type        string            `json:"type"`
	DisplayName map[string]string `json:"displayName"`
	Config      map[string]any    `json:"config"` // secrets masked
	Enabled     bool              `json:"enabled"`
	SortOrder   int               `json:"sortOrder"`
	// CallbackURL is what to register at the provider as the redirect address.
	CallbackURL string `json:"callbackUrl,omitempty"`
}

// ProviderInput is the body of create and update. In an update, omitted fields stay as they are.
type ProviderInput struct {
	Code        *string           `json:"code"`
	Type        *string           `json:"type"`
	DisplayName map[string]string `json:"displayName"`
	Config      map[string]any    `json:"config"`
	Enabled     *bool             `json:"enabled"`
	SortOrder   *int              `json:"sortOrder"`
}

func invalid(format string, a ...any) error {
	return &response.AppError{Status: http.StatusBadRequest, Code: i18n.CodeValidation,
		Params: map[string]string{"detail": fmt.Sprintf(format, a...)}}
}

func (s *Service) scanProvider(row pgx.Row) (*ProviderAdmin, error) {
	p := &ProviderAdmin{}
	var name, cfg []byte
	if err := row.Scan(&p.ID, &p.Code, &p.Type, &name, &cfg, &p.Enabled, &p.SortOrder); err != nil {
		return nil, err
	}
	json.Unmarshal(name, &p.DisplayName)
	json.Unmarshal(cfg, &p.Config)
	for _, f := range provider.SecretFields {
		if _, ok := p.Config[f]; ok {
			p.Config[f] = secretMask
		}
	}
	if p.Type != provider.TypeLocal && s.cfg.PublicURL != "" {
		p.CallbackURL = s.callbackURL(p.Code)
	}
	return p, nil
}

const providerColumns = `id, code, type, display_name, config, enabled, sort_order`

// AdminProviders lists every provider, enabled or not.
func (s *Service) AdminProviders(ctx context.Context) ([]*ProviderAdmin, error) {
	rows, err := s.pool.Query(ctx, `select `+providerColumns+` from auth_provider order by sort_order, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*ProviderAdmin, error) { return s.scanProvider(row) })
}

// sealConfig validates cfg by building the provider and returns it with secrets encrypted.
// stored is the current configuration (secrets encrypted) for an update, nil for a create:
// a secret that is omitted or sent back masked keeps its stored value.
func (s *Service) sealConfig(typ string, cfg map[string]any, stored json.RawMessage) ([]byte, error) {
	if s.box == nil {
		return nil, ssoNotConfigured(errors.New("auth.secret-key is empty"))
	}
	old := map[string]any{}
	if stored != nil {
		json.Unmarshal(stored, &old)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	for _, f := range provider.SecretFields {
		if v, ok := cfg[f]; !ok || v == secretMask {
			if prev, had := old[f]; had {
				cfg[f] = prev
			} else {
				delete(cfg, f)
			}
		}
	}
	if al, ok := cfg["auto_link"]; ok && al != "" && al != autoLinkPINFL && al != autoLinkEmail {
		return nil, invalid("auto_link must be %q, %q or empty", autoLinkPINFL, autoLinkEmail)
	}

	raw, _ := json.Marshal(cfg)
	plain, err := s.openSecrets(raw)
	if err != nil {
		return nil, err
	}
	if _, err := provider.Build(typ, plain, s.httpClient); err != nil {
		var ce *provider.ConfigError
		if errors.As(err, &ce) {
			return nil, invalid("%s", ce.Msg)
		}
		return nil, err
	}

	for _, f := range provider.SecretFields {
		if v, ok := cfg[f].(string); ok && v != "" && !secret.IsSealed(v) {
			sealed, err := s.box.Seal(v)
			if err != nil {
				return nil, err
			}
			cfg[f] = sealed
		}
	}
	return json.Marshal(cfg)
}

func checkDisplayName(name map[string]string) error {
	if name[i18n.Uz] == "" {
		return invalid("displayName.uz is required")
	}
	for lang := range name {
		if !i18n.Valid(lang) {
			return invalid("displayName: unknown language %q", lang)
		}
	}
	return nil
}

// CreateProvider adds an outside sign-in provider.
func (s *Service) CreateProvider(ctx context.Context, actorID int64, in ProviderInput) (*ProviderAdmin, error) {
	if in.Code == nil || !providerCodeRe.MatchString(*in.Code) {
		return nil, invalid("code: lower-case letters, digits and '-', starting with a letter")
	}
	if in.Type == nil || (*in.Type != provider.TypeOIDC && *in.Type != provider.TypeCustom && *in.Type != provider.TypeSAML2) {
		return nil, invalid("type must be OIDC, SAML2 or CUSTOM")
	}
	if err := checkDisplayName(in.DisplayName); err != nil {
		return nil, err
	}
	cfg, err := s.sealConfig(*in.Type, in.Config, nil)
	if err != nil {
		return nil, err
	}
	name, _ := json.Marshal(in.DisplayName)
	enabled := in.Enabled == nil || *in.Enabled
	sortOrder := 10
	if in.SortOrder != nil {
		sortOrder = *in.SortOrder
	}
	p, err := s.scanProvider(s.pool.QueryRow(ctx,
		`insert into auth_provider (code, type, display_name, config, enabled, sort_order)
		 values ($1, $2, $3, $4, $5, $6) returning `+providerColumns,
		*in.Code, *in.Type, name, cfg, enabled, sortOrder))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return nil, invalid("code %q is already used", *in.Code)
	}
	if err != nil {
		return nil, err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &actorID, Action: history.ActionProviderSaved,
		ObjectType: "auth_provider", ObjectID: fmt.Sprint(p.ID), Details: map[string]any{"code": p.Code, "created": true}})
	return p, nil
}

// UpdateProvider changes a provider. Code and type are fixed once created; the local
// provider has no configuration. At least one provider must stay enabled.
func (s *Service) UpdateProvider(ctx context.Context, actorID, id int64, in ProviderInput) (*ProviderAdmin, error) {
	var out *ProviderAdmin
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var typ string
		var stored []byte
		err := tx.QueryRow(ctx, `select type, config from auth_provider where id = $1 for update`, id).Scan(&typ, &stored)
		if errors.Is(err, pgx.ErrNoRows) {
			return response.NotFound(i18n.CodeNotFound)
		}
		if err != nil {
			return err
		}
		if in.Code != nil || in.Type != nil {
			return invalid("code and type cannot be changed")
		}
		if in.DisplayName != nil {
			if err := checkDisplayName(in.DisplayName); err != nil {
				return err
			}
			name, _ := json.Marshal(in.DisplayName)
			if _, err := tx.Exec(ctx, `update auth_provider set display_name = $2 where id = $1`, id, name); err != nil {
				return err
			}
		}
		if in.Config != nil {
			if typ == provider.TypeLocal {
				return invalid("the local provider has no configuration")
			}
			cfg, err := s.sealConfig(typ, in.Config, stored)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `update auth_provider set config = $2 where id = $1`, id, cfg); err != nil {
				return err
			}
		}
		if in.SortOrder != nil {
			if _, err := tx.Exec(ctx, `update auth_provider set sort_order = $2 where id = $1`, id, *in.SortOrder); err != nil {
				return err
			}
		}
		if in.Enabled != nil {
			if _, err := tx.Exec(ctx, `update auth_provider set enabled = $2 where id = $1`, id, *in.Enabled); err != nil {
				return err
			}
			if err := requireEnabledProvider(ctx, tx); err != nil {
				return err
			}
		}
		// updated_at changing is what makes the service rebuild the provider.
		out, err = s.scanProvider(tx.QueryRow(ctx,
			`update auth_provider set updated_at = now() where id = $1 returning `+providerColumns, id))
		return err
	})
	if err != nil {
		return nil, err
	}
	s.audit.Write(ctx, history.Entry{ActorID: &actorID, Action: history.ActionProviderSaved,
		ObjectType: "auth_provider", ObjectID: fmt.Sprint(id), Details: map[string]any{"code": out.Code}})
	return out, nil
}

// DeleteProvider removes a provider nobody has signed in with. One that has been used can
// only be disabled, so sessions and linked accounts keep pointing at something.
func (s *Service) DeleteProvider(ctx context.Context, actorID, id int64) error {
	var code string
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var typ string
		err := tx.QueryRow(ctx, `select code, type from auth_provider where id = $1 for update`, id).Scan(&code, &typ)
		if errors.Is(err, pgx.ErrNoRows) {
			return response.NotFound(i18n.CodeNotFound)
		}
		if err != nil {
			return err
		}
		if typ == provider.TypeLocal {
			return invalid("the local provider cannot be deleted, only disabled")
		}
		var used bool
		if err := tx.QueryRow(ctx,
			`select exists (select 1 from employee_identity where provider_id = $1)
			     or exists (select 1 from auth_session where provider_id = $1)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return &response.AppError{Status: http.StatusConflict, Code: i18n.CodeConflict,
				Params: map[string]string{"detail": "provider has been used; disable it instead"}}
		}
		if _, err := tx.Exec(ctx, `delete from auth_provider where id = $1`, id); err != nil {
			return err
		}
		return requireEnabledProvider(ctx, tx)
	})
	if err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.built, id)
	s.mu.Unlock()
	s.audit.Write(ctx, history.Entry{ActorID: &actorID, Action: history.ActionProviderDelete,
		ObjectType: "auth_provider", ObjectID: fmt.Sprint(id), Details: map[string]any{"code": code}})
	return nil
}

// requireEnabledProvider keeps the administrator from locking everybody out.
func requireEnabledProvider(ctx context.Context, tx pgx.Tx) error {
	var left bool
	if err := tx.QueryRow(ctx, `select exists (select 1 from auth_provider where enabled)`).Scan(&left); err != nil {
		return err
	}
	if !left {
		return &response.AppError{Status: http.StatusConflict, Code: i18n.CodeLastProvider}
	}
	return nil
}

// ---- HTTP ----

// AdminRoutes mounts /admin/auth-providers (administrators only).
func (h *Handler) AdminRoutes(r chi.Router) {
	r.Route("/admin/auth-providers", func(r chi.Router) {
		r.Use(RequireRole(RoleAdmin))
		r.Get("/", h.adminList)
		r.Post("/", h.adminCreate)
		r.Patch("/{id}", h.adminUpdate)
		r.Delete("/{id}", h.adminDelete)
	})
}

func (h *Handler) adminList(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.AdminProviders(r.Context())
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.OK(w, r, list)
}

func decodeProviderInput(w http.ResponseWriter, r *http.Request) (ProviderInput, bool) {
	var in ProviderInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
		response.Error(w, r, response.BadRequest(i18n.CodeBadRequest))
		return in, false
	}
	return in, true
}

func (h *Handler) adminCreate(w http.ResponseWriter, r *http.Request) {
	in, ok := decodeProviderInput(w, r)
	if !ok {
		return
	}
	p, err := h.svc.CreateProvider(r.Context(), PrincipalFrom(r.Context()).EmployeeID, in)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.OK(w, r, p)
}

func (h *Handler) adminUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		response.Error(w, r, response.NotFound(i18n.CodeNotFound))
		return
	}
	in, ok := decodeProviderInput(w, r)
	if !ok {
		return
	}
	p, err := h.svc.UpdateProvider(r.Context(), PrincipalFrom(r.Context()).EmployeeID, id, in)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.OK(w, r, p)
}

func (h *Handler) adminDelete(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		response.Error(w, r, response.NotFound(i18n.CodeNotFound))
		return
	}
	if err := h.svc.DeleteProvider(r.Context(), PrincipalFrom(r.Context()).EmployeeID, id); err != nil {
		response.Error(w, r, err)
		return
	}
	response.OK(w, r, true)
}
