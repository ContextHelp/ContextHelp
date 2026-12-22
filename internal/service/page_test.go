package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func seedSourceObject(t *testing.T, svc *Service, id, content string) {
	t.Helper()
	ctx := ownerCtx()
	obj := &storage.KnowledgeObject{
		ID:         id,
		Type:       "text",
		RawContent: content,
		Status:     "active",
		CreatedAt:  time.Now(),
		UpdatedAt:  time.Now(),
	}
	require.NoError(t, svc.store.Objects().Create(ctx, obj))
}

func TestPageUpsert_CreatesNewPage(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	seedSourceObject(t, svc, "src-1", "Alice is a key engineer")

	result, err := svc.PageUpsert(ctx, "person.alice", "src-1")
	require.NoError(t, err)
	assert.True(t, result.Created)
	assert.Equal(t, 1, result.Revision)
	assert.NotEmpty(t, result.PageID)

	// Verify page stored.
	page, err := svc.GetEntityPage(ctx, "person.alice")
	require.NoError(t, err)
	require.NotNil(t, page)
	assert.Equal(t, EntityPageType, page.Type)
	assert.Contains(t, page.RawContent, "person.alice")
	assert.Contains(t, page.RawContent, "Alice is a key engineer")

	meta, ok := ExtractPageMeta(page)
	require.True(t, ok)
	assert.Equal(t, "person.alice", meta.EntitySlug)
	assert.Equal(t, []string{"src-1"}, meta.SourceIDs)
	assert.Equal(t, 1, meta.RevisionCount)
}

func TestPageUpsert_IncrementsRevision(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	seedSourceObject(t, svc, "src-a", "First mention of Go")
	seedSourceObject(t, svc, "src-b", "Second mention of Go in prod")

	r1, err := svc.PageUpsert(ctx, "lang.go", "src-a")
	require.NoError(t, err)
	assert.True(t, r1.Created)

	r2, err := svc.PageUpsert(ctx, "lang.go", "src-b")
	require.NoError(t, err)
	assert.False(t, r2.Created)
	assert.Equal(t, 2, r2.Revision)
	assert.Equal(t, r1.PageID, r2.PageID)

	page, err := svc.GetEntityPage(ctx, "lang.go")
	require.NoError(t, err)

	meta, _ := ExtractPageMeta(page)
	assert.Equal(t, 2, meta.RevisionCount)
	assert.Len(t, meta.SourceIDs, 2)
	assert.Len(t, meta.RevisionLog, 2)
	assert.Contains(t, page.RawContent, "First mention")
	assert.Contains(t, page.RawContent, "Second mention")
}

func TestPageUpsert_Idempotent(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	seedSourceObject(t, svc, "src-idem", "Idempotent source")

	r1, err := svc.PageUpsert(ctx, "concept.idem", "src-idem")
	require.NoError(t, err)
	assert.Equal(t, 1, r1.Revision)

	r2, err := svc.PageUpsert(ctx, "concept.idem", "src-idem")
	require.NoError(t, err)
	assert.Equal(t, 1, r2.Revision)
	assert.False(t, r2.Created)
}

func TestListEntityPages(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	seedSourceObject(t, svc, "src-list-1", "content 1")
	seedSourceObject(t, svc, "src-list-2", "content 2")

	_, err := svc.PageUpsert(ctx, "org.acme", "src-list-1")
	require.NoError(t, err)
	_, err = svc.PageUpsert(ctx, "org.globex", "src-list-2")
	require.NoError(t, err)

	pages, err := svc.ListEntityPages(ctx, 50)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(pages), 2)
}

func TestRefreshEntityPage(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	seedSourceObject(t, svc, "src-ref-1", "Original content")

	_, err := svc.PageUpsert(ctx, "project.refresh", "src-ref-1")
	require.NoError(t, err)

	// Modify source content.
	src, _ := svc.store.Objects().Get(ctx, "src-ref-1")
	src.RawContent = "Updated content after edit"
	require.NoError(t, svc.store.Objects().Update(ctx, src))

	page, err := svc.RefreshEntityPage(ctx, "project.refresh")
	require.NoError(t, err)
	assert.Contains(t, page.RawContent, "Updated content after edit")
}

func TestRefreshEntityPage_NotFound(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	_, err := svc.RefreshEntityPage(ctx, "nonexistent.page")
	require.ErrorIs(t, err, storage.ErrNotFound)
}

func TestGetEntityPage_NotFound(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	page, err := svc.GetEntityPage(ctx, "no.such.page")
	require.NoError(t, err)
	assert.Nil(t, page)
}

func TestPageUpsert_SourceNotFound(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()

	_, err := svc.PageUpsert(ctx, "broken.ref", "nonexistent-src")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "get source")
}

// seedEntityPages stores n entity pages with distinct creation times, the
// first of them the oldest, and returns the slug of the oldest.
func seedEntityPages(t *testing.T, svc *Service, n int) string {
	t.Helper()
	ctx := ownerCtx()
	base := time.Now().UTC().Add(-time.Duration(n) * time.Minute).Truncate(time.Second)
	first := ""
	for i := 0; i < n; i++ {
		slug := fmt.Sprintf("ctxt://entity/bulk/e%04d", i)
		if i == 0 {
			first = slug
		}
		ts := base.Add(time.Duration(i) * time.Minute)
		require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
			ID:         fmt.Sprintf("bulk-page-%04d", i),
			Type:       EntityPageType,
			RawContent: "page " + slug,
			Source:     "entity_page:" + slug,
			Status:     "active",
			Metadata: map[string]any{"entity_page": toMap(EntityPageMeta{
				EntitySlug: slug, SourceIDs: []string{}, RevisionCount: 1,
			})},
			CreatedAt: ts,
			UpdatedAt: ts,
		}))
	}
	return first
}

// A page past the first 500 by creation time is found by its slug, so an
// upsert updates it instead of creating a duplicate.
func TestEntityPageLookupBeyondListCap(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	oldest := seedEntityPages(t, svc, 505)
	seedSourceObject(t, svc, "src-cap", "late source")

	page, err := svc.GetEntityPage(ctx, oldest)
	require.NoError(t, err)
	require.NotNil(t, page)
	assert.Equal(t, "bulk-page-0000", page.ID)

	res, err := svc.PageUpsert(ctx, oldest, "src-cap")
	require.NoError(t, err)
	assert.False(t, res.Created)
	assert.Equal(t, "bulk-page-0000", res.PageID)

	refreshed, err := svc.RefreshEntityPage(ctx, oldest)
	require.NoError(t, err)
	assert.Equal(t, "bulk-page-0000", refreshed.ID)
}

// A page stored under its ctxt://entity URI is addressed by the URI, the
// namespace/name path or the dotted mention form.
func TestEntityPageLookupSlugForms(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedSourceObject(t, svc, "src-forms", "about ai")
	res, err := svc.PageUpsert(ctx, "ctxt://entity/concept/ai", "src-forms")
	require.NoError(t, err)

	for _, slug := range []string{"ctxt://entity/concept/ai", "concept/ai", "concept.ai", "@concept.ai"} {
		page, err := svc.GetEntityPage(ctx, slug)
		require.NoError(t, err, slug)
		require.NotNil(t, page, slug)
		assert.Equal(t, res.PageID, page.ID, slug)

		refreshed, err := svc.RefreshEntityPage(ctx, slug)
		require.NoError(t, err, slug)
		assert.Equal(t, res.PageID, refreshed.ID, slug)
	}

	page, err := svc.GetEntityPage(ctx, "concept/other")
	require.NoError(t, err)
	assert.Nil(t, page)
}

// Deleting a source object retracts it from the pages it contributed to:
// the page keeps its other sources, and a page left with none is deleted.
func TestDeleteObjectRetractsFromEntityPages(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	slug := "ctxt://entity/concept/ai"
	solo := "ctxt://entity/concept/solo"

	for _, id := range []string{"src-keep", "src-gone"} {
		seedSourceObject(t, svc, id, "snippet of "+id)
		require.NoError(t, svc.store.Objects().Update(ctx, withMentions(t, svc, id, slug, solo)))
	}
	_, err := svc.PageUpsert(ctx, slug, "src-keep")
	require.NoError(t, err)
	_, err = svc.PageUpsert(ctx, slug, "src-gone")
	require.NoError(t, err)
	_, err = svc.PageUpsert(ctx, solo, "src-gone")
	require.NoError(t, err)

	require.NoError(t, svc.DeleteObject(ctx, "src-gone"))

	page, err := svc.GetEntityPage(ctx, slug)
	require.NoError(t, err)
	require.NotNil(t, page)
	meta, _ := ExtractPageMeta(page)
	assert.Equal(t, []string{"src-keep"}, meta.SourceIDs)
	assert.Contains(t, page.RawContent, "snippet of src-keep")
	assert.NotContains(t, page.RawContent, "snippet of src-gone")

	orphan, err := svc.GetEntityPage(ctx, solo)
	require.NoError(t, err)
	assert.Nil(t, orphan)
}

func withMentions(t *testing.T, svc *Service, id string, slugs ...string) *storage.KnowledgeObject {
	t.Helper()
	obj, err := svc.store.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	obj.Mentions = mentions.ParseSlice(slugs)
	return obj
}

// failingUpdates is a driver whose Objects().Update fails for the listed ids.
type failingUpdates struct {
	storage.StorageDriver
	fail map[string]bool
}

func (d failingUpdates) Objects() storage.ObjectStore {
	return failingUpdateObjects{ObjectStore: d.StorageDriver.Objects(), fail: d.fail}
}

type failingUpdateObjects struct {
	storage.ObjectStore
	fail map[string]bool
}

func (o failingUpdateObjects) Update(ctx context.Context, obj *storage.KnowledgeObject) error {
	if o.fail[obj.ID] {
		return errors.New("update refused")
	}
	return o.ObjectStore.Update(ctx, obj)
}

func seedFedPages(t *testing.T, svc *Service, slugs ...string) {
	t.Helper()
	ctx := ownerCtx()
	for _, id := range []string{"src-keep", "src-gone"} {
		seedSourceObject(t, svc, id, "snippet of "+id)
		require.NoError(t, svc.store.Objects().Update(ctx, withMentions(t, svc, id, slugs...)))
	}
	for _, slug := range slugs {
		for _, id := range []string{"src-keep", "src-gone"} {
			_, err := svc.PageUpsert(ctx, slug, id)
			require.NoError(t, err)
		}
	}
}

// A hold on a page the object fed refuses the delete: nothing is deleted
// and the page keeps its sources.
func TestDeleteObjectRefusedByPageHold(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	slug := "ctxt://entity/concept/held"
	seedFedPages(t, svc, slug)
	page, err := svc.GetEntityPage(ctx, slug)
	require.NoError(t, err)
	_, err = svc.store.Holds().Place(ctx, &storage.ObjectHold{
		ObjectID: page.ID, HoldID: "hold-1", Source: "bos", Reason: "audit", PlacedBy: "bos", PlacedAt: time.Now(),
	})
	require.NoError(t, err)

	err = svc.DeleteObject(ctx, "src-gone")
	require.ErrorIs(t, err, storage.ErrObjectHeld)

	_, err = svc.store.Objects().Get(ctx, "src-gone")
	require.NoError(t, err, "source must survive a refused delete")
	page, err = svc.GetEntityPage(ctx, slug)
	require.NoError(t, err)
	meta, _ := ExtractPageMeta(page)
	assert.Equal(t, []string{"src-keep", "src-gone"}, meta.SourceIDs)
}

// A page that cannot be rewritten does not fail the delete or stop the
// pages after it.
func TestDeleteObjectRetractsPastFailingPage(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	first, second := "ctxt://entity/concept/a", "ctxt://entity/concept/b"
	seedFedPages(t, svc, first, second)
	p1, err := svc.GetEntityPage(ctx, first)
	require.NoError(t, err)
	svc.store = failingUpdates{StorageDriver: svc.store, fail: map[string]bool{p1.ID: true}}

	require.NoError(t, svc.DeleteObject(ctx, "src-gone"))

	_, err = svc.store.Objects().Get(ctx, "src-gone")
	require.ErrorIs(t, err, storage.ErrNotFound)
	p2, err := svc.GetEntityPage(ctx, second)
	require.NoError(t, err)
	meta, _ := ExtractPageMeta(p2)
	assert.Equal(t, []string{"src-keep"}, meta.SourceIDs)
}

// Refreshing and upserting through a short form heads the page with the
// stored slug.
func TestUpsertThroughShortFormKeepsStoredSlug(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	seedSourceObject(t, svc, "src-a", "a")
	seedSourceObject(t, svc, "src-b", "b")
	_, err := svc.PageUpsert(ctx, "ctxt://entity/concept/ai", "src-a")
	require.NoError(t, err)
	_, err = svc.PageUpsert(ctx, "concept.ai", "src-b")
	require.NoError(t, err)
	page, err := svc.GetEntityPage(ctx, "concept.ai")
	require.NoError(t, err)
	assert.Contains(t, page.RawContent, "# Entity: ctxt://entity/concept/ai")
}
