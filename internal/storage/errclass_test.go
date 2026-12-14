package storage

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// ErrorClass names an error by a fixed label, never its text.
func TestErrorClass(t *testing.T) {
	const marker = "user-text-7c2e"
	for _, c := range []struct {
		err  error
		want string
	}{
		{errors.New(marker), "unclassified"},
		{context.Canceled, "canceled"},
		{fmt.Errorf("read %q: %w", marker, context.DeadlineExceeded), "deadline_exceeded"},
		{fmt.Errorf("get %q: %w", marker, ErrNotFound), "not_found"},
		{fmt.Errorf("x: %w", ErrAlreadyExists), "already_exists"},
		{fmt.Errorf("x: %w", ErrNoViewer), "no_viewer"},
		{fmt.Errorf("x: %w", ErrRestrictedViewer), "restricted_viewer"},
		{fmt.Errorf("x: %w", ErrNotImplemented), "not_implemented"},
	} {
		if got := ErrorClass(c.err); got != c.want {
			t.Errorf("ErrorClass(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
