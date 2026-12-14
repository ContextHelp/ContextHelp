package storage

import (
	"context"
	"errors"
)

// ErrorClass names err by a fixed label, never its text: the storage or
// context sentinel it wraps, or "unclassified". A log record above debug
// carries this label instead of the error (ADR-093 §4).
func ErrorClass(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, ErrNoViewer):
		return "no_viewer"
	case errors.Is(err, ErrRestrictedViewer):
		return "restricted_viewer"
	case errors.Is(err, ErrNotFound):
		return "not_found"
	case errors.Is(err, ErrAlreadyExists):
		return "already_exists"
	case errors.Is(err, ErrNotImplemented):
		return "not_implemented"
	}
	return "unclassified"
}
