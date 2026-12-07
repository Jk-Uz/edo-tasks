package auth

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

// urbanToken returns the urban.uz access token of the request: Authorization: Bearer when
// allowed (the header wins, as in the other urban services), else the urban_at cookie.
func (h *Handler) urbanToken(r *http.Request) (token string, fromCookie bool) {
	cfg := h.svc.UrbanConfig()
	if cfg.AllowBearerHeader {
		if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "Bearer ") {
			return strings.TrimSpace(a[7:]), false
		}
	}
	if c, err := r.Cookie(cfg.Cookie.Name); err == nil && c.Value != "" {
		return c.Value, true
	}
	return "", false
}

// bearerWins: a request that carries an urban.uz Bearer token is answered for that token,
// even when the browser also has a session cookie of ours.
func (h *Handler) bearerWins(r *http.Request) bool {
	if !h.svc.UrbanEnabled() {
		return false
	}
	token, fromCookie := h.urbanToken(r)
	return token != "" && !fromCookie
}

// setUrbanCookie writes the shared urban_at cookie, with the same attributes the other urban
// services give it (HttpOnly, SameSite=Strict, Path=/); maxAge < 0 removes it.
func (h *Handler) setUrbanCookie(w http.ResponseWriter, value string, maxAge int) {
	cfg := h.svc.UrbanConfig()
	http.SetCookie(w, &http.Cookie{
		Name:     cfg.Cookie.Name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   cfg.Cookie.Secure,
		SameSite: http.SameSiteStrictMode,
	})
}

// urbanTicket exchanges the code the SSO sent back for a token, stores it in the urban_at
// cookie and returns the token (as the other urban services do) with the signed-in person —
// for a frontend that runs the redirect itself. A frontend on another origin (localhost:3000)
// does not get the cookie back and sends the token as Authorization: Bearer.
// GET /auth/ticket/{code}
func (h *Handler) urbanTicket(w http.ResponseWriter, r *http.Request) {
	if !h.svc.UrbanEnabled() {
		response.Error(w, r, ssoNotConfigured(nil))
		return
	}
	tok, p, err := h.svc.UrbanTicket(r.Context(), chi.URLParam(r, "code"), clientIP(r))
	if err != nil {
		response.Error(w, r, err)
		return
	}
	h.setUrbanCookie(w, tok.AccessToken, int(h.svc.UrbanConfig().Cookie.Expiration.Seconds()))
	response.OK(w, r, struct {
		*UrbanToken
		User *Principal `json:"user"`
	}{tok, p})
}

// urbanLogin sends the browser to the SSO sign-in page; the page the person wanted is kept
// in the flow cookie until the callback.
func (h *Handler) urbanLogin(w http.ResponseWriter, r *http.Request) {
	target := h.svc.UrbanAuthorizeURL()
	if target == "" {
		h.failToLoginPage(w, r, response.BadRequest(i18n.CodeSSONotConfigured))
		return
	}
	h.setFlowCookie(w, safeReturnTo(r.URL.Query().Get("returnTo")), int(flowTTL.Seconds()))
	http.Redirect(w, r, target, http.StatusFound)
}

// urbanCallback finishes the server-run redirect: code → token → urban_at cookie → back to
// the page the person wanted, or to the login page with an error code.
func (h *Handler) urbanCallback(w http.ResponseWriter, r *http.Request) {
	returnTo := "/"
	if c, err := r.Cookie(flowCookieName); err == nil {
		returnTo = safeReturnTo(c.Value)
	}
	h.setFlowCookie(w, "", -1)
	if err := r.ParseForm(); err != nil {
		h.failToLoginPage(w, r, response.BadRequest(i18n.CodeBadRequest))
		return
	}
	tok, _, err := h.svc.UrbanTicket(r.Context(), r.Form.Get("code"), clientIP(r))
	if err != nil {
		h.failToLoginPage(w, r, err)
		return
	}
	h.setUrbanCookie(w, tok.AccessToken, int(h.svc.UrbanConfig().Cookie.Expiration.Seconds()))
	http.Redirect(w, r, returnTo, http.StatusFound)
}
