package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	uri "hop.top/cite/scheme"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A restricted principal granted every field of every type it writes,
// with nothing masked: the copy it reads still leaves out what a render
// never carries (classes, content hash, sealing, expiry, session,
// reminder, reinforcement, registry influences).
const wbViewer = "prn_wb_viewer"

var wbAt = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

// wbGrantWhole grants wbViewer every field of typ, nothing masked.
func wbGrantWhole(t *testing.T, drv storage.StorageDriver, typ string) {
	t.Helper()
	sharingtest.EnsurePrincipal(t, drv, wbViewer, storage.PrincipalKindPerson, authn.RoleWriter)
	sharingtest.Grant(t, drv, sharing.Policy{
		Name: "wb-" + typ, Data: "type==" + typ,
		Fields: map[string][]string{typ: {sharing.FieldAll}},
	}, wbViewer)
}

func wbViewerCtx(t *testing.T, drv storage.StorageDriver) context.Context {
	t.Helper()
	v, err := sharing.CompileFor(context.Background(), drv.Sharing(), wbViewer, "", time.Now())
	require.NoError(t, err)
	return sharing.WithViewer(context.Background(), v)
}

// wbOwnerFields sets on o the fields a rendered copy leaves out.
func wbOwnerFields(o *storage.KnowledgeObject) {
	expires := wbAt.Add(30 * 24 * time.Hour)
	remind := wbAt.Add(24 * time.Hour)
	o.Classes = []string{"health"}
	o.ExpiresAt = &expires
	o.ExpiryScope = "the dates"
	o.RemindAt = &remind
	o.SessionID = "ses-wb"
	o.RegistryInfluences = []string{"reg-wb"}
	o.InboxNote = "owner note"
	if o.Metadata == nil {
		o.Metadata = map[string]any{}
	}
	o.Metadata[storageutil.MetadataDataKey] = map[string]any{"owner": "kept"}
	o.Metadata[storage.MetadataSittingID] = "sit-wb"
}

// assertOwnerFieldsKept checks the row still holds what wbOwnerFields set.
func assertOwnerFieldsKept(t *testing.T, drv storage.StorageDriver, id string) *storage.KnowledgeObject {
	t.Helper()
	row, err := drv.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, []string{"health"}, row.Classes, "classes erased")
	require.NotNil(t, row.ExpiresAt, "expiry erased")
	assert.Equal(t, "the dates", row.ExpiryScope)
	require.NotNil(t, row.RemindAt, "reminder erased")
	assert.Equal(t, "ses-wb", row.SessionID, "session erased")
	assert.Equal(t, []string{"reg-wb"}, row.RegistryInfluences, "registry influences erased")
	assert.Equal(t, "owner note", row.InboxNote, "owner note replaced")
	// A restricted principal sees only active objects (storage.ViewerScope):
	// active is the status its owner gave every row it writes back.
	assert.Equal(t, storage.ObjectStatusActive, row.Status, "owner status replaced")
	assert.Equal(t, map[string]any{"owner": "kept"}, row.Metadata[storageutil.MetadataDataKey], "owner data erased")
	assert.Equal(t, "sit-wb", row.Metadata[storage.MetadataSittingID], "owner sitting erased")
	return row
}

// A restricted writer's item capture records a new page on its list;
// the list keeps its classes, expiry and every other field the writer's
// rendered copy leaves out.
func TestRestrictedListPagesKeepRow(t *testing.T) {
	svc, drv := rbService(t, []pipeline.PipelineStep{rbTagger()})
	const url = "https://example.com/wb-list"
	key := ListSourceKey(url, "", wbViewer)
	list := &storage.KnowledgeObject{
		ID: "wb-list", Type: "list", Source: url, SourceKey: key, Status: storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("", key), CreatedAt: wbAt, UpdatedAt: wbAt,
		Metadata: map[string]any{MetadataList: map[string]any{"url": url, "pages": []any{}}},
	}
	wbOwnerFields(list)
	require.NoError(t, drv.Objects().Create(ownerCtx(), list))
	wbGrantWhole(t, drv, "list")

	res, err := svc.captureItemAdmitted(wbViewerCtx(t, drv), AnalyzeRequest{Content: "an item", Type: "text", Pipeline: "regr", Source: url, SuppliedContent: true},
		ItemCapture{List: ItemList{URL: url, Pages: []string{url + "?page=2"}}})
	require.NoError(t, err)
	assert.Equal(t, "wb-list", res.ListID)

	row := assertOwnerFieldsKept(t, drv, "wb-list")
	assert.Equal(t, []string{url + "?page=2"}, listPages(row), "the page is recorded")
	assert.Equal(t, list.ContentHash, row.ContentHash, "content hash erased")
}

// RunRestrictedRepeatKeepsRow: a repeat a restricted caller settles on a
// note it sees whole reinforces the stored row and adds its hint; the
// row keeps every field the caller's copy leaves out.
func RunRestrictedRepeatKeepsRow(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	drv := newDriver(t)
	svc := serviceOn(t, drv)
	o := &storage.KnowledgeObject{
		ID: "wb-note", Type: "note", RawContent: "a body", TextContent: "a body", Status: storage.ObjectStatusActive,
		ContentHash: "sha256:wb-note", ReinforcementCount: 2, CreatedAt: wbAt, UpdatedAt: wbAt,
	}
	wbOwnerFields(o)
	require.NoError(t, drv.Objects().Create(ownerCtx(), o))
	wbGrantWhole(t, drv, "note")
	ctx := wbViewerCtx(t, drv)

	seen, err := svc.Store(ctx).Objects().Get(ctx, "wb-note")
	require.NoError(t, err)
	require.NoError(t, svc.applyRepeat(ctx, AnalyzeRequest{}, seen,
		storageutil.Submission{Note: "viewer note", Hints: []storage.Tag{{Label: "later", Source: "user"}}}, true))

	row := assertOwnerFieldsKept(t, drv, "wb-note")
	assert.Equal(t, "sha256:wb-note", row.ContentHash, "content hash erased")
	assert.Equal(t, 3, row.ReinforcementCount, "reinforced from the row's count")
	assert.Contains(t, labels(row.Tags), "later")
}

func TestRestrictedRepeatKeepsRow(t *testing.T) { RunRestrictedRepeatKeepsRow(t, sqliteDriver) }

// wbStub is a stub page object for page, owned by the instance owner,
// that the restricted writer is granted whole.
func wbStub(t *testing.T, drv storage.StorageDriver, id, page string, owner func(*storage.KnowledgeObject)) *storage.KnowledgeObject {
	t.Helper()
	stub := &storage.KnowledgeObject{
		ID: id, Type: stubPageType, Source: page, SourceKey: page, Status: storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("", page),
		Metadata:    map[string]any{storage.MetadataPageStub: true}, CreatedAt: wbAt, UpdatedAt: wbAt,
	}
	owner(stub)
	require.NoError(t, drv.Objects().Create(ownerCtx(), stub))
	wbGrantWhole(t, drv, stubPageType)
	return stub
}

// wbFillJob is the restricted writer's keyed page capture of page.
func wbFillJob(t *testing.T, drv storage.StorageDriver, id, page string, mark func(*storage.Job)) *storage.Job {
	t.Helper()
	now := time.Now().UTC()
	job := &storage.Job{
		ID: id, Type: "ingest:text", Payload: "the page body", Pipeline: "text.short",
		UserSourceKey: page, UserPrincipal: wbViewer, UserNote: "viewer note",
		UserHints: []string{"viewerhint"}, UserExpiresAt: ptrTime(wbAt.Add(time.Hour)), UserExpiryScope: "viewer scope",
		Status: storage.JobPending, MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
	}
	if mark != nil {
		mark(job)
	}
	require.NoError(t, drv.Jobs().Create(context.Background(), job))
	return job
}

func ptrTime(t time.Time) *time.Time { return &t }

var ownerFriend = uri.URI{Scheme: "ctxt", Namespace: "entity", ID: "team/owner-friend"}

// RunRestrictedFillStubKeepsOwnerFields: a restricted principal's keyed
// page capture fills the stub page object it names; the job completes and
// the stub takes the body and loses its mark. Every field the owner set
// on the stub stays: classes, expiry and its scope, reminder, session,
// registry influences, note, and the owner's tags and mentions, to which
// the writer's hints are added as a restricted repeat adds them. The
// writer's own expiry does not replace the owner's.
func RunRestrictedFillStubKeepsOwnerFields(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e, drain, _ := rsWorkerEnv(t, newDriver(t))
	const page = "https://example.com/wb-stub"
	wbStub(t, e.drv, "wb-stub", page, func(o *storage.KnowledgeObject) {
		wbOwnerFields(o)
		o.Tags = []storage.Tag{{Label: "owner-tag", Source: "user"}}
		o.Mentions = []uri.URI{ownerFriend}
	})
	job := wbFillJob(t, e.drv, "wb-stub-job", page, nil)
	done := drain(job.ID)
	assert.Equal(t, "wb-stub", done.ResultID)

	row := assertOwnerFieldsKept(t, e.drv, "wb-stub")
	assert.Equal(t, "the page body", row.RawContent)
	assert.Nil(t, row.Metadata[storage.MetadataPageStub], "still marked a stub")
	assert.Equal(t, 1, row.ReinforcementCount)
	assert.True(t, row.ExpiresAt.Equal(wbAt.Add(30*24*time.Hour)), "the writer's expiry replaced the owner's")
	assert.Contains(t, labels(row.Tags), "owner-tag", "owner tags erased")
	assert.Contains(t, labels(row.Tags), "viewerhint", "the writer's hint is added")
	assert.Contains(t, row.Mentions, ownerFriend, "owner mentions erased")
}

func TestRestrictedFillStubKeepsOwnerFields(t *testing.T) {
	RunRestrictedFillStubKeepsOwnerFields(t, sqliteDriver)
}

// RunRestrictedFillStubKeepsPipelineClasses: the classes the pipeline
// assigns to a restricted principal's fill of a stub are stored with the
// owner's: a filled body that matches a class rule keeps that class, so
// the policies and ceilings that exclude it still apply. The metadata the
// pipeline derives from the body is stored too, beside the owner's keys;
// a status the pipeline sets does not replace the owner's.
func RunRestrictedFillStubKeepsPipelineClasses(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e, drain, _ := rsWorkerEnv(t, newDriver(t))
	e.svc.Pipes.Upsert("text.short", &pipeline.Pipeline{PipelineName: "text.short", Steps: []pipeline.PipelineStep{
		rbTagger(),
		funcStep{"wordcount", []string{"Metadata"}, func(d *storage.KnowledgeObject) {
			if d.Metadata == nil {
				d.Metadata = map[string]any{}
			}
			d.Metadata["wb_words"] = "three"
			d.Status = storage.ObjectStatusInbox
		}},
		steps.NewContentClasses([]sharing.ClassRule{{Class: "confidential", Tag: "the"}}),
	}})
	const page = "https://example.com/wb-class-stub"
	wbStub(t, e.drv, "wb-class-stub", page, wbOwnerFields)
	job := wbFillJob(t, e.drv, "wb-class-job", page, nil)
	done := drain(job.ID)
	assert.Equal(t, "wb-class-stub", done.ResultID)

	row, err := e.drv.Objects().Get(ownerCtx(), "wb-class-stub")
	require.NoError(t, err)
	assert.Contains(t, row.Classes, "confidential", "the class the filled body matches is dropped")
	assert.Contains(t, row.Classes, "health", "the owner's class is dropped")
	assert.Equal(t, "three", row.Metadata["wb_words"], "the pipeline's metadata is dropped")
	assert.Equal(t, map[string]any{"owner": "kept"}, row.Metadata[storageutil.MetadataDataKey], "owner data erased")
	assert.Nil(t, row.Metadata[storage.MetadataPageStub], "still marked a stub")
	assert.Equal(t, storage.ObjectStatusActive, row.Status, "the pipeline's status replaced the owner's")
}

func TestRestrictedFillStubKeepsPipelineClasses(t *testing.T) {
	RunRestrictedFillStubKeepsPipelineClasses(t, sqliteDriver)
}

// A restricted principal's fill that would change the stub's sealing
// (an encrypted stub filled in clear, or a plain stub filled sealed) is
// refused for good: the owner's choice of sealing is kept, and keeping it
// would need the body sealed or opened under it. The stub is unchanged.
func TestRestrictedFillStubRefusesSealingChange(t *testing.T) {
	for name, tc := range map[string]struct {
		owner func(*storage.KnowledgeObject)
		mark  func(*storage.Job)
	}{
		"encrypted stub, plain fill": {owner: func(o *storage.KnowledgeObject) { o.Encrypted = true }},
		"plain stub, sealed fill":    {owner: func(*storage.KnowledgeObject) {}, mark: func(j *storage.Job) { j.UserEncrypt = true }},
	} {
		t.Run(name, func(t *testing.T) {
			e, _, pool := rsWorkerEnv(t, sqliteDriver(t))
			const page = "https://example.com/wb-sealed-stub"
			before := wbStub(t, e.drv, "wb-sealed-stub", page, tc.owner)
			job := wbFillJob(t, e.drv, "wb-sealed-job", page, tc.mark)
			done := runJobToEnd(t, e.svc, pool, job.ID)

			assert.Equal(t, storage.JobFailed, done.Status)
			assert.Equal(t, 0, done.RetryCount, "the refusal is permanent")
			row, err := e.drv.Objects().Get(ownerCtx(), "wb-sealed-stub")
			require.NoError(t, err)
			assert.Equal(t, before.Encrypted, row.Encrypted, "the stub's sealing changed")
			assert.Empty(t, row.RawContent, "the stub was filled")
			assert.Equal(t, true, row.Metadata[storage.MetadataPageStub])
		})
	}
}

// runJobToEnd runs pool until job id is completed or failed, and returns it.
func runJobToEnd(t *testing.T, svc *Service, pool *jobs.WorkerPool, id string) *storage.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if got, _ := svc.Queue.Get(ctx, id); got != nil && (got.Status == storage.JobCompleted || got.Status == storage.JobFailed) {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	_ = pool.Start(ctx)
	got, err := svc.Queue.Get(context.Background(), id)
	require.NoError(t, err)
	return got
}
