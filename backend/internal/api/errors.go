package api

import (
	"context"
	"errors"
	"net/http"

	"eden-index/internal/service"
)

// writeContextErr maps request-context failures to explicit HTTP responses.
// Handlers must never return without writing a status/body when the client
// disconnects or a request deadline expires.
func writeContextErr(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, context.Canceled):
		writeErr(w, http.StatusRequestTimeout, "request canceled")
		return true
	case errors.Is(err, context.DeadlineExceeded):
		writeErr(w, http.StatusGatewayTimeout, "request deadline exceeded")
		return true
	}
	return false
}

// writeServiceErr maps typed service errors to HTTP responses. Unknown
// errors stay a generic 500; caller input problems are 400s and missing
// entities are 404s, so clients can distinguish a bad request from a server
// fault instead of treating both as "something went wrong".
func writeServiceErr(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		return
	case writeContextErr(w, err):
		return
	case errors.Is(err, service.ErrInvalidInput):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrNotFound), errors.Is(err, service.ErrGapUnavailable), errors.Is(err, service.ErrInsufficientHistory):
		writeErr(w, http.StatusNotFound, err.Error())
	default:
		serverErr(w, err)
	}
}
