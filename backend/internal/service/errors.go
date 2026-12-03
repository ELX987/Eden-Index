package service

import "errors"

// Typed errors used by the service layer. API handlers map them to HTTP
// status codes; everything else stays a 500.
var (
	// ErrInvalidInput means the caller supplied a value the API can reject
	// with 400 (unknown type/group, malformed id, unsupported mode).
	ErrInvalidInput = errors.New("invalid input")

	// ErrNotFound means the requested entity does not exist.
	ErrNotFound = errors.New("not found")

	// ErrGapUnavailable means no comparable order-book snapshot exists yet.
	ErrGapUnavailable = errors.New("no comparable order-book snapshot")

	// ErrInsufficientHistory means the time-series model needs more data.
	ErrInsufficientHistory = errors.New("not enough history")
)
