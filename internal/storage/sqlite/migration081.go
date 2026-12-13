package sqlite

import (
	"context"
	"fmt"
)

// migrate081JobListOf adds jobs.user_list_of: the list an item capture's
// result is linked into ("" for any other job). Idempotent.
func migrate081JobListOf(ctx context.Context, d *Driver) error {
	if err := addJobsColumnIfMissing(ctx, d, "user_list_of", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("add jobs.user_list_of: %w", err)
	}
	return nil
}
