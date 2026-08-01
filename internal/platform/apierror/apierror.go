// Package apierror defines the API's error contract: every error response is
// {"code": "STRING_ERROR_CODE", "message": "human-readable"} with a matching
// HTTP status. See docs/backend-implementation-guide.md §8.
package apierror

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

type Error struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

func New(status int, code, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

var (
	ErrUnauthorized = &Error{Status: http.StatusUnauthorized, Code: "UNAUTHORIZED", Message: "session is missing or expired"}
	ErrForbidden    = &Error{Status: http.StatusForbidden, Code: "FORBIDDEN", Message: "you do not have access to this resource"}
	ErrNotFound     = &Error{Status: http.StatusNotFound, Code: "NOT_FOUND", Message: "resource not found"}
	ErrValidation   = &Error{Status: http.StatusUnprocessableEntity, Code: "VALIDATION_ERROR", Message: "request failed validation"}
	ErrInternal     = &Error{Status: http.StatusInternalServerError, Code: "INTERNAL_ERROR", Message: "something went wrong"}
	ErrRateLimited  = &Error{Status: http.StatusTooManyRequests, Code: "RATE_LIMITED", Message: "too many requests, try again later"}
)

func NotFound(message string) *Error { return New(http.StatusNotFound, "NOT_FOUND", message) }
func Validation(message string) *Error {
	return New(http.StatusUnprocessableEntity, "VALIDATION_ERROR", message)
}
func Forbidden(message string) *Error { return New(http.StatusForbidden, "FORBIDDEN", message) }

// Write sends err as the {code, message} JSON body with the right status.
// Any error that isn't an *Error is logged with detail and reported to the
// client as an opaque 500 (never leak internal error strings).
func Write(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		slog.ErrorContext(r.Context(), "unhandled error", "error", err, "path", r.URL.Path)
		apiErr = ErrInternal
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(apiErr.Status)
	_ = json.NewEncoder(w).Encode(apiErr)
}
