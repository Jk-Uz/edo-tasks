// Package httpx holds small helpers shared by the HTTP handlers.
package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"edo-backend/internal/i18n"
	"edo-backend/internal/response"
)

// Invalid is a 400 the user can fix; detail says what is wrong.
func Invalid(format string, a ...any) error {
	return &response.AppError{Status: http.StatusBadRequest, Code: i18n.CodeValidation,
		Params: map[string]string{"detail": fmt.Sprintf(format, a...)}}
}

// Conflict is a 409: the request is well-formed but the current data does not allow it.
func Conflict(format string, a ...any) error {
	return &response.AppError{Status: http.StatusConflict, Code: i18n.CodeConflict,
		Params: map[string]string{"detail": fmt.Sprintf(format, a...)}}
}

// NotFound is a 404 for a missing record.
func NotFound() error { return response.NotFound(i18n.CodeNotFound) }

// Decode reads a JSON body (up to 1 MB) into v. On failure it writes the 400 and returns false.
func Decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		response.Error(w, r, response.BadRequest(i18n.CodeBadRequest))
		return false
	}
	return true
}

// ID reads a numeric path parameter. On failure it writes the 404 and returns false.
func ID(w http.ResponseWriter, r *http.Request, name string) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 64)
	if err != nil || id <= 0 {
		response.Error(w, r, NotFound())
		return 0, false
	}
	return id, true
}

// Page reads ?page (0-based) and ?size (default 20, at most 200).
func Page(r *http.Request) (page, size int) {
	page, _ = strconv.Atoi(r.URL.Query().Get("page"))
	size, _ = strconv.Atoi(r.URL.Query().Get("size"))
	if page < 0 {
		page = 0
	}
	if size <= 0 {
		size = 20
	}
	if size > 200 {
		size = 200
	}
	return page, size
}

// QueryID reads an optional numeric query parameter; 0 when absent or malformed.
func QueryID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64)
	return id
}

// Write sends data, or the error when err is not nil.
func Write(w http.ResponseWriter, r *http.Request, data any, err error) {
	if err != nil {
		response.Error(w, r, err)
		return
	}
	response.OK(w, r, data)
}

// PostgreSQL error classes the services translate into user messages.
const (
	pgUnique     = "23505"
	pgForeignKey = "23503"
	pgCheck      = "23514"
)

func pgCode(err error) (code, constraint string) {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return pe.Code, pe.ConstraintName
	}
	return "", ""
}

// IsUnique reports whether err is a unique violation; constraint is the index that fired.
func IsUnique(err error) (constraint string, ok bool) {
	code, c := pgCode(err)
	return c, code == pgUnique
}

// IsInUse reports whether err is a foreign-key violation, i.e. the row is referenced elsewhere.
func IsInUse(err error) bool {
	code, _ := pgCode(err)
	return code == pgForeignKey
}

// IsCheck reports whether err is a check-constraint violation.
func IsCheck(err error) (constraint string, ok bool) {
	code, c := pgCode(err)
	return c, code == pgCheck
}
