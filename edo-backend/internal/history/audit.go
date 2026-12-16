// Package history writes the append-only audit log (and, later, task history).
package history

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Audit actions.
const (
	ActionLogin          = "LOGIN"
	ActionLoginFailed    = "LOGIN_FAILED"
	ActionLogout         = "LOGOUT"
	ActionAccountLocked  = "ACCOUNT_LOCKED"
	ActionAdminBootstrap = "ADMIN_BOOTSTRAP"
	ActionLoginRefused   = "LOGIN_REFUSED" // signed in at the provider, but not allowed here
	ActionIdentityLinked = "IDENTITY_LINKED"
	ActionProviderSaved  = "AUTH_PROVIDER_SAVED"
	ActionProviderDelete = "AUTH_PROVIDER_DELETED"

	// Administration changes; details carry what was done (BR-092).
	ActionReferenceChanged   = "REFERENCE_CHANGED"
	ActionSettingChanged     = "SETTING_CHANGED"
	ActionCustomFieldChanged = "CUSTOM_FIELD_CHANGED"
	ActionOrgChanged         = "ORG_CHANGED" // organisation, unit, position, employee, workplace, role

	// ActionAccessDenied: someone asked for a task or file outside their visibility (MSG-12).
	ActionAccessDenied = "ACCESS_DENIED"

	ActionFileDownloaded = "FILE_DOWNLOADED"
	ActionFileRejected   = "FILE_REJECTED" // a virus was found

	// ActionPinflLookup: an administrator asked the population register for a person by PINFL.
	ActionPinflLookup = "PINFL_LOOKUP"

	// ActionDataEncrypted: the one-time conversion sealed the stored task content, including
	// the content kept in the append-only logs (docs/data-encryption.md, D42, D47).
	ActionDataEncrypted = "DATA_ENCRYPTED"
)

// Entry is one audit record. ActorID is nil for the system or an unknown caller.
type Entry struct {
	ActorID    *int64
	Action     string
	ObjectType string
	ObjectID   string
	Details    map[string]any
	IP         string
}

type Audit struct {
	pool *pgxpool.Pool
}

func NewAudit(pool *pgxpool.Pool) *Audit { return &Audit{pool: pool} }

// Write stores e. A failure is logged and does not fail the caller's action.
func (a *Audit) Write(ctx context.Context, e Entry) {
	details := []byte("{}")
	if e.Details != nil {
		if b, err := json.Marshal(e.Details); err == nil {
			details = b
		}
	}
	_, err := a.pool.Exec(ctx,
		`insert into audit_log (actor_id, action, object_type, object_id, details, ip)
		 values ($1, $2, nullif($3, ''), nullif($4, ''), $5, nullif($6, ''))`,
		e.ActorID, e.Action, e.ObjectType, e.ObjectID, details, e.IP)
	if err != nil {
		slog.ErrorContext(ctx, "audit write failed", "action", e.Action, "err", err)
	}
}
