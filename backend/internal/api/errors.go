package api

import (
	"context"
	"errors"
	"net/http"

	"eden-index/internal/service"
)

// writeServiceErr maps typed service errors to HTTP responses. Unknown
// errors stay a generic 500; caller input problems are 400s and missing
// entities are 404s, so clients can distinguish a bad request from a server
// fault instead of treating both as "something went wrong".
func writeServiceErr(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, context.Canceled):
		return
	case errors.Is(err, service.ErrInvalidInput):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrNotFound), errors.Is(err, service.ErrGapUnavailable), errors.Is(err, service.ErrInsufficientHistory):
		writeErr(w, http.StatusNotFound, err.Error())
	default:
		serverErr(w, err)
	}
}
