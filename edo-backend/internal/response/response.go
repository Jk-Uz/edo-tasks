// Package response is the standard API envelope — the same JSON shape the team's
// other services use, so the frontend handles every API the same way:
//
//	{
//	  "success": true,
//	  "timestamp": "09.11.2026 14:05:00",   // dd.MM.yyyy HH:mm:ss, GMT+5
//	  "data": {...},                        // omitted when null
//	  "paging": {...},                      // omitted when null
//	  "reason": "localized message",        // omitted when empty
//	  "code": "AUTH-NO-SESSION",            // omitted when empty
//	  "totalCount": 0
//	}
package response

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"edo-backend/internal/i18n"
)

// Tashkent is GMT+5 without DST; a fixed zone avoids depending on tzdata.
var Tashkent = time.FixedZone("GMT+5", 5*60*60)

const TimestampLayout = "02.01.2006 15:04:05"

type Response struct {
	Success    bool    `json:"success"`
	Timestamp  string  `json:"timestamp"`
	Data       any     `json:"data,omitempty"`
	Paging     *Paging `json:"paging,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	Code       string  `json:"code,omitempty"`
	TotalCount int64   `json:"totalCount"`
}

type Paging struct {
	Page  int   `json:"page"`
	Size  int   `json:"size"`
	Total int64 `json:"total"`
}

// AppError is an error with an HTTP status and a message code.
type AppError struct {
	Status int
	Code   string
	Params map[string]string
	Err    error // cause; logged for 5xx, never sent to the client
}

func (e *AppError) Error() string {
	if e.Err != nil {
		return e.Code + ": " + e.Err.Error()
	}
	return e.Code
}

func (e *AppError) Unwrap() error { return e.Err }

func BadRequest(code string) *AppError { return &AppError{Status: http.StatusBadRequest, Code: code} }
func Unauthorized(code string) *AppError {
	return &AppError{Status: http.StatusUnauthorized, Code: code}
}
func Forbidden(code string) *AppError { return &AppError{Status: http.StatusForbidden, Code: code} }
func NotFound(code string) *AppError  { return &AppError{Status: http.StatusNotFound, Code: code} }

func now() string { return time.Now().In(Tashkent).Format(TimestampLayout) }

// OK writes 200 with data.
func OK(w http.ResponseWriter, r *http.Request, data any) {
	JSON(w, http.StatusOK, Response{Success: true, Timestamp: now(), Data: data})
}

// Page writes 200 with a list, paging and totalCount.
func Page(w http.ResponseWriter, r *http.Request, items any, p *Paging) {
	JSON(w, http.StatusOK, Response{Success: true, Timestamp: now(), Data: items, Paging: p, TotalCount: p.Total})
}

// Fail writes an error envelope with a reason in the request language.
func Fail(w http.ResponseWriter, r *http.Request, status int, code string, params map[string]string) {
	JSON(w, status, Response{
		Success: false, Timestamp: now(),
		Code: code, Reason: i18n.T(i18n.LangFrom(r.Context()), code, params),
	})
}

// Error writes err: an *AppError keeps its status and code, anything else becomes 500.
func Error(w http.ResponseWriter, r *http.Request, err error) {
	var ae *AppError
	if errors.As(err, &ae) {
		if ae.Status >= 500 {
			slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "code", ae.Code, "err", ae.Err)
		}
		Fail(w, r, ae.Status, ae.Code, ae.Params)
		return
	}
	slog.ErrorContext(r.Context(), "unhandled error", "method", r.Method, "path", r.URL.Path, "err", err)
	Fail(w, r, http.StatusInternalServerError, i18n.CodeInternal, nil)
}

// JSON writes v as JSON with status.
func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write response", "err", err)
	}
}
