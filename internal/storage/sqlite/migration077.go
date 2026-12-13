package sqlite

import (
	"context"
	"fmt"
)

// migrate077JobCaptureLink adds jobs.user_part_of and jobs.user_sitting_id:
// the object a capture's result is linked part-of (an attach target or
// the page object of the capture's URL) and the sitting the capture was
// taken in. A row written before carries neither and links nothing.
// Idempotent per column.
func migrate077JobCaptureLink(ctx context.Context, d *Driver) error {
	if err := addJobsColumnIfMissing(ctx, d, "user_part_of", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("add jobs.user_part_of: %w", err)
	}
	if err := addJobsColumnIfMissing(ctx, d, "user_sitting_id", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("add jobs.user_sitting_id: %w", err)
	}
	return nil
}
