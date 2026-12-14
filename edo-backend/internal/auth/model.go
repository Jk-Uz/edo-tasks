// Package auth signs people in and keeps their sessions.
//
// An outside provider (SSO) only proves who the person is; the service then opens its own
// session, and roles always come from role_assignment. The session is an opaque random
// token in an HttpOnly cookie; only its SHA-256 is stored.
package auth

import (
	"context"
	"slices"
)

// System roles (fixed for every installation).
const (
	RoleGiver    = "GIVER"    // topshiriq beruvchi
	RoleExecutor = "EXECUTOR" // ijrochi
	RoleHead     = "HEAD"     // rahbar
	RoleAdmin    = "ADMIN"    // administrator
)

// Role is one role of a person. ScopeUnitID nil means the whole organisation;
// otherwise the role covers that unit and everything below it.
type Role struct {
	Role        string `json:"role"`
	ScopeUnitID *int64 `json:"scopeUnitId"`
}

// Principal is the signed-in person, stored in the request context.
type Principal struct {
	EmployeeID int64  `json:"id"`
	FullName   string `json:"fullName"`
	Login      string `json:"login"`
	Locale     string `json:"locale"`
	Roles      []Role `json:"roles"`

	SessionID int64 `json:"-"`
}

// HasRole reports whether the person has at least one of roles.
func (p *Principal) HasRole(roles ...string) bool {
	if p == nil {
		return false
	}
	for _, r := range p.Roles {
		if slices.Contains(roles, r.Role) {
			return true
		}
	}
	return false
}

// FullAccess reports whether the person has all four system roles (giver, executor, head
// and administrator), whatever their scopes. Such a person sees every task and may take
// every action on it, also an executor's (on that executor's behalf); the history still
// records them as the one who acted.
func (p *Principal) FullAccess() bool {
	if p == nil {
		return false
	}
	for _, r := range []string{RoleGiver, RoleExecutor, RoleHead, RoleAdmin} {
		if !p.HasRole(r) {
			return false
		}
	}
	return true
}

type principalKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom returns the signed-in person or nil.
func PrincipalFrom(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey{}).(*Principal)
	return p
}
