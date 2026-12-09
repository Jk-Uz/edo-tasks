package org

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"edo-backend/internal/history"
	"edo-backend/internal/httpx"
	"edo-backend/internal/i18n"
	"edo-backend/internal/reestr"
	"edo-backend/internal/response"
)

// PinflLookup is what the population register says about a PINFL, for the staff form:
// the name to fill in, and whether the person is already an employee.
type PinflLookup struct {
	PINFL      string `json:"pinfl"`
	FullName   string `json:"fullName"` // last, first, middle name in the Uzbek (Latin) spelling
	FullNameRu string `json:"fullNameRu"`
	LastName   string `json:"lastName"`
	FirstName  string `json:"firstName"`
	MiddleName string `json:"middleName"`
	BirthDate  string `json:"birthDate"`
	// Employee: the active employee who already has this PINFL; a second one cannot be added.
	Employee *EmployeeRef `json:"employee"`
}

// EmployeeRef names an employee.
type EmployeeRef struct {
	ID       int64  `json:"id"`
	FullName string `json:"fullName"`
}

// LookupPinfl asks the population register for the person with this PINFL. Every
// lookup is written to the audit log: it reads a citizen's personal data.
func (s *Service) LookupPinfl(ctx context.Context, actor int64, pinfl string) (*PinflLookup, error) {
	pinfl = strings.TrimSpace(pinfl)
	if !pinflRe.MatchString(pinfl) {
		return nil, httpx.Invalid("pinfl must be 14 digits")
	}
	if !s.reestr.Enabled() {
		return nil, &response.AppError{Status: http.StatusServiceUnavailable, Code: i18n.CodePinflLookupOff}
	}
	out := &PinflLookup{PINFL: pinfl}
	var ref EmployeeRef
	err := s.pool.QueryRow(ctx, `select id, full_name from employee where pinfl = $1 and status = 'ACTIVE'`, pinfl).Scan(&ref.ID, &ref.FullName)
	switch {
	case err == nil:
		out.Employee = &ref
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}

	p, err := s.reestr.Find(ctx, pinfl)
	found := err == nil
	s.audit.Write(ctx, history.Entry{ActorID: &actor, Action: history.ActionPinflLookup, ObjectType: "pinfl",
		ObjectID: maskPinfl(pinfl), Details: map[string]any{"found": found}})
	switch {
	case errors.Is(err, reestr.ErrNotFound):
		return nil, &response.AppError{Status: http.StatusNotFound, Code: i18n.CodePinflNotFound}
	case err != nil:
		slog.WarnContext(ctx, "population register lookup failed", "err", err)
		return nil, &response.AppError{Status: http.StatusBadGateway, Code: i18n.CodePinflLookupFailed, Err: err}
	}
	out.FullName, out.FullNameRu = p.FullName("uz"), p.FullName("ru")
	out.LastName, out.FirstName, out.MiddleName = p.LastName.Uz, p.FirstName.Uz, p.MiddleName.Uz
	out.BirthDate = p.BirthDate
	return out, nil
}

// maskPinfl keeps the first and last four digits, as the staff screens show it.
func maskPinfl(p string) string {
	if len(p) <= 8 {
		return p
	}
	return p[:4] + strings.Repeat("*", len(p)-8) + p[len(p)-4:]
}
