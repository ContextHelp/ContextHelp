package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/graph"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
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

// edgesOf lists every edge leaving or reaching id as "from type to".
func edgesOf(t *testing.T, driver storage.StorageDriver, id string) []string {
	t.Helper()
	var out []string
	from, err := driver.Edges().ListFrom(ownerCtx(), storage.EdgeEndpointObject, id)
	require.NoError(t, err)
	to, err := driver.Edges().ListTo(ownerCtx(), storage.EdgeEndpointObject, id)
	require.NoError(t, err)
	for _, e := range append(from, to...) {
		out = append(out, e.FromID+" "+e.EdgeType+" "+e.ToID)
	}
	return out
}

// attach_to never names a list. The owner, and a restricted writer that
// sees the list, are both refused as an invalid submission naming the
// list; nothing is enqueued and the list gains no edge. A list hidden
// from the writer is not found, as any hidden target is.
func TestAnalyze_AttachToListRefused(t *testing.T) {
	svc, driver := jpEnv(t)
	seedList(t, driver, "jp-list", "https://example.com/list")
	sharingtest.Grant(t, driver, sharing.Policy{Name: "jp-lists", Data: "type==list"}, jpWriter)
	for name, ctx := range map[string]context.Context{"owner": ownerCtx(), "restricted writer": writerCtx(t, driver)} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: "attached to a list", Type: "text", Pipeline: "regr", AttachTo: "jp-list"})
			require.ErrorIs(t, err, ErrAttachTargetIsList)
			require.ErrorIs(t, err, ErrInvalidSubmission)
			assert.Equal(t, 0, jobCount(t, driver), "a refused attach enqueued a job")
			assert.Empty(t, edgesOf(t, driver, "jp-list"))
		})
	}

	hidden, hdriver := jpEnv(t)
	seedList(t, hdriver, "jp-list", "https://example.com/list")
	_, err := hidden.AnalyzeSubmission(writerCtx(t, hdriver), AnalyzeRequest{Content: "attached to a hidden list", Type: "text", Pipeline: "regr", AttachTo: "jp-list"})
	require.ErrorIs(t, err, ErrAttachTargetNotFound)
	assert.NotErrorIs(t, err, ErrAttachTargetIsList, "a hidden list is told apart from a missing object")
}

// A capture settled without a job (a keyed repeat, a dropped duplicate)
// attached to a list is refused the same way: no edge is written to the
// list, and the stored object is left as it was.
func TestAnalyze_RepeatAttachedToListRefused(t *testing.T) {
	const body = "a body stored before"
	for name, req := range map[string]AnalyzeRequest{
		"keyed repeat": {Content: body, Type: "text", Pipeline: "regr", SourceKey: "doc:rep", SuppliedContent: true, AttachTo: "jp-list"},
		"duplicate":    {Content: body, Type: "text", Pipeline: "regr", AttachTo: "jp-list"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, driver := jpEnv(t)
			seedList(t, driver, "jp-list", "https://example.com/list")
			require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
				ID: "jp-rep", Type: "note", RawContent: body, TextContent: body, SourceKey: "doc:rep",
				Status: storage.ObjectStatusActive, CreatedAt: regrNow, UpdatedAt: regrNow, ReinforcementCount: 1,
				ContentHash: storageutil.ContentHash(body, ""),
			}))
			svc.Cfg.Duplicates.CheckExact, svc.Cfg.Duplicates.Policy = true, "drop"
			_, err := svc.AnalyzeSubmission(ownerCtx(), req)
			require.ErrorIs(t, err, ErrAttachTargetIsList)
			assert.Equal(t, 0, jobCount(t, driver))
			assert.Empty(t, edgesOf(t, driver, "jp-list"))
			assert.Empty(t, edgesOf(t, driver, "jp-rep"))
			assert.Equal(t, 1, regrGet(t, driver, "jp-rep").ReinforcementCount, "a refused repeat reinforced the object")

			// Control: the same capture without attach_to settles on the
			// stored object with no job, so the refusal above is the
			// no-job path's.
			req.AttachTo = ""
			res, err := svc.AnalyzeSubmission(ownerCtx(), req)
			require.NoError(t, err)
			assert.Equal(t, "jp-rep", res.ObjectID)
			assert.Empty(t, res.JobID)
		})
	}
}

// A selection whose URL is a list's source key does not land in the list:
// the list is not a page object, so the capture is linked to nothing and
// no stub shadows it.
func TestAnalyze_PageSourceNamingAListLinksNothing(t *testing.T) {
	svc, driver := jpEnv(t)
	seedList(t, driver, "jp-list", "https://example.com/list")
	key := ListSourceKey("https://example.com/list", "", "")
	res, err := svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{Content: "a selection", Type: "text", Pipeline: "regr", PageSource: key})
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Empty(t, job.UserPartOf)
	assert.Empty(t, job.UserListOf)
	stub, err := driver.Objects().GetBySourceKey(ownerCtx(), key, "")
	require.NoError(t, err)
	assert.Equal(t, "jp-list", stub.ID)
}

// A job attached to a list that reaches the worker anyway (enqueued past
// the service) stores its result and links nothing to the list.
func TestWorker_AttachedToListLinksNothing(t *testing.T) {
	svc, driver := jpEnv(t)
	seedList(t, driver, "jp-list", "https://example.com/list")
	got := jpRun(t, svc, driver, &storage.Job{ID: "j-part-list", Payload: "a part of a list", UserPartOf: "jp-list"}, true)
	require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
	require.NotEmpty(t, got.ResultID)
	assert.Empty(t, edgesOf(t, driver, "jp-list"))
}

// The no-job path's part-of link never lands on a list, whatever reaches
// it: a list whole links nothing, any other whole is part-of, has-part
// back.
func TestLinkPartOf_ServiceSkipsAList(t *testing.T) {
	svc, driver := jpEnv(t)
	seedList(t, driver, "jp-list", "https://example.com/list")
	require.NoError(t, svc.linkPartOf(ownerCtx(), "jp-list", "jp-vis"))
	assert.Empty(t, edgesOf(t, driver, "jp-list"))
	require.NoError(t, svc.linkPartOf(ownerCtx(), "jp-hid", "jp-vis"))
	assert.ElementsMatch(t, []string{"jp-vis part-of jp-hid", "jp-hid has-part jp-vis"}, edgesOf(t, driver, "jp-hid"))
}
