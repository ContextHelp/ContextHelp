package service

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/ingest"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/local"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
)

func newEraseTestService(t *testing.T) (*Service, *sqlite.Driver, storage.BlobStore) {
	t.Helper()
	ctx := context.Background()
	bs, err := local.New(t.TempDir())
	require.NoError(t, err)
	drv, err := sqlite.New(":memory:", bs)
	require.NoError(t, err)
	require.NoError(t, drv.Init(ctx))
	t.Cleanup(func() { _ = drv.Close(ctx) })
	return New(drv, nil, nil, nil, "", nil), drv, bs
}

func TestEraseBySourceKey_DerivedAndBlobImmediate(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, bs := newEraseTestService(t)
	now := time.Now().UTC().Truncate(time.Second)

	const (
		srcKey   = "bos://acct/records/42"
		sentinel = "SECRET-PII-SENTINEL-9942"
	)

	blobKey := strings.Repeat("a", 64)
	require.NoError(t, bs.Put(ctx, blobKey, strings.NewReader(sentinel), storage.BlobMeta{ContentType: "text/plain"}))
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-root", Type: "note", RawContent: sentinel, TextContent: sentinel,
		Source: "bos", SourceKey: srcKey, Status: storage.ObjectStatusActive,
		Metadata: map[string]any{"blob_key": blobKey}, BlobKeys: []string{blobKey}, CreatedAt: now, UpdatedAt: now,
	}))
	for _, id := range []string{"obj-derived-1", "obj-derived-2"} {
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "summary", RawContent: "derived " + id, TextContent: "derived " + id,
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}))
	}
	require.NoError(t, drv.Edges().CreateAll(ctx, []*storage.Edge{
		{ID: "e1", FromType: "object", FromID: "obj-derived-1", ToType: "object", ToID: "obj-root", EdgeType: "derives_from", CreatedAt: now},
		{ID: "e2", FromType: "object", FromID: "obj-derived-2", ToType: "object", ToID: "obj-derived-1", EdgeType: "discovered_by", CreatedAt: now},
		{ID: "e3", FromType: "object", FromID: "obj-derived-1", ToType: "object", ToID: "obj-derived-2", EdgeType: "derives_from", CreatedAt: now},
	}))
	require.NoError(t, drv.Aliases().Create(ctx, &storage.Alias{Alias: "alias-root", ObjectID: "obj-root", Scope: "global", CreatedAt: now}))
	require.NoError(t, drv.Jobs().Create(ctx, &storage.Job{
		ID: "job-root-queued", Type: "analyze", Status: "pending", Payload: sentinel,
		UserSourceKey: srcKey, CreatedAt: now, UpdatedAt: now,
	}))

	res, err := svc.EraseBySourceKey(WithAuthority(ctx), EraseBySourceOptions{
		SourceKey: srcKey, Tombstone: true, Source: AuthoritySource, ObligationID: "ob-123", ErasedBy: "bos:compliance",
	})
	require.NoError(t, err)
	require.Len(t, res.DeletedIDs, 3)
	require.True(t, res.TombstoneWritten)

	for _, id := range []string{"obj-root", "obj-derived-1", "obj-derived-2"} {
		_, gerr := drv.Objects().Get(ctx, id)
		require.ErrorIs(t, gerr, storage.ErrNotFound)
	}
	_, _, berr := bs.Get(ctx, blobKey)
	require.ErrorIs(t, berr, storage.ErrBlobNotFound)

	// Tombstone blocks direct Create and quiet-skips ingest.Runner.
	err = drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-resurrect", Type: "note", RawContent: "try again", SourceKey: srcKey,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	})
	require.ErrorIs(t, err, storage.ErrSourceErased)

	runner := ingest.NewRunner(drv.Objects(), ingest.WithTombstones(drv.Tombstones()))
	resIng, err := runner.Run(ctx, staticAdapter{objs: []ingest.Object{{ID: "42", SourceKey: srcKey, Type: "note", Content: "resurrect"}}})
	require.NoError(t, err)
	require.Zero(t, resIng.Errors)
	got, err := drv.Objects().GetBySourceKey(ctx, srcKey, "")
	require.NoError(t, err)
	require.Nil(t, got)

	_, jerr := drv.Jobs().Get(ctx, "job-root-queued")
	require.ErrorIs(t, jerr, storage.ErrNotFound)

	entries, _, err := drv.AuditLog().List(ctx, storage.AuditFilter{EventType: "object.erased"})
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.NotContains(t, entries[0].ObjectID, sentinel)
}

func TestEraseBySourceKey_ScrubsPagesAndTopicIndex(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, _ := newEraseTestService(t)
	now := time.Now().UTC().Truncate(time.Second)

	const (
		srcKey   = "https://example.com/records/99"
		sentinel = "SECRET-PAGE-SENTINEL-7788"
	)
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-root", Type: "note", RawContent: sentinel, TextContent: sentinel,
		Source: "manual", SourceKey: srcKey, Status: storage.ObjectStatusActive,
		Metadata:  map[string]any{"enrichment.structured_metadata": map[string]any{"topics": []string{"finance"}}},
		Summaries: []string{"summary of " + sentinel},
		CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-survivor", Type: "note", RawContent: "keep me safe", TextContent: "keep me safe",
		Source: "manual", Status: storage.ObjectStatusActive,
		Metadata:  map[string]any{"enrichment.structured_metadata": map[string]any{"topics": []string{"finance"}}},
		Summaries: []string{"surviving summary"},
		CreatedAt: now, UpdatedAt: now,
	}))
	_, err := svc.PageUpsert(ctx, "shared-entity", "obj-survivor")
	require.NoError(t, err)
	_, err = svc.PageUpsert(ctx, "shared-entity", "obj-root")
	require.NoError(t, err)
	_, err = svc.PageUpsert(ctx, "exclusive-entity", "obj-root")
	require.NoError(t, err)
	_, err = svc.BuildTopicIndex(ctx)
	require.NoError(t, err)

	res, err := svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: srcKey, Tombstone: true})
	require.NoError(t, err)
	require.Equal(t, 1, res.ScrubbedPages)
	require.Equal(t, 1, res.DeletedPages)
	require.True(t, res.ScrubbedTopicIndex)

	sharedPage, err := svc.GetEntityPage(ctx, "shared-entity")
	require.NoError(t, err)
	require.NotNil(t, sharedPage)
	require.NotContains(t, sharedPage.RawContent, sentinel)
	meta, _ := ExtractPageMeta(sharedPage)
	for _, rev := range meta.RevisionLog {
		require.NotEqual(t, "obj-root", rev.SourceID)
		require.NotContains(t, rev.Delta, sentinel)
	}

	excl, err := svc.GetEntityPage(ctx, "exclusive-entity")
	require.NoError(t, err)
	require.Nil(t, excl)

	idx, err := svc.GetTopicIndex(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"obj-survivor"}, idx.ObjectIDs)
}

func TestEraseBySourceKey_HoldRefusesAllOrNothing(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, _ := newEraseTestService(t)
	now := time.Now().UTC().Truncate(time.Second)

	const srcKey = "https://example.com/records/held-1"
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-h-root", Type: "note", RawContent: "root", SourceKey: srcKey,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-h-derived", Type: "summary", RawContent: "derived",
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, drv.Edges().Create(ctx, &storage.Edge{
		ID: "eh1", FromType: "object", FromID: "obj-h-derived", ToType: "object", ToID: "obj-h-root", EdgeType: "derives_from", CreatedAt: now,
	}))

	_, err := drv.Holds().Place(ctx, &storage.ObjectHold{
		ObjectID: "obj-h-derived", HoldID: "hold-legal-1", Source: "bos", Reason: "litigation", PlacedBy: "bos", PlacedAt: now,
	})
	require.NoError(t, err)
	_, err = svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: srcKey, Tombstone: true})
	require.ErrorIs(t, err, storage.ErrObjectHeld)
	_, err = drv.Objects().Get(ctx, "obj-h-root")
	require.NoError(t, err)
	_, err = drv.Objects().Get(ctx, "obj-h-derived")
	require.NoError(t, err)
	exists, _ := drv.Tombstones().Exists(ctx, srcKey)
	require.False(t, exists)

	_, err = drv.Holds().Release(ctx, "obj-h-derived", "bos", "hold-legal-1", "bos", "released", now)
	require.NoError(t, err)
	_, err = svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: srcKey, Tombstone: true})
	require.NoError(t, err)

	// Direct blob.DeleteObject refuses held object without deleting edges.
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-h-direct", Type: "note", RawContent: "direct",
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))
	require.NoError(t, drv.Edges().Create(ctx, &storage.Edge{
		ID: "eh2", FromType: "object", FromID: "obj-h-direct", ToType: "entity", ToID: "ent-1", EdgeType: "mentions", CreatedAt: now,
	}))
	_, err = drv.Holds().Place(ctx, &storage.ObjectHold{
		ObjectID: "obj-h-direct", HoldID: "hold-direct", Source: "operator", Reason: "audit", PlacedBy: "op", PlacedAt: now,
	})
	require.NoError(t, err)
	_, err = blob.DeleteObject(ctx, drv, "obj-h-direct")
	require.ErrorIs(t, err, storage.ErrObjectHeld)
	edgesAfter, err := drv.Edges().ListFrom(ctx, "object", "obj-h-direct")
	require.NoError(t, err)
	require.Len(t, edgesAfter, 1)
}

type staticAdapter struct{ objs []ingest.Object }

func (staticAdapter) Name() string                                     { return "test" }
func (a staticAdapter) Fetch(context.Context) ([]ingest.Object, error) { return a.objs, nil }

// TestEraseBySourceKey_LeavesNoNames: a name only the erased object held
// goes with it, one another object holds stays, and the source cannot
// put its text back through the job queue.
func TestEraseBySourceKey_LeavesNoNames(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, _ := newEraseTestService(t)
	svc.Cfg.FanOut = config.FanOutConfig{Entities: true, AuditLog: true}
	now := time.Now().UTC().Truncate(time.Second)
	const srcKey = "https://example.com/private/1"
	mention := func(slug string) uri.URI {
		u, err := uri.Parse("ctxt://entity/" + slug)
		require.NoError(t, err)
		return *u
	}
	for id, slugs := range map[string][]string{
		"obj-secret": {"person/only-here", "person/shared-name"},
		"obj-other":  {"person/shared-name"},
	} {
		o := &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: id, TextContent: id, Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}
		if id == "obj-secret" {
			o.SourceKey = srcKey
		}
		for _, s := range slugs {
			o.Mentions = append(o.Mentions, mention(s))
		}
		require.NoError(t, drv.Objects().Create(ctx, o))
		_, err := svc.FanOut(ctx, id)
		require.NoError(t, err)
	}
	require.NoError(t, drv.Outbox().Append(ctx, &storage.OutboxEvent{
		Topic: "ctxt.runtime.object.created", Source: "test", OccurredAt: now, ObjectID: "obj-secret",
		Payload: map[string]any{"object_id": "obj-secret", "tags": []string{"only-here"}},
	}))
	// A name an earlier version of the text held: its edge is gone already.
	_, _, err := storage.EnsureMentionEntity(ctx, drv.Entities(), mention("person/earlier-version"), now)
	require.NoError(t, err)
	_, err = drv.Entities().Get(ctx, "person/only-here")
	require.NoError(t, err, "the name is there before the erasure")

	res, err := svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: srcKey, Tombstone: true})
	require.NoError(t, err)
	require.Equal(t, 2, res.DeletedEntities)
	for _, slug := range []string{"person/only-here", "person/earlier-version"} {
		_, err = drv.Entities().Get(ctx, slug)
		require.ErrorIs(t, err, storage.ErrNotFound, slug)
	}
	_, err = drv.Entities().Get(ctx, "person/shared-name")
	require.NoError(t, err, "another object still mentions it")

	rows, err := drv.Outbox().Since(ctx, 0, 0)
	require.NoError(t, err)
	require.NotEmpty(t, rows)
	for _, r := range rows {
		require.NotContains(t, string(r.Payload), "only-here")
	}
	entries, _, err := drv.AuditLog().List(ctx, storage.AuditFilter{})
	require.NoError(t, err)
	require.NotEmpty(t, entries)
	for _, e := range entries {
		require.NotContains(t, fmt.Sprint(e.Payload), "only-here", e.EventType)
	}
}

// TestEraseBySourceKey_RunAgainFinishes: an erasure cut short after the
// objects went is finished by erasing the key again.
func TestEraseBySourceKey_RunAgainFinishes(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, _ := newEraseTestService(t)
	u, err := uri.Parse("ctxt://entity/person/left-behind")
	require.NoError(t, err)
	_, _, err = storage.EnsureMentionEntity(ctx, drv.Entities(), *u, time.Now())
	require.NoError(t, err)

	res, err := svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: "https://example.com/cut-short", Tombstone: true})
	require.NoError(t, err)
	require.Empty(t, res.DeletedIDs)
	require.Equal(t, 1, res.DeletedEntities)
	require.True(t, res.TombstoneWritten)
}

// TestEraseBySourceKey_CutShortAmidDeletions: when a deletion fails part
// way, the pages and the topic index hold nothing of the objects already
// gone, which no second run could find, and the second run finishes.
func TestEraseBySourceKey_CutShortAmidDeletions(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, _ := newEraseTestService(t)
	now := time.Now().UTC().Truncate(time.Second)
	const (
		srcKey   = "https://example.com/records/cut"
		sentinel = "SECRET-CUT-SENTINEL-5521"
	)
	for id, text := range map[string]string{"obj-root": "root", "obj-derived": sentinel, "obj-survivor": "keep me"} {
		o := &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: text, TextContent: text, Summaries: []string{"summary of " + text}, Status: storage.ObjectStatusActive,
			Metadata:  map[string]any{"enrichment.structured_metadata": map[string]any{"topics": []string{"finance"}}},
			CreatedAt: now, UpdatedAt: now,
		}
		if id == "obj-root" {
			o.SourceKey = srcKey
		}
		require.NoError(t, drv.Objects().Create(ctx, o))
	}
	require.NoError(t, drv.Edges().Create(ctx, &storage.Edge{
		ID: "cut-1", FromType: "object", FromID: "obj-derived", ToType: "object", ToID: "obj-root", EdgeType: "derives_from", CreatedAt: now,
	}))
	for _, id := range []string{"obj-survivor", "obj-derived"} {
		_, err := svc.PageUpsert(ctx, "shared-entity", id)
		require.NoError(t, err)
	}
	_, err := svc.BuildTopicIndex(ctx)
	require.NoError(t, err)
	page, err := svc.GetEntityPage(ctx, "shared-entity")
	require.NoError(t, err)
	require.Contains(t, page.RawContent, sentinel, "the page holds the text before the erasure")

	_, err = drv.DB().ExecContext(ctx, `CREATE TRIGGER cut_short BEFORE DELETE ON objects WHEN OLD.id = 'obj-root'
		BEGIN SELECT RAISE(ABORT, 'cut short'); END`)
	require.NoError(t, err)
	opts := EraseBySourceOptions{SourceKey: srcKey, Tombstone: true}
	_, err = svc.EraseBySourceKey(ctx, opts)
	require.ErrorContains(t, err, "cut short")
	_, err = drv.Objects().Get(ctx, "obj-derived")
	require.ErrorIs(t, err, storage.ErrNotFound, "the derived object went first")

	page, err = svc.GetEntityPage(ctx, "shared-entity")
	require.NoError(t, err)
	require.NotContains(t, page.RawContent, sentinel)
	idx, err := svc.GetTopicIndex(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"obj-survivor"}, idx.ObjectIDs)

	_, err = drv.DB().ExecContext(ctx, `DROP TRIGGER cut_short`)
	require.NoError(t, err)
	res, err := svc.EraseBySourceKey(ctx, opts)
	require.NoError(t, err)
	require.Equal(t, []string{"obj-root"}, res.DeletedIDs)
	require.True(t, res.TombstoneWritten)
}

// TestEraseBySourceKey_RedactsEventsAppendedMeanwhile: an event about the
// object appended after the first redaction is reduced too.
func TestEraseBySourceKey_RedactsEventsAppendedMeanwhile(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, _ := newEraseTestService(t)
	now := time.Now().UTC().Truncate(time.Second)
	const srcKey = "https://example.com/records/late-event"
	require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj-late", Type: "note", RawContent: "x", SourceKey: srcKey, Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))
	_, err := drv.DB().ExecContext(ctx, `CREATE TRIGGER late_event BEFORE DELETE ON objects
		BEGIN INSERT INTO event_outbox (id, instance_id, topic, source, occurred_at, object_id, payload)
			VALUES ('late-1', 'test', 'ctxt.runtime.object.updated', 'test', '`+now.Format(time.RFC3339Nano)+`', OLD.id, '{"tags":["late-name"]}'); END`)
	require.NoError(t, err)

	_, err = svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: srcKey})
	require.NoError(t, err)
	var total, named int
	require.NoError(t, drv.DB().QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(payload LIKE '%late-name%'), 0) FROM event_outbox WHERE topic = 'ctxt.runtime.object.updated'`).Scan(&total, &named))
	require.Equal(t, 1, total)
	require.Zero(t, named)
}

// sweepAsEdgesLand deletes an entity as the first edge naming it is
// stored: what an erasure's sweep does that ran just before the edge.
const sweepAsEdgesLand = `CREATE TRIGGER sweep_as_edges_land AFTER INSERT ON edges WHEN NEW.to_type = 'entity'
	BEGIN DELETE FROM entities WHERE slug = REPLACE(NEW.to_id, 'ctxt://entity/', ''); END`

// TestMentionWritersKeepEntitiesThroughASweep: each writer of mention
// edges leaves the entity a sweep deleted before its edge was stored.
func TestMentionWritersKeepEntitiesThroughASweep(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	now := time.Now().UTC().Truncate(time.Second)
	const slug = "person/in-flight"
	u, err := uri.Parse("ctxt://entity/" + slug)
	require.NoError(t, err)
	obj := func() *storage.KnowledgeObject {
		return &storage.KnowledgeObject{
			ID: "obj-in-flight", Type: "note", RawContent: "x", TextContent: "x", Mentions: []uri.URI{*u},
			Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}
	}
	for name, write := range map[string]func(*testing.T, *Service, *sqlite.Driver){
		"fan-out": func(t *testing.T, svc *Service, drv *sqlite.Driver) {
			svc.Cfg.FanOut = config.FanOutConfig{Entities: true}
			require.NoError(t, drv.Objects().Create(ctx, obj()))
			_, err := svc.FanOut(ctx, "obj-in-flight")
			require.NoError(t, err)
		},
		"user mentions": func(t *testing.T, svc *Service, drv *sqlite.Driver) {
			require.NoError(t, drv.Objects().Create(ctx, obj()))
			require.NoError(t, svc.PersistMentionEdges(ctx, obj()))
		},
		"pipeline step": func(t *testing.T, _ *Service, drv *sqlite.Driver) {
			_, err := steps.NewEntityResolverWithStores(drv.Entities(), drv.Edges()).Run(ctx, obj())
			require.NoError(t, err)
		},
		"federation accept": func(t *testing.T, svc *Service, _ *sqlite.Driver) {
			o := obj()
			var edges []storage.Edge
			for _, e := range storage.MentionEdges(o, o.Mentions, false, now) {
				edges = append(edges, *e)
			}
			_, err := svc.FederationAccept(ctx, []storage.KnowledgeObject{*o}, edges, []storage.Entity{{
				Slug: slug, Title: storage.MentionTitle(slug), Namespace: "person", CreatedAt: now, UpdatedAt: now,
			}})
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, drv, _ := newEraseTestService(t)
			_, err := drv.DB().ExecContext(ctx, sweepAsEdgesLand)
			require.NoError(t, err)
			write(t, svc, drv)
			edges, err := drv.Edges().ListTo(ctx, "entity", "ctxt://entity/"+slug)
			require.NoError(t, err)
			require.NotEmpty(t, edges)
			_, err = drv.Entities().Get(ctx, slug)
			require.NoError(t, err, "an edge names it")
		})
	}
}

// TestSweepExpired_SweepsPlaceholders: the names only expired objects
// held go with them.
func TestSweepExpired_SweepsPlaceholders(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, _ := newEraseTestService(t)
	now := time.Now().UTC().Truncate(time.Second)
	past := now.Add(-time.Hour)
	for _, n := range []string{"one", "two"} {
		u, err := uri.Parse("ctxt://entity/person/expired-" + n)
		require.NoError(t, err)
		o := &storage.KnowledgeObject{
			ID: "obj-" + n, Type: "note", RawContent: n, Mentions: []uri.URI{*u},
			Status: storage.ObjectStatusActive, ExpiresAt: &past, CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, drv.Objects().Create(ctx, o))
		require.NoError(t, svc.PersistMentionEdges(ctx, o))
	}
	res, err := svc.SweepExpired(ctx, now, 10)
	require.NoError(t, err)
	require.Len(t, res.DeletedIDs, 2)
	left, err := drv.Entities().List(ctx, storage.EntityFilter{})
	require.NoError(t, err)
	require.Empty(t, left)
}

// TestErase_ScrubsWhatIsRebuiltMeanwhile: an entity page and a topic
// index written from the object after the first scrub, before it is
// deleted, hold nothing of it afterwards.
func TestErase_ScrubsWhatIsRebuiltMeanwhile(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	const (
		srcKey   = "https://example.com/records/rebuilt"
		sentinel = "SECRET-REBUILT-SENTINEL-3307"
	)
	for name, erase := range map[string]func(*Service) (*EraseResult, error){
		"by source key": func(s *Service) (*EraseResult, error) {
			return s.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: srcKey})
		},
		"by id": func(s *Service) (*EraseResult, error) { return s.EraseObject(ctx, "obj-erased", "test") },
	} {
		t.Run(name, func(t *testing.T) {
			svc, drv, _ := newEraseTestService(t)
			now := time.Now().UTC().Truncate(time.Second)
			for id, text := range map[string]string{"obj-erased": sentinel, "obj-survivor": "keep me"} {
				o := &storage.KnowledgeObject{
					ID: id, Type: "note", RawContent: text, TextContent: text, Summaries: []string{"summary of " + text}, Status: storage.ObjectStatusActive,
					Metadata:  map[string]any{"enrichment.structured_metadata": map[string]any{"topics": []string{"finance"}}},
					CreatedAt: now, UpdatedAt: now,
				}
				if id == "obj-erased" {
					o.SourceKey = srcKey
				}
				require.NoError(t, drv.Objects().Create(ctx, o))
				_, err := svc.PageUpsert(ctx, "shared-entity", id)
				require.NoError(t, err)
			}
			_, err := svc.BuildTopicIndex(ctx)
			require.NoError(t, err)
			// The rows as a rebuild that read the object writes them.
			_, err = drv.DB().ExecContext(ctx, `CREATE TABLE rebuilt AS
				SELECT id, raw_content, text_content, metadata FROM objects WHERE id NOT IN ('obj-erased', 'obj-survivor')`)
			require.NoError(t, err)
			_, err = drv.DB().ExecContext(ctx, `CREATE TRIGGER rebuild_meanwhile BEFORE DELETE ON objects WHEN OLD.id = 'obj-erased'
				BEGIN UPDATE objects SET (raw_content, text_content, metadata) =
					(SELECT raw_content, text_content, metadata FROM rebuilt WHERE rebuilt.id = objects.id)
					WHERE id IN (SELECT id FROM rebuilt); END`)
			require.NoError(t, err)

			_, err = erase(svc)
			require.NoError(t, err)
			page, err := svc.GetEntityPage(ctx, "shared-entity")
			require.NoError(t, err)
			require.NotContains(t, page.RawContent, sentinel)
			require.NotContains(t, fmt.Sprint(page.Metadata), "obj-erased")
			idx, err := svc.GetTopicIndex(ctx)
			require.NoError(t, err)
			require.Equal(t, []string{"obj-survivor"}, idx.ObjectIDs)
		})
	}
}

// TestFederationAccept_StoresNoNameOfAnErasedSource: of a batch with an
// erased source's object, only the names another object holds are kept.
func TestFederationAccept_StoresNoNameOfAnErasedSource(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	svc, drv, _ := newEraseTestService(t)
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, drv.Tombstones().Put(ctx, &storage.ErasureTombstone{SourceKey: "src-erased", Source: "test"}))
	var objects []storage.KnowledgeObject
	var edges []storage.Edge
	var entities []storage.Entity
	for _, n := range []string{"kept", "erased"} {
		u, err := uri.Parse("ctxt://entity/person/" + n)
		require.NoError(t, err)
		o := storage.KnowledgeObject{ID: "obj-" + n, Type: "note", RawContent: n, SourceKey: "src-" + n, Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now}
		objects = append(objects, o)
		edges = append(edges, *storage.MentionEdges(&o, []uri.URI{*u}, false, now)[0])
		entities = append(entities, storage.Entity{Slug: "person/" + n, Title: n, Namespace: "person", CreatedAt: now, UpdatedAt: now})
	}
	_, err := svc.FederationAccept(ctx, objects, edges, entities)
	require.ErrorIs(t, err, storage.ErrSourceErased)
	_, err = drv.Entities().Get(ctx, "person/kept")
	require.NoError(t, err)
	_, err = drv.Entities().Get(ctx, "person/erased")
	require.ErrorIs(t, err, storage.ErrNotFound)
}

// TestErase_PageHeldMeanwhile: a page put on hold while the objects are
// deleted is left and named, never reported as a hold that stopped the
// erasure, and the rest of the erasure is finished.
func TestErase_PageHeldMeanwhile(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	const srcKey = "https://example.com/records/held-late"
	setup := func(t *testing.T, expires *time.Time) (*Service, *sqlite.Driver, string) {
		svc, drv, _ := newEraseTestService(t)
		now := time.Now().UTC().Truncate(time.Second)
		u, err := uri.Parse("ctxt://entity/person/late-orphan")
		require.NoError(t, err)
		o := &storage.KnowledgeObject{
			ID: "obj-erased", Type: "note", RawContent: "secret", TextContent: "secret", SourceKey: srcKey, Mentions: []uri.URI{*u},
			Status: storage.ObjectStatusActive, ExpiresAt: expires, CreatedAt: now, UpdatedAt: now,
		}
		require.NoError(t, drv.Objects().Create(ctx, o))
		require.NoError(t, svc.PersistMentionEdges(ctx, o))
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: "obj-survivor", Type: "note", RawContent: "keep", TextContent: "keep", Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
		}))
		for _, id := range []string{"obj-survivor", "obj-erased"} {
			_, err := svc.PageUpsert(ctx, "shared-entity", id)
			require.NoError(t, err)
		}
		page, err := svc.GetEntityPage(ctx, "shared-entity")
		require.NoError(t, err)
		for _, q := range []string{
			`CREATE TABLE rebuilt AS SELECT id, raw_content, text_content, metadata FROM objects WHERE id = '` + page.ID + `'`,
			`CREATE TRIGGER held_meanwhile BEFORE DELETE ON objects WHEN OLD.id = 'obj-erased' BEGIN
				UPDATE objects SET (raw_content, text_content, metadata) = (SELECT raw_content, text_content, metadata FROM rebuilt) WHERE id = '` + page.ID + `';
				INSERT INTO object_holds (id, object_id, hold_id, source, reason, placed_by, placed_at)
					VALUES ('hold-row', '` + page.ID + `', 'late', 'test', 'audit', 'test', ` + strconv.FormatInt(now.Unix(), 10) + `); END`,
		} {
			_, err = drv.DB().ExecContext(ctx, q)
			require.NoError(t, err)
		}
		return svc, drv, page.ID
	}
	orphanGone := func(t *testing.T, drv *sqlite.Driver) {
		_, err := drv.Entities().Get(ctx, "person/late-orphan")
		require.ErrorIs(t, err, storage.ErrNotFound)
	}
	t.Run("by source key", func(t *testing.T) {
		svc, drv, page := setup(t, nil)
		res, err := svc.EraseBySourceKey(ctx, EraseBySourceOptions{SourceKey: srcKey, Tombstone: true})
		require.ErrorIs(t, err, ErrErasureIncomplete)
		require.NotErrorIs(t, err, storage.ErrObjectHeld)
		require.ErrorContains(t, err, page)
		require.Equal(t, []string{"obj-erased"}, res.DeletedIDs)
		erased, err := drv.Tombstones().Exists(ctx, srcKey)
		require.NoError(t, err)
		require.True(t, erased)
		entries, _, err := drv.AuditLog().List(ctx, storage.AuditFilter{EventType: "object.erased"})
		require.NoError(t, err)
		require.Len(t, entries, 1)
		require.Equal(t, true, entries[0].Payload["incomplete"])
		orphanGone(t, drv)

		// The hold stops a second run with its own answer; released, the
		// second run finds the page and finishes.
		opts := EraseBySourceOptions{SourceKey: srcKey, Tombstone: true}
		_, err = svc.EraseBySourceKey(ctx, opts)
		require.ErrorIs(t, err, storage.ErrObjectHeld)
		_, err = drv.DB().ExecContext(ctx, `DELETE FROM object_holds`)
		require.NoError(t, err)
		res, err = svc.EraseBySourceKey(ctx, opts)
		require.NoError(t, err)
		require.True(t, res.Resumed)
		require.Equal(t, 1, res.ScrubbedPages)
		left, err := svc.GetEntityPage(ctx, "shared-entity")
		require.NoError(t, err)
		require.NotContains(t, left.RawContent, "secret")
		require.NotContains(t, fmt.Sprint(left.Metadata), "obj-erased")
	})
	t.Run("by expiry", func(t *testing.T) {
		past := time.Now().Add(-time.Hour)
		svc, drv, _ := setup(t, &past)
		res, err := svc.SweepExpired(ctx, time.Now(), 10)
		require.NoError(t, err)
		require.Equal(t, 1, res.Errors)
		require.Zero(t, res.SkippedHeld)
		require.Equal(t, []string{"obj-erased"}, res.DeletedIDs)
		orphanGone(t, drv)
	})
}

// TestErase_LaterStepsFailing: a failed name sweep does not lose the
// tombstone or the record, a second run finishes, and the expiry sweep
// tries again with nothing newly expired.
func TestErase_LaterStepsFailing(t *testing.T) {
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	const srcKey = "https://example.com/records/sweep-fails"
	past := time.Now().Add(-time.Hour)
	setup := func(t *testing.T, expires *time.Time) (*Service, *sqlite.Driver) {
		svc, drv, _ := newEraseTestService(t)
		now := time.Now().UTC().Truncate(time.Second)
		u, err := uri.Parse("ctxt://entity/person/stuck")
		require.NoError(t, err)
		o := &storage.KnowledgeObject{ID: "obj-erased", Type: "note", RawContent: "x", SourceKey: srcKey, Mentions: []uri.URI{*u},
			Status: storage.ObjectStatusActive, ExpiresAt: expires, CreatedAt: now, UpdatedAt: now}
		require.NoError(t, drv.Objects().Create(ctx, o))
		require.NoError(t, svc.PersistMentionEdges(ctx, o))
		_, err = drv.DB().ExecContext(ctx, `CREATE TRIGGER stuck BEFORE DELETE ON entities BEGIN SELECT RAISE(ABORT, 'stuck'); END`)
		require.NoError(t, err)
		return svc, drv
	}
	unstick := func(t *testing.T, drv *sqlite.Driver) {
		_, err := drv.DB().ExecContext(ctx, `DROP TRIGGER stuck`)
		require.NoError(t, err)
	}
	gone := func(t *testing.T, drv *sqlite.Driver) {
		_, err := drv.Entities().Get(ctx, "person/stuck")
		require.ErrorIs(t, err, storage.ErrNotFound)
	}
	t.Run("by source key", func(t *testing.T) {
		svc, drv := setup(t, nil)
		opts := EraseBySourceOptions{SourceKey: srcKey, Tombstone: true}
		res, err := svc.EraseBySourceKey(ctx, opts)
		require.ErrorIs(t, err, ErrErasureIncomplete)
		require.True(t, res.TombstoneWritten)
		entries, _, err := drv.AuditLog().List(ctx, storage.AuditFilter{EventType: "object.erased"})
		require.NoError(t, err)
		require.Len(t, entries, 1)
		unstick(t, drv)
		_, err = svc.EraseBySourceKey(ctx, opts)
		require.NoError(t, err)
		gone(t, drv)
	})
	t.Run("by expiry", func(t *testing.T) {
		svc, drv := setup(t, &past)
		res, err := svc.SweepExpired(ctx, time.Now(), 10)
		require.NoError(t, err)
		require.Equal(t, 1, res.Errors)
		unstick(t, drv)
		res, err = svc.SweepExpired(ctx, time.Now(), 10)
		require.NoError(t, err)
		require.Zero(t, res.Checked)
		gone(t, drv)
	})
}

// TestErase_SetNoteStepFailingAfterTheDeletions: a set note that cannot
// be deleted once the objects are gone does not stop the rest, and is
// never reported as an erasure that did nothing.
func TestErase_SetNoteStepFailingAfterTheDeletions(t *testing.T) {
	const page = "https://example.com/records/late-note"
	for name, erase := range map[string]func(*Service) (*EraseResult, error){
		"by source key": func(s *Service) (*EraseResult, error) {
			return s.EraseBySourceKey(ownerCtx(), EraseBySourceOptions{SourceKey: page + storage.SelectionKeyMark + "obj-erased", Tombstone: true})
		},
		"by id": func(s *Service) (*EraseResult, error) { return s.EraseObject(ownerCtx(), "obj-erased", "test") },
	} {
		t.Run(name, func(t *testing.T) {
			ctx := ownerCtx()
			// The note's lock takes a connection of its own: a file, not :memory:.
			bs, err := local.New(t.TempDir())
			require.NoError(t, err)
			drv, err := sqlite.New(filepath.Join(t.TempDir(), "notes.db"), bs)
			require.NoError(t, err)
			require.NoError(t, drv.Init(ctx))
			t.Cleanup(func() { _ = drv.Close(ctx) })
			svc := New(drv, nil, nil, nil, "", nil)
			u, err := uri.Parse("ctxt://entity/person/after-note")
			require.NoError(t, err)
			o := noteHighlight(t, nil, page, "obj-erased", time.Now().UTC().Truncate(time.Second))
			o.Mentions = []uri.URI{*u}
			require.NoError(t, drv.Objects().Create(ctx, &o))
			require.NoError(t, svc.PersistMentionEdges(ctx, &o))
			_, err = svc.SetPageNote(ctx, page, "a note", 0)
			require.NoError(t, err)
			for _, q := range []string{
				`CREATE TABLE late_notes AS SELECT * FROM page_notes`,
				`CREATE TRIGGER late_note AFTER DELETE ON objects BEGIN INSERT OR REPLACE INTO page_notes SELECT * FROM late_notes; END`,
				`CREATE TRIGGER note_stuck BEFORE DELETE ON page_notes WHEN NOT EXISTS (SELECT 1 FROM objects WHERE id = 'obj-erased')
					BEGIN SELECT RAISE(ABORT, 'note stuck'); END`,
			} {
				_, err = drv.DB().ExecContext(ctx, q)
				require.NoError(t, err)
			}

			res, err := erase(svc)
			require.ErrorIs(t, err, ErrErasureIncomplete)
			require.ErrorContains(t, err, "note stuck")
			require.Equal(t, []string{"obj-erased"}, res.DeletedIDs)
			_, err = drv.Entities().Get(ctx, "person/after-note")
			require.ErrorIs(t, err, storage.ErrNotFound, "the names go all the same")
			entries, _, err := drv.AuditLog().List(ctx, storage.AuditFilter{EventTypes: []string{"object.erased", "object.expired"}})
			require.NoError(t, err)
			require.Len(t, entries, 1)
			require.Equal(t, true, entries[0].Payload["incomplete"])
		})
	}
}
