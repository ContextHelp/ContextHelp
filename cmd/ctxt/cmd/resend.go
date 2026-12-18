package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"hop.top/kit/go/console/output"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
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

// keptAnswer is a submission answer naming an earlier job that ended
// without a result (failed, or cancelled) and was not re-run.
type keptAnswer struct {
	JobID  string
	Status string
	// Dedup is set when the server matched an identical request's
	// content (not the idempotency key); Bypass when the command has
	// --no-dedup to send the content anyway.
	Dedup, Bypass bool
}

// endedStatus reports whether an answer's status names a job that ended
// without a result.
func endedStatus(status string) bool {
	return status == string(storage.JobFailed) || status == string(storage.JobCancelled)
}

// keptFailed is the error of a submission the server answered with an
// earlier job that failed or was cancelled, not re-run: terminal, as
// such a job is. It says how to run the content again: a failed job is
// retried; a dedup answer is bypassed with --no-dedup or, without it,
// sent again once the dedup window has passed. The reason is the job's
// error when the caller may read it.
func keptFailed(ctx context.Context, client *dpkmsclient.Client, a keptAnswer) error {
	ended := "was cancelled"
	var how []string
	if a.Status != string(storage.JobCancelled) {
		ended = "failed"
		if job, err := client.GetJob(ctx, a.JobID); err == nil && job.Error != "" {
			ended += ": " + job.Error
		}
		how = append(how, fmt.Sprintf("run %q", "ctxt job retry "+a.JobID))
	}
	what := "not re-run automatically"
	if a.Dedup {
		what = "same content as this request; not run again"
		if a.Bypass {
			how = append(how, "send it with --no-dedup")
		} else {
			how = append(how, fmt.Sprintf("send it again after %dm", int(service.DedupWindow.Minutes())))
		}
	}
	return fmt.Errorf("job %s %s; %s (%s)", a.JobID, ended, what, strings.Join(how, ", or "))
}
