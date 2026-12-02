package sqlite

import (
	"context"
	"fmt"
)

// migrate072JobsLLMTimeout adds jobs.user_llm_timeout: the per-run model
// call bound an enqueue client asked for, in nanoseconds. NULL means no
// override, so existing rows keep running under the configured timeouts.
// Idempotent.
func migrate072JobsLLMTimeout(ctx context.Context, d *Driver) error {
	if err := addJobsColumnIfMissing(ctx, d, "user_llm_timeout", "INTEGER"); err != nil {
		return fmt.Errorf("add jobs.user_llm_timeout: %w", err)
	}
	return nil
}
