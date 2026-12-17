package service

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A Dropbox run carries the requested profile in its job like the other
// importers do.
func TestRunImporterDropboxKeepsProfile(t *testing.T) {
	svc := admittedService(t, newAdmissionClock())
	run, err := svc.RunImporter(ownerCtx(), ImporterDropbox, ImporterRunRequest{
		Profile: "work", AccessToken: "dbx-test", Path: "/docs",
	})
	require.NoError(t, err)
	assert.Equal(t, "work", run.Profile)
	job, err := svc.store.Jobs().Get(context.Background(), run.RunID)
	require.NoError(t, err)
	var meta map[string]any
	require.NoError(t, json.Unmarshal([]byte(job.Payload), &meta))
	assert.Equal(t, "work", meta["profile"])
	assert.Equal(t, "/docs", meta["dropbox_path"])
}

// The Dropbox fetcher has no time filter (a cursor resumes a sync), so a
// Dropbox run with since is refused rather than run unfiltered, dry run
// included, and creates no job.
func TestRunImporterDropboxRefusesSince(t *testing.T) {
	svc := admittedService(t, newAdmissionClock())
	since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, dry := range []bool{false, true} {
		_, err := svc.RunImporter(ownerCtx(), ImporterDropbox, ImporterRunRequest{
			AccessToken: "dbx-test", Since: &since, DryRun: dry,
		})
		require.Error(t, err)
		assert.True(t, errors.Is(err, ErrInvalidSubmission), "dry=%v: %v", dry, err)
		assert.Contains(t, err.Error(), "since")
	}
	jobs, total, err := svc.store.Jobs().List(context.Background(), storage.JobFilter{})
	require.NoError(t, err)
	assert.Zero(t, total, "%v", jobs)
}
