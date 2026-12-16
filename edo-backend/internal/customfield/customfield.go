// Package customfield manages the extra task fields each installation defines for itself,
// and validates the values a task carries for them.
package customfield

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/crypt"
	"edo-backend/internal/db"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
)

// Field types.
const (
	TypeText        = "TEXT"
	TypeLongText    = "LONG_TEXT"
	TypeNumber      = "NUMBER"
	TypeDate        = "DATE"
	TypeBoolean     = "BOOLEAN"
	TypeSelect      = "SELECT"
	TypeMultiSelect = "MULTI_SELECT"
)

const (
	maxText     = 500
	maxLongText = 10000
	maxOptions  = 200
)

var (
	codeRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	optionRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`)
)

// Option is one choice of a SELECT or MULTI_SELECT field.
type Option struct {
	Code   string    `json:"code"`
	Label  i18n.Text `json:"label"`
	Active bool      `json:"active"`
}

// Field is one custom field definition.
type Field struct {
	ID           int64     `json:"id"`
	Code         string    `json:"code"`
	Label        i18n.Text `json:"label"`
	Hint         i18n.Text `json:"hint,omitempty"`
	Type         string    `json:"type"`
	Options      []Option  `json:"options"`
	Required     bool      `json:"required"`
	SortOrder    int       `json:"sortOrder"`
	Active       bool      `json:"active"`
	ShowInList   bool      `json:"showInList"`
	ShowInExport bool      `json:"showInExport"`
	Filterable   bool      `json:"filterable"`
}

// Input is the body of create and update. In an update, omitted fields stay as they are.
type Input struct {
	Code         *string   `json:"code"`
	Label        i18n.Text `json:"label"`
	Hint         i18n.Text `json:"hint"`
	Type         *string   `json:"type"`
	Options      *[]Option `json:"options"`
	Required     *bool     `json:"required"`
	SortOrder    *int      `json:"sortOrder"`
	Active       *bool     `json:"active"`
	ShowInList   *bool     `json:"showInList"`
	ShowInExport *bool     `json:"showInExport"`
	Filterable   *bool     `json:"filterable"`
}

func isSelect(t string) bool { return t == TypeSelect || t == TypeMultiSelect }

func validType(t string) bool {
	switch t {
	case TypeText, TypeLongText, TypeNumber, TypeDate, TypeBoolean, TypeSelect, TypeMultiSelect:
		return true
	}
	return false
}

func checkOptions(typ string, opts []Option) error {
	if !isSelect(typ) {
		if len(opts) > 0 {
			return httpx.Invalid("options apply to SELECT and MULTI_SELECT fields only")
		}
		return nil
	}
	if len(opts) == 0 || len(opts) > maxOptions {
		return httpx.Invalid("a select field needs 1–%d options", maxOptions)
	}
	seen := map[string]bool{}
	for _, o := range opts {
		if !optionRe.MatchString(o.Code) {
			return httpx.Invalid("option code %q: letters, digits, '-' or '_'", o.Code)
		}
		if seen[o.Code] {
			return httpx.Invalid("option code %q is repeated", o.Code)
		}
		seen[o.Code] = true
		if err := o.Label.Validate("option " + o.Code + " label"); err != nil {
			return httpx.Invalid("%v", err)
		}
	}
	return nil
}

type Service struct {
	pool  *pgxpool.Pool
	audit *history.Audit
	v     *crypt.Vault
}

func NewService(pool *pgxpool.Pool, audit *history.Audit, v *crypt.Vault) *Service {
	return &Service{pool: pool, audit: audit, v: v}
}

// Index returns the custom_index of a task with these values (see Index).
func (s *Service) Index(ctx context.Context, values map[string]any) ([]int64, error) {
	filterable, err := FilterableCodes(ctx, s.pool)
	if err != nil {
		return nil, err
	}
	return Index(s.v, filterable, values), nil
}

const columns = `id, code, label, hint, type, options, required, sort_order, active, show_in_list, show_in_export, filterable`

func scan(row pgx.Row) (*Field, error) {
	f := &Field{}
	var label, hint, options []byte
	if err := row.Scan(&f.ID, &f.Code, &label, &hint, &f.Type, &options, &f.Required, &f.SortOrder,
		&f.Active, &f.ShowInList, &f.ShowInExport, &f.Filterable); err != nil {
		return nil, err
	}
	json.Unmarshal(label, &f.Label)
	json.Unmarshal(hint, &f.Hint)
	json.Unmarshal(options, &f.Options)
	if f.Options == nil {
		f.Options = []Option{}
	}
	return f, nil
}

// List returns the definitions in form order; inactive ones only when all is true.
func (s *Service) List(ctx context.Context, all bool) ([]*Field, error) {
	rows, err := s.pool.Query(ctx, `select `+columns+` from custom_field where active or $1 order by sort_order, id`, all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Field, error) { return scan(r) })
}

func (s *Service) Create(ctx context.Context, actor int64, in Input) (*Field, error) {
	if in.Code == nil || !codeRe.MatchString(*in.Code) {
		return nil, httpx.Invalid("code: lower-case letters, digits and '_', starting with a letter")
	}
	if in.Type == nil || !validType(*in.Type) {
		return nil, httpx.Invalid("type must be TEXT, LONG_TEXT, NUMBER, DATE, BOOLEAN, SELECT or MULTI_SELECT")
	}
	if err := in.Label.Validate("label"); err != nil {
		return nil, httpx.Invalid("%v", err)
	}
	if in.Hint != nil {
		if err := in.Hint.Validate("hint"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
	}
	var opts []Option
	if in.Options != nil {
		opts = *in.Options
	}
	if err := checkOptions(*in.Type, opts); err != nil {
		return nil, err
	}
	b := func(p *bool, def bool) bool {
		if p == nil {
			return def
		}
		return *p
	}
	sortOrder := 0
	if in.SortOrder != nil {
		sortOrder = *in.SortOrder
	}
	label, _ := json.Marshal(in.Label)
	var hint []byte
	if in.Hint != nil {
		hint, _ = json.Marshal(in.Hint)
	}
	if opts == nil {
		opts = []Option{}
	}
	options, _ := json.Marshal(opts)
	f, err := scan(s.pool.QueryRow(ctx,
		`insert into custom_field (code, label, hint, type, options, required, sort_order, active, show_in_list, show_in_export, filterable)
		 values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) returning `+columns,
		*in.Code, label, hint, *in.Type, options, b(in.Required, false), sortOrder, b(in.Active, true),
		b(in.ShowInList, false), b(in.ShowInExport, true), b(in.Filterable, false)))
	if _, dup := httpx.IsUnique(err); dup {
		return nil, httpx.Invalid("code %q already exists", *in.Code)
	}
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, f.ID, "created", f.Code)
	return f, nil
}

// Update changes everything except code and type: tasks already carry values of that
// type under that code. An option that is no longer wanted is made inactive, not removed,
// so tasks that chose it keep showing its label.
func (s *Service) Update(ctx context.Context, actor, id int64, in Input) (*Field, error) {
	if in.Code != nil || in.Type != nil {
		return nil, httpx.Invalid("code and type cannot be changed")
	}
	cur, err := scan(s.pool.QueryRow(ctx, `select `+columns+` from custom_field where id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, err
	}
	if in.Label != nil {
		if err := in.Label.Validate("label"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
		cur.Label = in.Label
	}
	if in.Hint != nil {
		if err := in.Hint.Validate("hint"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
		cur.Hint = in.Hint
	}
	if in.Options != nil {
		if err := checkOptions(cur.Type, *in.Options); err != nil {
			return nil, err
		}
		kept := map[string]bool{}
		for _, o := range *in.Options {
			kept[o.Code] = true
		}
		for _, o := range cur.Options {
			if !kept[o.Code] {
				return nil, httpx.Invalid("option %q cannot be removed; make it inactive instead", o.Code)
			}
		}
		cur.Options = *in.Options
	}
	set := func(dst *bool, src *bool) {
		if src != nil {
			*dst = *src
		}
	}
	set(&cur.Required, in.Required)
	set(&cur.Active, in.Active)
	set(&cur.ShowInList, in.ShowInList)
	set(&cur.ShowInExport, in.ShowInExport)
	filterableChanged := in.Filterable != nil && *in.Filterable != cur.Filterable
	set(&cur.Filterable, in.Filterable)
	if in.SortOrder != nil {
		cur.SortOrder = *in.SortOrder
	}
	label, _ := json.Marshal(cur.Label)
	var hint []byte
	if cur.Hint != nil {
		hint, _ = json.Marshal(cur.Hint)
	}
	options, _ := json.Marshal(cur.Options)
	var f *Field
	err = db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		f, err = scan(tx.QueryRow(ctx,
			`update custom_field set label = $2, hint = $3, options = $4, required = $5, sort_order = $6, active = $7,
			        show_in_list = $8, show_in_export = $9, filterable = $10, updated_at = now()
			  where id = $1 returning `+columns,
			id, label, hint, options, cur.Required, cur.SortOrder, cur.Active, cur.ShowInList, cur.ShowInExport, cur.Filterable))
		if err != nil || !filterableChanged {
			return err
		}
		return Reindex(ctx, tx, s.v) // the filter index follows the flag at once (D20)
	})
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, id, "updated", f.Code)
	return f, nil
}

// Delete removes a field no task or series has a value for; otherwise it can only be made inactive.
func (s *Service) Delete(ctx context.Context, actor, id int64) error {
	var code string
	err := db.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `select code from custom_field where id = $1 for update`, id).Scan(&code)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound()
		}
		if err != nil {
			return err
		}
		// The values are sealed, so they are looked at here rather than in SQL; no task
		// may get one meanwhile.
		if _, err := tx.Exec(ctx, `lock table task, task_series in share mode`); err != nil {
			return err
		}
		used, err := inUse(ctx, tx, s.v, code)
		if err != nil {
			return err
		}
		if used {
			return httpx.Conflict("tasks have values for this field; make it inactive instead")
		}
		_, err = tx.Exec(ctx, `delete from custom_field where id = $1`, id)
		return err
	})
	if err != nil {
		return err
	}
	s.log(ctx, actor, id, "deleted", code)
	return nil
}

func (s *Service) log(ctx context.Context, actor, id int64, op, code string) {
	s.audit.Write(ctx, history.Entry{ActorID: &actor, Action: history.ActionCustomFieldChanged,
		ObjectType: "custom_field", ObjectID: fmt.Sprint(id), Details: map[string]any{"op": op, "code": code}})
}

// Validate checks the values a new task carries against the active definitions and
// returns them in stored form. Unknown codes and values for inactive fields are rejected;
// an empty value ("" / null / []) counts as not given.
func Validate(fields []*Field, values map[string]any) (map[string]any, error) {
	out := map[string]any{}
	known := map[string]bool{}
	for _, f := range fields {
		if !f.Active {
			continue
		}
		known[f.Code] = true
		v, given := values[f.Code]
		if s, ok := v.(string); ok && s == "" {
			given = false
		}
		if list, ok := v.([]any); ok && len(list) == 0 {
			given = false
		}
		if v == nil {
			given = false
		}
		if !given {
			if f.Required {
				return nil, httpx.Invalid("%s: a value is required", f.Code)
			}
			continue
		}
		norm, err := validateOne(f, v)
		if err != nil {
			return nil, httpx.Invalid("%s: %v", f.Code, err)
		}
		out[f.Code] = norm
	}
	for code := range values {
		if !known[code] {
			return nil, httpx.Invalid("%s: no such field", code)
		}
	}
	return out, nil
}

func validateOne(f *Field, v any) (any, error) {
	activeOption := func(code string) bool {
		for _, o := range f.Options {
			if o.Code == code {
				return o.Active
			}
		}
		return false
	}
	switch f.Type {
	case TypeText, TypeLongText:
		s, ok := v.(string)
		limit := maxText
		if f.Type == TypeLongText {
			limit = maxLongText
		}
		if !ok {
			return nil, errors.New("must be text")
		}
		if utf8.RuneCountInString(s) > limit {
			return nil, fmt.Errorf("longer than %d characters", limit)
		}
		return s, nil
	case TypeNumber:
		n, ok := v.(float64)
		if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, errors.New("must be a number")
		}
		return n, nil
	case TypeDate:
		s, ok := v.(string)
		if !ok {
			return nil, errors.New("must be a date like 2026-12-31")
		}
		if _, err := time.Parse("2006-01-02", s); err != nil {
			return nil, errors.New("must be a date like 2026-12-31")
		}
		return s, nil
	case TypeBoolean:
		b, ok := v.(bool)
		if !ok {
			return nil, errors.New("must be true or false")
		}
		return b, nil
	case TypeSelect:
		s, ok := v.(string)
		if !ok || !activeOption(s) {
			return nil, errors.New("must be one of the field's active options")
		}
		return s, nil
	case TypeMultiSelect:
		list, ok := v.([]any)
		if !ok {
			return nil, errors.New("must be a list of option codes")
		}
		seen := map[string]bool{}
		out := make([]string, 0, len(list))
		for _, item := range list {
			s, ok := item.(string)
			if !ok || !activeOption(s) {
				return nil, errors.New("every item must be one of the field's active options")
			}
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		return out, nil
	}
	return nil, errors.New("unsupported field type")
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes mounts /custom-fields. Everyone signed in may read; administrators write.
func (h *Handler) Routes(r chi.Router) {
	r.Route("/custom-fields", func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Get("/", h.list)
		r.Group(func(r chi.Router) {
			r.Use(auth.RequireRole(auth.RoleAdmin))
			r.Post("/", h.create)
			r.Patch("/{id}", h.update)
			r.Delete("/{id}", h.delete)
		})
	})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	all := r.URL.Query().Get("all") == "true" && auth.PrincipalFrom(r.Context()).HasRole(auth.RoleAdmin)
	list, err := h.svc.List(r.Context(), all)
	httpx.Write(w, r, list, err)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !httpx.Decode(w, r, &in) {
		return
	}
	f, err := h.svc.Create(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID, in)
	httpx.Write(w, r, f, err)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in Input
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	f, err := h.svc.Update(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID, id, in)
	httpx.Write(w, r, f, err)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	httpx.Write(w, r, true, h.svc.Delete(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID, id))
}
