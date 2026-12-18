package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const jpWriter = "prn_jp_writer"

// jpEnv is a store holding a note the writer principal sees (doc:vis) and
// a contact it does not (doc:hid): the writer's grant shows notes only.
func jpEnv(t *testing.T) (*Service, storage.StorageDriver) {
	t.Helper()
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	for _, o := range []struct{ id, key, typ string }{{"jp-vis", "doc:vis", "note"}, {"jp-hid", "doc:hid", "contact"}} {
		obj := &storage.KnowledgeObject{
			ID: o.id, Type: o.typ, RawContent: rbBodyV1, TextContent: rbBodyV1, Pipeline: "regr@v0", SourceKey: o.key,
			Status: storage.ObjectStatusActive, CreatedAt: regrNow, UpdatedAt: regrNow, ReinforcementCount: 1,
			ContentHash: storageutil.DraftContentHash(rbBodyV1, o.id, nil),
		}
		require.NoError(t, driver.Objects().Create(ownerCtx(), obj))
	}
	sharingtest.EnsurePrincipal(t, driver, jpWriter, storage.PrincipalKindPerson, authn.RoleWriter)
	sharingtest.Grant(t, driver, sharing.Policy{Name: "jp-notes", Data: "type==note"}, jpWriter)
	return svc, driver
}

func asSystemCtx(ctx context.Context) context.Context {
	return sharing.WithViewer(ctx, sharing.Unrestricted)
}

// jpRun enqueues job and drains the queue through a worker wired as dpkms
// serve wires it (replace: with the body replacement), until job settles.
func jpRun(t *testing.T, svc *Service, driver storage.StorageDriver, job *storage.Job, replace bool) *storage.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	now := time.Now().UTC()
	job.Status, job.MaxRetries, job.CreatedAt, job.UpdatedAt = storage.JobPending, 3, now, now
	if job.Type == "" {
		job.Type = "ingest:text"
	}
	job.Pipeline = "regr"
	require.NoError(t, svc.Queue.Enqueue(ctx, job))
	return jpDrain(ctx, cancel, t, svc, driver, job.ID, replace)
}

// jpDrain runs the queue through a worker wired as jpRun's until the job
// id settles, and returns it.
func jpDrain(ctx context.Context, cancel context.CancelFunc, t *testing.T, svc *Service, driver storage.StorageDriver, id string, replace bool) *storage.Job {
	t.Helper()
	pool := jobs.NewWorkerPool(svc.Queue, svc.Pipes, driver, 1, nil, config.JobsConfig{
		PollInterval: 20 * time.Millisecond, StaleTimeout: 30 * time.Minute, MaxRetries: 3, MaxHops: 5,
	})
	pool.SetJobScope(svc.JobScope(asSystemCtx))
	if replace {
		pool.SetReplaceBody(svc.ReplaceBodyHook(asSystemCtx))
	}
	go func() {
		for ctx.Err() == nil {
			got, _ := svc.Queue.Get(ctx, id)
			if got != nil && (got.Status == storage.JobCompleted || got.Status == storage.JobFailed) {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	pool.Start(ctx)
	got, err := svc.Queue.Get(context.Background(), id)
	require.NoError(t, err)
	return got
}

// A restricted principal that names the key of an object it cannot see is
// refused: the job fails at once with the reason and nothing is written,
// whether its body would replace the stored one, its same body would only
// update the note, or (no body replacement wired) the pipeline path would
// update the object by key.
func TestKeyedJob_HiddenObjectRefused(t *testing.T) {
	for _, c := range []struct {
		name    string
		body    string
		replace bool
	}{
		{"new body", rbBodyV2, true},
		{"same body, note only", rbBodyV1, true},
		{"pipeline path", rbBodyV2, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			svc, driver := jpEnv(t)
			before := regrGet(t, driver, "jp-hid")
			got := jpRun(t, svc, driver, &storage.Job{ID: "j-" + c.name, Payload: c.body, UserSourceKey: "doc:hid",
				UserNote: "overwritten?", UserPrincipal: jpWriter}, c.replace)
			require.Equal(t, storage.JobFailed, got.Status, "job error: %s", got.Error)
			assert.Contains(t, got.Error, "cannot see")
			assert.Equal(t, 0, got.RetryCount, "a refusal is not retried")
			after := regrGet(t, driver, "jp-hid")
			assert.Equal(t, before.ChangeSeq, after.ChangeSeq, "the hidden object was written")
			assert.Empty(t, after.InboxNote)
		})
	}
}

// The same principal replaces the body of an object it sees.
func TestKeyedJob_VisibleObjectReplaced(t *testing.T) {
	svc, driver := jpEnv(t)
	got := jpRun(t, svc, driver, &storage.Job{ID: "j-vis", Payload: rbBodyV2, UserSourceKey: "doc:vis", UserPrincipal: jpWriter}, true)
	require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
	assert.Equal(t, "jp-vis", got.ResultID)
	assert.Equal(t, rbBodyV2, regrGet(t, driver, "jp-vis").RawContent)
}

// The owner, and a job no principal submitted (a watcher, the daemon),
// reach every object.
func TestKeyedJob_OwnerAndSystemReachEveryObject(t *testing.T) {
	for _, principal := range []string{storage.OwnerPrincipal, ""} {
		t.Run("principal="+principal, func(t *testing.T) {
			svc, driver := jpEnv(t)
			got := jpRun(t, svc, driver, &storage.Job{ID: "j-own", Payload: rbBodyV2, UserSourceKey: "doc:hid", UserPrincipal: principal}, true)
			require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
			assert.Equal(t, rbBodyV2, regrGet(t, driver, "jp-hid").RawContent)
		})
	}
}

// A job of a restricted caller with no principal sees nothing: it can
// update no object by key.
func TestKeyedJob_UnresolvedPrincipalSeesNothing(t *testing.T) {
	svc, driver := jpEnv(t)
	got := jpRun(t, svc, driver, &storage.Job{ID: "j-unres", Payload: rbBodyV2, UserSourceKey: "doc:vis",
		UserPrincipal: storage.JobPrincipalUnresolved}, true)
	require.Equal(t, storage.JobFailed, got.Status)
	assert.Contains(t, got.Error, "cannot see")
	assert.Equal(t, rbBodyV1, regrGet(t, driver, "jp-vis").RawContent)
}

// An analyze submission records the principal it came from: a restricted
// caller's principal (and identity), none for the owner, and the
// unresolved marker for a restricted caller with no principal.
func TestAnalyzeRecordsSubmittingPrincipal(t *testing.T) {
	svc, driver := jpEnv(t)
	writer, err := sharing.CompileFor(context.Background(), driver.Sharing(), jpWriter, "", time.Now())
	require.NoError(t, err)
	for _, c := range []struct {
		name string
		ctx  context.Context
		want string
	}{
		{"restricted principal", sharing.WithViewer(context.Background(), writer), jpWriter},
		{"owner", ownerCtx(), ""},
		{"restricted, no principal", sharing.WithViewer(context.Background(), sharing.Viewer{}), storage.JobPrincipalUnresolved},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, err := svc.AnalyzeSubmission(c.ctx, AnalyzeRequest{Content: "body of " + c.name, Type: "text", Pipeline: "regr", SourceKey: "k:" + c.name})
			require.NoError(t, err)
			job, err := svc.Queue.Get(context.Background(), res.JobID)
			require.NoError(t, err)
			assert.Equal(t, c.want, job.UserPrincipal)
		})
	}
}

// The principal's job with a note on the same body completes on an
// object it sees, and the object keeps the owner's note: the note is
// owner-private and a restricted principal's never replaces it.
func TestKeyedJob_VisibleObjectNoteKeptOwners(t *testing.T) {
	svc, driver := jpEnv(t)
	obj := regrGet(t, driver, "jp-vis")
	obj.InboxNote = "owner note"
	require.NoError(t, driver.Objects().Update(ownerCtx(), obj))
	got := jpRun(t, svc, driver, &storage.Job{ID: "j-note", Payload: rbBodyV1, UserSourceKey: "doc:vis",
		UserNote: "writer note", UserPrincipal: jpWriter}, true)
	require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
	assert.Equal(t, "jp-vis", got.ResultID)
	assert.Equal(t, "owner note", regrGet(t, driver, "jp-vis").InboxNote)
}

// A restricted writer cannot read the hold store, and still does not get
// past a hold on an object it sees.
func TestKeyedJob_RestrictedWriterHeldObjectRefused(t *testing.T) {
	svc, driver := jpEnv(t)
	require.NoError(t, driver.Holds().Place(ownerCtx(), &storage.ObjectHold{
		ObjectID: "jp-vis", HoldID: "h-jp", Source: "bos", Reason: "litigation", PlacedBy: "bos", PlacedAt: time.Now(),
	}))
	got := jpRun(t, svc, driver, &storage.Job{ID: "j-held", Payload: rbBodyV2, UserSourceKey: "doc:vis", UserPrincipal: jpWriter}, true)
	require.Equal(t, storage.JobFailed, got.Status)
	assert.Contains(t, got.Error, storage.ErrObjectHeld.Error())
	assert.Equal(t, 0, got.RetryCount)
	assert.Equal(t, rbBodyV1, regrGet(t, driver, "jp-vis").RawContent)
}

// The body replacement runs under the viewer the worker bound: under the
// writer's, an object it cannot see is not loaded, let alone replaced.
func TestReplaceBodyHook_RunsUnderBoundViewer(t *testing.T) {
	svc, driver := jpEnv(t)
	writer, err := sharing.CompileFor(context.Background(), driver.Sharing(), jpWriter, "", time.Now())
	require.NoError(t, err)
	hook := svc.ReplaceBodyHook(asSystemCtx)
	ctx := sharing.WithViewer(context.Background(), writer)

	_, err = hook(ctx, "jp-hid", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.Error(t, err)
	assert.Equal(t, rbBodyV1, regrGet(t, driver, "jp-hid").RawContent)

	out, err := hook(ctx, "jp-vis", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)
	assert.Equal(t, storageutil.BodyReplaced, out)
}
