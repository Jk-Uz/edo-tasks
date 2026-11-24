// Package reference manages the simple lists the administrator maintains without a
// developer: document types, task types, task forms, organisation types and unit types.
package reference

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"edo-backend/internal/auth"
	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/numbering"
	"edo-backend/internal/response"
)

// Kinds in the database, by their name in the URL.
var kinds = map[string]string{
	"doc-types":  "DOC_TYPE",
	"task-types": "TASK_TYPE",
	"task-forms": "TASK_FORM",
	"org-types":  "ORG_TYPE",
	"unit-types": "UNIT_TYPE",
}

const KindDocType = "DOC_TYPE"

var codeRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,29}$`)

// Item is one value of a list.
type Item struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Code      string    `json:"code"`
	Name      i18n.Text `json:"name"`
	Label     string    `json:"label"` // name in the request language
	Active    bool      `json:"active"`
	SortOrder int       `json:"sortOrder"`
	// NumberTemplate: document types only; overrides the installation's task number template.
	NumberTemplate *string `json:"numberTemplate,omitempty"`
}

// Input is the body of create and update. In an update, omitted fields stay as they are.
type Input struct {
	Code           *string   `json:"code"`
	Name           i18n.Text `json:"name"`
	Active         *bool     `json:"active"`
	SortOrder      *int      `json:"sortOrder"`
	NumberTemplate *string   `json:"numberTemplate"` // "" clears the override
}

type Service struct {
	pool  *pgxpool.Pool
	audit *history.Audit
}

func NewService(pool *pgxpool.Pool, audit *history.Audit) *Service {
	return &Service{pool: pool, audit: audit}
}

const columns = `id, kind, code, name, active, sort_order, number_template`

func scan(row pgx.Row, lang string) (*Item, error) {
	it := &Item{}
	var name []byte
	if err := row.Scan(&it.ID, &it.Kind, &it.Code, &name, &it.Active, &it.SortOrder, &it.NumberTemplate); err != nil {
		return nil, err
	}
	json.Unmarshal(name, &it.Name)
	it.Label = it.Name.In(lang)
	return it, nil
}

// List returns the values of kind. Inactive ones are included only when all is true
// (administration screens); pickers for new tasks show active values only (BR-004).
func (s *Service) List(ctx context.Context, kind, lang string, all bool) ([]*Item, error) {
	rows, err := s.pool.Query(ctx,
		`select `+columns+` from reference_item where kind = $1 and (active or $2) order by sort_order, id`, kind, all)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (*Item, error) { return scan(r, lang) })
}

func checkTemplate(kind string, tpl *string) error {
	if tpl == nil || *tpl == "" {
		return nil
	}
	if kind != KindDocType {
		return httpx.Invalid("numberTemplate applies to document types only")
	}
	if _, err := numbering.Parse(*tpl); err != nil {
		return httpx.Invalid("numberTemplate: %v", err)
	}
	return nil
}

func nilIfEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// Create adds a value.
func (s *Service) Create(ctx context.Context, actor int64, kind, lang string, in Input) (*Item, error) {
	if in.Code == nil || !codeRe.MatchString(*in.Code) {
		return nil, httpx.Invalid("code: 1–30 letters, digits, '-' or '_'")
	}
	if err := in.Name.Validate("name"); err != nil {
		return nil, httpx.Invalid("%v", err)
	}
	if err := checkTemplate(kind, in.NumberTemplate); err != nil {
		return nil, err
	}
	name, _ := json.Marshal(in.Name)
	sortOrder := 0
	if in.SortOrder != nil {
		sortOrder = *in.SortOrder
	}
	it, err := scan(s.pool.QueryRow(ctx,
		`insert into reference_item (kind, code, name, active, sort_order, number_template)
		 values ($1, $2, $3, $4, $5, $6) returning `+columns,
		kind, *in.Code, name, in.Active == nil || *in.Active, sortOrder, nilIfEmpty(in.NumberTemplate)), lang)
	if _, dup := httpx.IsUnique(err); dup {
		return nil, httpx.Invalid("code %q already exists in this list", *in.Code)
	}
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, it.ID, "created", it.Kind, it.Code)
	return it, nil
}

// Update changes name, order, active flag or number template. The code never changes:
// it is what existing task numbers and reports were built from.
func (s *Service) Update(ctx context.Context, actor int64, kind string, id int64, lang string, in Input) (*Item, error) {
	if in.Code != nil {
		return nil, httpx.Invalid("code cannot be changed")
	}
	if in.Name != nil {
		if err := in.Name.Validate("name"); err != nil {
			return nil, httpx.Invalid("%v", err)
		}
	}
	if err := checkTemplate(kind, in.NumberTemplate); err != nil {
		return nil, err
	}
	var name []byte
	if in.Name != nil {
		name, _ = json.Marshal(in.Name)
	}
	it, err := scan(s.pool.QueryRow(ctx,
		`update reference_item
		    set name            = coalesce($3, name),
		        active          = coalesce($4, active),
		        sort_order      = coalesce($5, sort_order),
		        number_template = case when $6::text is null then number_template else nullif($6, '') end,
		        updated_at      = now()
		  where id = $1 and kind = $2 returning `+columns,
		id, kind, name, in.Active, in.SortOrder, in.NumberTemplate), lang)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound()
	}
	if err != nil {
		return nil, err
	}
	s.log(ctx, actor, id, "updated", it.Kind, it.Code)
	return it, nil
}

// Delete removes a value that was never used. A used value can only be made inactive,
// so old tasks keep showing it (BR-004).
func (s *Service) Delete(ctx context.Context, actor int64, kind string, id int64) error {
	var code string
	err := s.pool.QueryRow(ctx, `delete from reference_item where id = $1 and kind = $2 returning code`, id, kind).Scan(&code)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return httpx.NotFound()
	case httpx.IsInUse(err):
		return httpx.Conflict("the value is in use; make it inactive instead")
	case err != nil:
		return err
	}
	s.log(ctx, actor, id, "deleted", kind, code)
	return nil
}

func (s *Service) log(ctx context.Context, actor, id int64, op, kind, code string) {
	s.audit.Write(ctx, history.Entry{ActorID: &actor, Action: history.ActionReferenceChanged,
		ObjectType: "reference_item", ObjectID: fmt.Sprint(id), Details: map[string]any{"op": op, "kind": kind, "code": code}})
}

// ---- HTTP ----

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes mounts /references/{kind}. Everyone signed in may read; administrators write.
func (h *Handler) Routes(r chi.Router) {
	r.Route("/references/{kind}", func(r chi.Router) {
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

func kindOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	k, ok := kinds[chi.URLParam(r, "kind")]
	if !ok {
		response.Error(w, r, httpx.NotFound())
	}
	return k, ok
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	kind, ok := kindOf(w, r)
	if !ok {
		return
	}
	// Inactive values are for the administration screen only.
	all := r.URL.Query().Get("all") == "true" && auth.PrincipalFrom(r.Context()).HasRole(auth.RoleAdmin)
	list, err := h.svc.List(r.Context(), kind, i18n.LangFrom(r.Context()), all)
	httpx.Write(w, r, list, err)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	kind, ok := kindOf(w, r)
	var in Input
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	it, err := h.svc.Create(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID, kind, i18n.LangFrom(r.Context()), in)
	httpx.Write(w, r, it, err)
}

func (h *Handler) update(w http.ResponseWriter, r *http.Request) {
	kind, ok := kindOf(w, r)
	if !ok {
		return
	}
	id, ok := httpx.ID(w, r, "id")
	var in Input
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	it, err := h.svc.Update(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID, kind, id, i18n.LangFrom(r.Context()), in)
	httpx.Write(w, r, it, err)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) {
	kind, ok := kindOf(w, r)
	if !ok {
		return
	}
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	httpx.Write(w, r, true, h.svc.Delete(r.Context(), auth.PrincipalFrom(r.Context()).EmployeeID, kind, id))
}
