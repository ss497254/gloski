// Package httpapi holds the response helpers and middleware shared by the
// master's browser-facing API.
package httpapi

import (
	"encoding/json"
	"net/http"

	"github.com/ss497254/gloski/internal/logger"
)

// Response represents a standard API response
type Response struct {
	Success bool        `json:"success"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
	// Code is a stable error code from internal/errcode, when the failure has
	// one, so a client can act on it without parsing the message.
	Code string `json:"code,omitempty"`
}

// JSON writes a JSON response with the given status code
func JSON(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		logger.Error("failed to encode JSON response: %v", err)
	}
}

// Success writes a successful JSON response
func Success(w http.ResponseWriter, data interface{}) {
	JSON(w, http.StatusOK, data)
}

// SuccessWithMessage writes a successful JSON response with a wrapper
func SuccessWithMessage(w http.ResponseWriter, data interface{}) {
	JSON(w, http.StatusOK, Response{Success: true, Data: data})
}

// Error writes an error JSON response
func Error(w http.ResponseWriter, status int, message string) {
	JSON(w, status, Response{Success: false, Error: message})
}

// ErrorWithCode writes an error JSON response that carries a stable error
// code. The code is also put on the request's "api" log line and span.
func ErrorWithCode(w http.ResponseWriter, status int, code, message string) {
	RecordErrorCode(w, code)
	JSON(w, status, Response{Success: false, Error: message, Code: code})
}

// RecordErrorCode tells the logging middleware which error code a response
// carries, for handlers that write their own error body.
func RecordErrorCode(w http.ResponseWriter, code string) {
	if code == "" {
		return
	}
	for w != nil {
		if recorder, ok := w.(interface{ recordErrorCode(string) }); ok {
			recorder.recordErrorCode(code)
			return
		}
		unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return
		}
		w = unwrapper.Unwrap()
	}
}

// BadRequest writes a 400 error response
func BadRequest(w http.ResponseWriter, message string) {
	Error(w, http.StatusBadRequest, message)
}

// Unauthorized writes a 401 error response
func Unauthorized(w http.ResponseWriter, message string) {
	Error(w, http.StatusUnauthorized, message)
}

// Forbidden writes a 403 error response
func Forbidden(w http.ResponseWriter, message string) {
	Error(w, http.StatusForbidden, message)
}

// NotFound writes a 404 error response
func NotFound(w http.ResponseWriter, message string) {
	Error(w, http.StatusNotFound, message)
}

// InternalError writes a 500 error response with the plain reason. The detail
// is always included: without it the dashboard can only show a generic
// failure, and the operator has to read the master log to know what happened.
func InternalError(w http.ResponseWriter, context string, detail string) {
	logger.Error("%s: %s", context, detail)

	message := context
	if detail != "" {
		message = context + ": " + detail
	}

	Error(w, http.StatusInternalServerError, message)
}
