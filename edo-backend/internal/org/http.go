package org

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"edo-backend/internal/auth"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Routes mounts the organisation API. Task givers, heads and administrators may read
// (executors may not — section 2.9); only administrators change anything.
func (h *Handler) Routes(r chi.Router) {
	read := auth.RequireRole(auth.RoleGiver, auth.RoleHead, auth.RoleAdmin)
	admin := auth.RequireRole(auth.RoleAdmin)

	r.Group(func(r chi.Router) {
		r.Use(read)
		r.Get("/organizations", h.organizations)
		r.Get("/org-units", h.units)
		r.Get("/org-units/{id}/employees", h.unitEmployees)
		r.Get("/positions", h.positions)
		r.Get("/employees", h.employees)
		r.Get("/employees/{id}", h.employee)
	})
	r.Group(func(r chi.Router) {
		r.Use(admin)
		r.Get("/structure-import", h.importStatus)
		r.Get("/structure-import/template.xlsx", h.importTemplate)
		r.Post("/structure-import", h.importStructure)

		r.Post("/organizations", h.createOrganization)
		r.Patch("/organizations/{id}", h.updateOrganization)

		r.Post("/org-units", h.createUnit)
		r.Patch("/org-units/{id}", h.updateUnit)
		r.Post("/org-units/{id}/move", h.moveUnit)

		r.Post("/positions", h.createPosition)
		r.Patch("/positions/{id}", h.updatePosition)
		r.Delete("/positions/{id}", h.deletePosition)

		r.Post("/employees", h.createEmployee)
		r.Patch("/employees/{id}", h.updateEmployee)
		r.Post("/employees/{id}/password", h.setPassword)
		r.Post("/employees/{id}/sessions/revoke", h.revokeSessions)
		r.Post("/employees/{id}/dismiss", h.dismiss)
		r.Post("/employees/{id}/employments", h.addEmployment)
		r.Patch("/employments/{id}", h.endEmployment)
		r.Post("/employees/{id}/roles", h.addRole)
		r.Delete("/role-assignments/{id}", h.removeRole)
		r.Post("/employees/{id}/identities", h.linkIdentity)
		r.Delete("/identities/{id}", h.unlinkIdentity)
	})
}

func actor(r *http.Request) int64 { return auth.PrincipalFrom(r.Context()).EmployeeID }
func lang(r *http.Request) string { return i18n.LangFrom(r.Context()) }

// showAll: inactive records are for the administration screens only.
func showAll(r *http.Request) bool {
	return r.URL.Query().Get("all") == "true" && auth.PrincipalFrom(r.Context()).HasRole(auth.RoleAdmin)
}

// maxImportFile bounds the structure workbook; a few thousand rows are well under it.
const maxImportFile = 5 << 20

func (h *Handler) importStatus(w http.ResponseWriter, r *http.Request) {
	allowed, err := h.svc.StructureImportAllowed(r.Context())
	httpx.Write(w, r, map[string]bool{"allowed": allowed}, err)
}

func (h *Handler) importTemplate(w http.ResponseWriter, r *http.Request) {
	x, err := h.svc.StructureTemplate(r.Context(), lang(r))
	if err != nil {
		response.Error(w, r, err)
		return
	}
	defer x.Close()
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="structure.xlsx"`)
	w.Header().Set("Cache-Control", "no-store")
	x.WriteTo(w)
}

// importStructure takes the workbook as the multipart field "file". With ?dryRun=true it
// only checks; otherwise it loads the structure if the file has no problems.
func (h *Handler) importStructure(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxImportFile+64<<10)
	if err := r.ParseMultipartForm(maxImportFile); err != nil {
		response.Error(w, r, httpx.Invalid("%s", i18n.T(lang(r), "IMP-NOT-XLSX", nil)))
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, _, err := r.FormFile("file")
	if err != nil {
		response.Error(w, r, httpx.Invalid("%s", i18n.T(lang(r), "IMP-NOT-XLSX", nil)))
		return
	}
	defer f.Close()
	res, err := h.svc.ImportStructure(r.Context(), actor(r), lang(r), f, r.URL.Query().Get("dryRun") == "true")
	httpx.Write(w, r, res, err)
}

func (h *Handler) organizations(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Organizations(r.Context(), lang(r))
	httpx.Write(w, r, list, err)
}

func (h *Handler) createOrganization(w http.ResponseWriter, r *http.Request) {
	var in OrganizationInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	o, err := h.svc.CreateOrganization(r.Context(), actor(r), lang(r), in)
	httpx.Write(w, r, o, err)
}

func (h *Handler) updateOrganization(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in OrganizationInput
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	o, err := h.svc.UpdateOrganization(r.Context(), actor(r), id, lang(r), in)
	httpx.Write(w, r, o, err)
}

func (h *Handler) units(w http.ResponseWriter, r *http.Request) {
	orgID := httpx.QueryID(r, "organizationId")
	if orgID == 0 {
		response.Error(w, r, httpx.Invalid("organizationId is required"))
		return
	}
	list, err := h.svc.Units(r.Context(), orgID, lang(r), showAll(r))
	httpx.Write(w, r, list, err)
}

func (h *Handler) createUnit(w http.ResponseWriter, r *http.Request) {
	var in UnitInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	u, err := h.svc.CreateUnit(r.Context(), actor(r), lang(r), in)
	httpx.Write(w, r, u, err)
}

func (h *Handler) updateUnit(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in UnitInput
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	u, err := h.svc.UpdateUnit(r.Context(), actor(r), id, lang(r), in)
	httpx.Write(w, r, u, err)
}

func (h *Handler) moveUnit(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var body struct {
		ParentID *int64 `json:"parentId"` // null = top of the organisation
	}
	if !ok || !httpx.Decode(w, r, &body) {
		return
	}
	u, err := h.svc.MoveUnit(r.Context(), actor(r), id, body.ParentID, lang(r))
	httpx.Write(w, r, u, err)
}

func (h *Handler) unitEmployees(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	list, err := h.svc.UnitEmployees(r.Context(), id, r.URL.Query().Get("recursive") == "true", lang(r))
	httpx.Write(w, r, list, err)
}

func (h *Handler) positions(w http.ResponseWriter, r *http.Request) {
	list, err := h.svc.Positions(r.Context(), lang(r), showAll(r))
	httpx.Write(w, r, list, err)
}

func (h *Handler) createPosition(w http.ResponseWriter, r *http.Request) {
	var in PositionInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	p, err := h.svc.CreatePosition(r.Context(), actor(r), lang(r), in)
	httpx.Write(w, r, p, err)
}

func (h *Handler) updatePosition(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in PositionInput
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	p, err := h.svc.UpdatePosition(r.Context(), actor(r), id, lang(r), in)
	httpx.Write(w, r, p, err)
}

func (h *Handler) deletePosition(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	httpx.Write(w, r, true, h.svc.DeletePosition(r.Context(), actor(r), id))
}

func (h *Handler) employees(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, size := httpx.Page(r)
	list, total, err := h.svc.Employees(r.Context(),
		EmployeeFilter{Query: q.Get("q"), UnitID: httpx.QueryID(r, "unitId"), Status: q.Get("status")}, lang(r), page, size)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.Page(w, r, list, &response.Paging{Page: page, Size: size, Total: total})
}

func (h *Handler) employee(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	e, err := h.svc.Employee(r.Context(), id, lang(r))
	httpx.Write(w, r, e, err)
}

func (h *Handler) createEmployee(w http.ResponseWriter, r *http.Request) {
	var in EmployeeInput
	if !httpx.Decode(w, r, &in) {
		return
	}
	e, err := h.svc.CreateEmployee(r.Context(), actor(r), lang(r), in)
	httpx.Write(w, r, e, err)
}

func (h *Handler) updateEmployee(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in EmployeeInput
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	e, err := h.svc.UpdateEmployee(r.Context(), actor(r), id, lang(r), in)
	httpx.Write(w, r, e, err)
}

func (h *Handler) setPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var body struct {
		Password string `json:"password"`
	}
	if !ok || !httpx.Decode(w, r, &body) {
		return
	}
	httpx.Write(w, r, true, h.svc.SetPassword(r.Context(), actor(r), id, body.Password))
}

func (h *Handler) revokeSessions(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	n, err := h.svc.RevokeSessions(r.Context(), actor(r), id)
	httpx.Write(w, r, map[string]int64{"sessionsEnded": n}, err)
}

func (h *Handler) dismiss(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	res, err := h.svc.Dismiss(r.Context(), actor(r), id)
	httpx.Write(w, r, res, err)
}

func (h *Handler) addEmployment(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in EmploymentInput
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	res, err := h.svc.AddEmployment(r.Context(), actor(r), id, lang(r), in)
	httpx.Write(w, r, res, err)
}

func (h *Handler) endEmployment(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in EmploymentInput
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	httpx.Write(w, r, true, h.svc.EndEmployment(r.Context(), actor(r), id, in.EndDate))
}

func (h *Handler) addRole(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var in RoleInput
	if !ok || !httpx.Decode(w, r, &in) {
		return
	}
	e, err := h.svc.AddRole(r.Context(), actor(r), id, lang(r), in)
	httpx.Write(w, r, e, err)
}

func (h *Handler) removeRole(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	httpx.Write(w, r, true, h.svc.RemoveRole(r.Context(), actor(r), id))
}

func (h *Handler) linkIdentity(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	var body struct {
		ProviderID      int64  `json:"providerId"`
		ExternalSubject string `json:"externalSubject"`
	}
	if !ok || !httpx.Decode(w, r, &body) {
		return
	}
	e, err := h.svc.LinkIdentity(r.Context(), actor(r), id, body.ProviderID, body.ExternalSubject, lang(r))
	httpx.Write(w, r, e, err)
}

func (h *Handler) unlinkIdentity(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	httpx.Write(w, r, true, h.svc.UnlinkIdentity(r.Context(), actor(r), id))
}
