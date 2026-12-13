package sqlite

import (
	"context"
	"fmt"
)

// migrate080JobAnchor adds jobs.user_anchor: the text-quote anchor a
// selection capture carries to the worker, as JSON text ("" for none).
// Idempotent.
func migrate080JobAnchor(ctx context.Context, d *Driver) error {
	if err := addJobsColumnIfMissing(ctx, d, "user_anchor", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("add jobs.user_anchor: %w", err)
	}
	return nil
}
