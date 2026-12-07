package auth

import (
	"errors"
	"net/http"
	"net/url"

	"github.com/go-chi/chi/v5"

	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

const (
	flowCookieName = "edo_sso"
	callbackPath   = "/api/v1/auth/callback"
	// loginPage is the frontend route that shows sign-in errors (?error=<code>).
	loginPage = "/login"
)

// ssoLogin sends the browser to the provider's sign-in page.
// GET /auth/login/{provider}?returnTo=/tasks/15
func (h *Handler) ssoLogin(w http.ResponseWriter, r *http.Request) {
	if chi.URLParam(r, "provider") == UrbanProviderCode && h.svc.UrbanEnabled() {
		h.urbanLogin(w, r)
		return
	}
	redirectURL, flow, err := h.svc.BeginSSO(r.Context(), chi.URLParam(r, "provider"), r.URL.Query().Get("returnTo"))
	if err != nil {
		h.failToLoginPage(w, r, err)
		return
	}
	h.setFlowCookie(w, flow, int(flowTTL.Seconds()))
	http.Redirect(w, r, redirectURL, http.StatusFound)
}

// ssoCallback is where the provider sends the browser back. It always answers with a
// redirect — to the page the person wanted, or to the login page with an error code —
// because this is a page navigation, not an API call.
func (h *Handler) ssoCallback(w http.ResponseWriter, r *http.Request) {
	if chi.URLParam(r, "provider") == UrbanProviderCode && h.svc.UrbanEnabled() {
		h.urbanCallback(w, r)
		return
	}
	flow := ""
	if c, err := r.Cookie(flowCookieName); err == nil {
		flow = c.Value
	}
	h.setFlowCookie(w, "", -1) // one attempt per flow

	if err := r.ParseForm(); err != nil { // some providers POST the answer
		h.failToLoginPage(w, r, response.BadRequest(i18n.CodeBadRequest))
		return
	}
	token, returnTo, err := h.svc.CompleteSSO(r.Context(), chi.URLParam(r, "provider"), flow,
		r.Form.Get("state"), r.Form.Get("code"), clientIP(r), r.UserAgent())
	if err != nil {
		h.failToLoginPage(w, r, err)
		return
	}
	h.setCookie(w, token, int(h.cfg.TTL.Seconds()))
	http.Redirect(w, r, returnTo, http.StatusFound)
}

func (h *Handler) failToLoginPage(w http.ResponseWriter, r *http.Request, err error) {
	code := i18n.CodeInternal
	var ae *response.AppError
	if errors.As(err, &ae) {
		code = ae.Code
	}
	if code == i18n.CodeInternal {
		response.Error(w, r, err) // logs it
		return
	}
	http.Redirect(w, r, loginPage+"?error="+url.QueryEscape(code), http.StatusFound)
}

// setFlowCookie: SameSite=Lax (not Strict) because the callback arrives as a navigation
// from the provider's site; the cookie is limited to the callback path and lives minutes.
func (h *Handler) setFlowCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     flowCookieName,
		Value:    value,
		Path:     callbackPath,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.cfg.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}
