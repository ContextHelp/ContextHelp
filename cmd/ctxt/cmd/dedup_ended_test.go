package cmd

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// An identical request the server answers with a pending job prints the
// job and the dedup note; once that job failed or was cancelled, the
// same request exits non-zero, says the earlier job ended so and how to
// run the content again, and nothing re-runs.
func TestCLIDedupAnswerOnEndedJob(t *testing.T) {
	for _, tc := range []struct {
		name   string
		args   func(t *testing.T, content string) []string
		bypass bool
	}{
		{"capture", func(_ *testing.T, c string) []string { return []string{"capture", c} }, true},
		{"analyze", func(_ *testing.T, c string) []string { return []string{"analyze", c} }, true},
		{"capture page", func(t *testing.T, c string) []string {
			return []string{"capture", "page", "https://example.com/ended", "--content-file", tempText(t, "page.txt", c)}
		}, false},
	} {
		for _, status := range []storage.JobStatus{storage.JobFailed, storage.JobCancelled} {
			t.Run(tc.name+"/"+string(status), func(t *testing.T) {
				db := setupTestDB(t)
				ctx := context.Background()
				args := append(tc.args(t, "content that ends "+string(status)), "--server", db.Server.URL)

				out, err := db.exec(args...)
				require.NoError(t, err, out)
				jobID := jobIDIn(t, out)

				out, err = db.exec(args...)
				require.NoError(t, err, out)
				assert.Equal(t, jobID, jobIDIn(t, out))
				assert.Contains(t, out, "note: same content as job "+jobID+" sent")

				switch status {
				case storage.JobFailed:
					require.NoError(t, db.Driver.Jobs().Fail(ctx, jobID, "provider down"))
				case storage.JobCancelled:
					require.NoError(t, db.Driver.Jobs().Cancel(ctx, jobID))
				}
				out, err = db.exec(args...)
				require.Error(t, err, out)
				msg := err.Error()
				switch status {
				case storage.JobFailed:
					assert.Contains(t, msg, "job "+jobID+" failed: provider down")
					assert.Contains(t, msg, `ctxt job retry `+jobID)
				case storage.JobCancelled:
					assert.Contains(t, msg, "job "+jobID+" was cancelled")
					assert.NotContains(t, msg, "job retry", "a cancelled job cannot be retried")
				}
				assert.Contains(t, msg, "same content")
				if tc.bypass {
					assert.Contains(t, msg, "--no-dedup")
				} else {
					assert.Contains(t, msg, "after 10m")
				}
				job, err := db.Driver.Jobs().Get(ctx, jobID)
				require.NoError(t, err)
				assert.Equal(t, status, job.Status, "not re-run")
				assert.Zero(t, job.ReplayCount)
				_, total, err := db.Driver.Jobs().List(ctx, storage.JobFilter{})
				require.NoError(t, err)
				assert.Equal(t, 1, total, "nothing new enqueued")
			})
		}
	}
}
