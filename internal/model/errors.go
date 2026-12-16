package model

import (
	"errors"
	"fmt"
	"net/http"
)

// AppError is a typed application error carrying an HTTP status code.
type AppError struct {
	Code int
	Msg  string
	Err  error
}

func (e *AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Msg, e.Err)
	}
	return e.Msg
}

// Unwrap exposes the wrapped error.
func (e *AppError) Unwrap() error { return e.Err }

// AsAppError extracts an *AppError from an error chain.
func AsAppError(err error) (*AppError, bool) {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}

// BadRequest builds a 400 error.
func BadRequest(format string, args ...any) *AppError {
	return &AppError{Code: http.StatusBadRequest, Msg: fmt.Sprintf(format, args...)}
}

// NotFound builds a 404 error.
func NotFound(format string, args ...any) *AppError {
	return &AppError{Code: http.StatusNotFound, Msg: fmt.Sprintf(format, args...)}
}

// Unauthorized builds a 401 error.
func Unauthorized(format string, args ...any) *AppError {
	return &AppError{Code: http.StatusUnauthorized, Msg: fmt.Sprintf(format, args...)}
}

// Conflict builds a 409 error.
func Conflict(format string, args ...any) *AppError {
	return &AppError{Code: http.StatusConflict, Msg: fmt.Sprintf(format, args...)}
}

// Internal builds a 500 error wrapping err.
func Internal(err error) *AppError {
	return &AppError{Code: http.StatusInternalServerError, Msg: "internal error", Err: err}
}

// ErrNotFound is returned by stores when a record does not exist.
var ErrNotFound = errors.New("not found")
