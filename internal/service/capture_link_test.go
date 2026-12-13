package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// writerCtx is a request context of the restricted writer of jpEnv, whose
// grant shows notes only (jp-vis), not contacts (jp-hid).
func writerCtx(t *testing.T, driver storage.StorageDriver) context.Context {
	t.Helper()
	v, err := sharing.CompileFor(context.Background(), driver.Sharing(), jpWriter, "", time.Now())
	require.NoError(t, err)
	return sharing.WithViewer(context.Background(), v)
}

func jobCount(t *testing.T, driver storage.StorageDriver) int {
	t.Helper()
	jobs, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	return len(jobs)
}

// A principal attaches only to an object it may write: one it sees. An
// object hidden from it is refused as not found and nothing is enqueued;
// one it sees is recorded on the job as the object the result is part of.
func TestAnalyze_AttachToIsAuthorized(t *testing.T) {
	svc, driver := jpEnv(t)
	ctx := writerCtx(t, driver)

	_, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: "attached to hidden", Type: "text", Pipeline: "regr", AttachTo: "jp-hid"})
	require.ErrorIs(t, err, ErrAttachTargetNotFound)
	require.ErrorIs(t, err, storage.ErrNotFound)
	assert.Equal(t, 0, jobCount(t, driver), "a refused attach enqueued a job")

	res, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: "attached to visible", Type: "text", Pipeline: "regr", AttachTo: "jp-vis"})
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Equal(t, "jp-vis", job.UserPartOf)
}

// The page object a restricted caller's capture would link to is looked
// up as that caller sees the store: a page object under the URL hidden
// from it is neither linked nor shadowed by a stub, and nothing about it
// reaches the job.
func TestAnalyze_PageSourceHiddenPageObjectNotLinked(t *testing.T) {
	svc, driver := jpEnv(t)
	ctx := writerCtx(t, driver)
	res, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: "a selection", Type: "text", Pipeline: "regr", PageSource: "doc:hid"})
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Empty(t, job.UserPartOf)
	stored, err := driver.Objects().GetBySourceKey(ownerCtx(), "doc:hid", "")
	require.NoError(t, err)
	assert.Equal(t, "jp-hid", stored.ID)
	assert.Nil(t, stored.Metadata[storage.MetadataPageStub])
}

// A page source the caller sees names its page object; one no object
// holds gets a stub page object, marked, which a second capture reuses.
func TestAnalyze_PageSourceLinksOrStubs(t *testing.T) {
	svc, driver := jpEnv(t)
	res, err := svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{Content: "on vis", Type: "text", Pipeline: "regr", PageSource: "doc:vis"})
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Equal(t, "jp-vis", job.UserPartOf)

	req := AnalyzeRequest{Content: "on new", Type: "text", Pipeline: "regr", PageSource: "https://example.com/new",
		SourceTitle: "New page", SittingID: "sit-1"}
	res, err = svc.AnalyzeSubmission(ownerCtx(), req)
	require.NoError(t, err)
	job, err = svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	stub, err := driver.Objects().GetBySourceKey(ownerCtx(), "https://example.com/new", "")
	require.NoError(t, err)
	assert.Equal(t, stub.ID, job.UserPartOf)
	assert.Equal(t, "sit-1", job.UserSittingID)
	assert.Equal(t, true, stub.Metadata[storage.MetadataPageStub])
	assert.Nil(t, stub.Metadata[storage.MetadataSittingID], "a stub is no capture of the sitting")
	assert.Equal(t, "https://example.com/new", stub.Source)
	assert.Equal(t, []string{"New page"}, stub.Summaries)

	req.Content = "on new, again"
	res, err = svc.AnalyzeSubmission(ownerCtx(), req)
	require.NoError(t, err)
	again, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Equal(t, stub.ID, again.UserPartOf)
}

// The worker links the result part-of the job's object only while the
// submitting principal still sees it: access lost since the enqueue
// leaves the result unlinked.
func TestWorker_PartOfRecheckedUnderPrincipal(t *testing.T) {
	for _, c := range []struct {
		parent string
		linked bool
	}{{"jp-vis", true}, {"jp-hid", false}} {
		t.Run(c.parent, func(t *testing.T) {
			svc, driver := jpEnv(t)
			got := jpRun(t, svc, driver, &storage.Job{ID: "j-part-" + c.parent, Payload: "a part of " + c.parent,
				UserPartOf: c.parent, UserSittingID: "sit-9", UserPrincipal: jpWriter}, true)
			require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
			edges, err := driver.Edges().ListFrom(ownerCtx(), storage.EdgeEndpointObject, got.ResultID)
			require.NoError(t, err)
			var parents []string
			for _, e := range edges {
				if e.EdgeType == string(graph.LinkPartOf) {
					parents = append(parents, e.ToID)
				}
			}
			if c.linked {
				assert.Equal(t, []string{c.parent}, parents)
			} else {
				assert.Empty(t, parents)
			}
			obj := regrGet(t, driver, got.ResultID)
			assert.Equal(t, "sit-9", obj.Metadata[storage.MetadataSittingID])
		})
	}
}
