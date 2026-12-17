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

// Importer runs are the owner's: slack and discord make the server read
// a path the caller names, dropbox stores the caller's token in the job.
// The service refuses any other caller itself, whatever transport
// reaches it: a restricted principal (even one holding every grant) and
// a context with no viewer get ErrOwnerOnlyImporter, dry run included,
// before any check of the request, and no job is created.
func TestRunImporterOwnerOnly(t *testing.T) {
	svc := admittedService(t, newAdmissionClock())
	reqs := map[string]ImporterRunRequest{
		ImporterSlack:   {ExportDir: "/etc"},
		ImporterDiscord: {ExportFile: "/etc/passwd"},
		ImporterDropbox: {AccessToken: "dbx-test"},
	}
	callers := map[string]context.Context{
		"principal":   principalCtx(t, "prn_a"),
		"every grant": everyGrantCtx(t),
		"no viewer":   context.Background(),
	}
	for kind, req := range reqs {
		for name, ctx := range callers {
			for _, dry := range []bool{false, true} {
				r := req
				r.DryRun = dry
				run, err := svc.RunImporter(ctx, kind, r)
				require.ErrorIs(t, err, ErrOwnerOnlyImporter, "%s %s dry=%v", kind, name, dry)
				assert.Equal(t, ImporterRun{}, run)
			}
		}
		_, err := svc.RunImporter(principalCtx(t, "prn_a"), kind, ImporterRunRequest{})
		require.ErrorIs(t, err, ErrOwnerOnlyImporter, "%s: the owner check comes before the request's", kind)
	}
	_, total, err := svc.store.Jobs().List(context.Background(), storage.JobFilter{})
	require.NoError(t, err)
	assert.Zero(t, total)

	_, err = svc.RunImporter(ownerCtx(), ImporterSlack, reqs[ImporterSlack])
	require.NoError(t, err)
}
