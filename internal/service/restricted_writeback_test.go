package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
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

// RunRestrictedFillStubKeepsOwnerNote: a restricted principal's keyed
// page capture fills the stub page object it names; the job completes,
// the stub takes the body and loses its mark, and the owner's note stays.
func RunRestrictedFillStubKeepsOwnerNote(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	e, drain, _ := rsWorkerEnv(t, newDriver(t))
	const page = "https://example.com/wb-stub"
	stub := &storage.KnowledgeObject{
		ID: "wb-stub", Type: stubPageType, Source: page, SourceKey: page, Status: storage.ObjectStatusActive,
		ContentHash: storageutil.ContentHash("", page), InboxNote: "owner note",
		Metadata: map[string]any{storage.MetadataPageStub: true}, CreatedAt: wbAt, UpdatedAt: wbAt,
	}
	require.NoError(t, e.drv.Objects().Create(ownerCtx(), stub))
	wbGrantWhole(t, e.drv, stubPageType)
	now := time.Now().UTC()
	job := &storage.Job{
		ID: "wb-stub-job", Type: "ingest:text", Payload: "the page body", Pipeline: "text.short",
		UserSourceKey: page, UserPrincipal: wbViewer, UserNote: "viewer note",
		Status: storage.JobPending, MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, e.drv.Jobs().Create(context.Background(), job))
	done := drain(job.ID)
	assert.Equal(t, "wb-stub", done.ResultID)

	row, err := e.drv.Objects().Get(ownerCtx(), "wb-stub")
	require.NoError(t, err)
	assert.Equal(t, "the page body", row.RawContent)
	assert.Nil(t, row.Metadata[storage.MetadataPageStub], "still marked a stub")
	assert.Equal(t, "owner note", row.InboxNote, "owner note replaced")
	assert.Equal(t, 1, row.ReinforcementCount)
}

func TestRestrictedFillStubKeepsOwnerNote(t *testing.T) {
	RunRestrictedFillStubKeepsOwnerNote(t, sqliteDriver)
}
