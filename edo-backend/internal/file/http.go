package file

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"edo-backend/internal/auth"
	"edo-backend/internal/httpx"
	"edo-backend/internal/response"
)

type Handler struct{ svc *Service }

func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func (h *Handler) Routes(r chi.Router) {
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireAuth)
		r.Post("/files", h.upload)
		r.Get("/files/{id}/download", h.download)
	})
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireRole(auth.RoleAdmin))
		r.Post("/settings/branding/logo", h.setLogo)
		r.Delete("/settings/branding/logo", h.removeLogo)
	})
	r.Get("/public/logo", h.logo)
}

// part returns the first part named "file" of a multipart upload, streamed, not buffered.
func part(r *http.Request) (*multipart.Part, error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	for {
		p, err := mr.NextPart()
		if err != nil {
			return nil, err
		}
		if p.FormName() == "file" && p.FileName() != "" {
			return p, nil
		}
		p.Close()
	}
}

func (h *Handler) upload(w http.ResponseWriter, r *http.Request) {
	p, err := part(r)
	if err != nil {
		response.Error(w, r, httpx.Invalid("send the file as multipart/form-data in the field \"file\""))
		return
	}
	defer p.Close()
	f, err := h.svc.Upload(r.Context(), auth.PrincipalFrom(r.Context()), p.FileName(), p)
	httpx.Write(w, r, f, err)
}

// serve sends file contents. Files are always offered as a download and the browser is told
// not to guess their type, so an uploaded page or script can never run in the system's origin.
func serve(w http.ResponseWriter, f *File, body io.ReadCloser, disposition, cache string) {
	defer body.Close()
	w.Header().Set("Content-Type", f.ContentType)
	w.Header().Set("Content-Length", fmt.Sprint(f.Size))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`%s; filename="file"; filename*=UTF-8''%s`, disposition, url.PathEscape(f.Name)))
	w.Header().Set("Cache-Control", cache)
	io.Copy(w, body)
}

func (h *Handler) download(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.ID(w, r, "id")
	if !ok {
		return
	}
	f, body, err := h.svc.Download(r.Context(), auth.PrincipalFrom(r.Context()), id)
	if err != nil {
		response.Error(w, r, err)
		return
	}
	serve(w, f, body, "attachment", "private, no-store")
}

func (h *Handler) setLogo(w http.ResponseWriter, r *http.Request) {
	p, err := part(r)
	if err != nil {
		response.Error(w, r, httpx.Invalid("send the image as multipart/form-data in the field \"file\""))
		return
	}
	defer p.Close()
	f, err := h.svc.SetLogo(r.Context(), auth.PrincipalFrom(r.Context()), p.FileName(), p)
	httpx.Write(w, r, f, err)
}

func (h *Handler) removeLogo(w http.ResponseWriter, r *http.Request) {
	httpx.Write(w, r, true, h.svc.RemoveLogo(r.Context(), auth.PrincipalFrom(r.Context())))
}

// logo is public: the login page shows it before anyone signs in.
func (h *Handler) logo(w http.ResponseWriter, r *http.Request) {
	f, body, err := h.svc.Logo(r.Context())
	switch {
	case errors.Is(err, ErrNotStored) || err == nil && f == nil:
		response.Error(w, r, httpx.NotFound())
	case err != nil:
		response.Error(w, r, err)
	default:
		serve(w, f, body, "inline", "public, max-age=300")
	}
}
