package sqlite

import (
	"context"
	"fmt"
)

// migrate071JobPrincipal adds jobs.user_principal and jobs.user_identity:
// the principal that submitted a job and the identity it authenticated
// through, so the worker runs the job's source-key lookup and update under
// that principal's viewer. A row written before carries none and runs as
// the system, as every job did. Idempotent per column.
func migrate071JobPrincipal(ctx context.Context, d *Driver) error {
	if err := addJobsColumnIfMissing(ctx, d, "user_principal", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("add jobs.user_principal: %w", err)
	}
	if err := addJobsColumnIfMissing(ctx, d, "user_identity", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("add jobs.user_identity: %w", err)
	}
	return nil
}
