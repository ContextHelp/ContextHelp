package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// maxRetriesUsage is the --max-retries help text.
var maxRetriesUsage = fmt.Sprintf("resends of this submission, under its idempotency key, when the server asks to wait "+
	"(Retry-After up to %ds) or does not answer (0-%d); a resend never re-runs a failed job",
	int(dpkmsclient.MaxRetryAfter.Seconds()), dpkmsclient.MaxRetries)

// addMaxRetriesFlag registers --max-retries on c.
func addMaxRetriesFlag(c *cobra.Command) {
	c.Flags().Int("max-retries", dpkmsclient.DefaultRetries, maxRetriesUsage)
}

// resendSleep replaces the wait between resends; nil waits for real.
var resendSleep func(ctx context.Context, d time.Duration) error

// retryOption is the client option of cmd's --max-retries: resend a
// submission up to that many times. Out of range is a USAGE error.
func retryOption(cmd *cobra.Command) (dpkmsclient.Option, error) {
	n := dpkmsclient.DefaultRetries
	if f := cmd.Flags().Lookup("max-retries"); f != nil {
		n, _ = cmd.Flags().GetInt("max-retries")
	}
	if n < 0 || n > dpkmsclient.MaxRetries {
		e := output.UsageError(fmt.Sprintf("--max-retries %d: want 0 to %d", n, dpkmsclient.MaxRetries))
		e.SuggestedFix = "e.g. --max-retries 0 to send once"
		return nil, e
	}
	p := dpkmsclient.DefaultRetryPolicy(n)
	p.Sleep = resendSleep
	return dpkmsclient.WithRetry(p), nil
}

// noReplayBody is body as a JSON object with no_replay set: what an
// automatic resend of the submission sends.
func noReplayBody(body any) (map[string]any, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("encode resend body: %w", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("encode resend body: %w", err)
	}
	m["no_replay"] = true
	return m, nil
}

// keptFailed is the error of a resend the server answered with the
// submission's failed job, not re-run: terminal, as a failed job is.
// The reason is the job's error when the caller may read it.
func keptFailed(ctx context.Context, client *dpkmsclient.Client, jobID string) error {
	reason := ""
	if job, err := client.GetJob(ctx, jobID); err == nil && job.Error != "" {
		reason = ": " + job.Error
	}
	return fmt.Errorf("job %s failed%s; not re-run automatically (run \"ctxt job retry %s\")", jobID, reason, jobID)
}
