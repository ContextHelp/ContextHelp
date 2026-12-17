package sqlite

import (
	"context"
	"fmt"
)

// migrate085JobElements adds jobs.user_elements: an element capture's
// parts (selector and heading, in order) on their way to the worker, as
// JSON text ("" for none). Idempotent.
func migrate085JobElements(ctx context.Context, d *Driver) error {
	if err := addJobsColumnIfMissing(ctx, d, "user_elements", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("add jobs.user_elements: %w", err)
	}
	return nil
}
