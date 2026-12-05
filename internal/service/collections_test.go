package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func newFeedTestService(t *testing.T) *Service {
	t.Helper()
	svc := newTestService(t)
	svc.Pipes.Upsert("feed.sync", &pipeline.Pipeline{PipelineName: "feed.sync"})
	return svc
}

func strp(s string) *string { return &s }

func TestCreateFeedCreatesItsCollection(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()
	feed, err := svc.CreateFeed(ctx, "https://a.example/rss", "rss")
	require.NoError(t, err)

	col, err := svc.store.Collections().GetByFeed(ctx, feed.ID)
	require.NoError(t, err, "a feed gets its collection when it is created")
	assert.Equal(t, storage.CollectionKindFeed, col.Kind)
	assert.Equal(t, storage.MediumFeed, col.Medium)
	assert.Equal(t, storage.CollectionSettings{}, col.Settings)
	assert.Equal(t, "https://a.example/rss", col.Name)
}

func TestCreateFeedWithSettingsAndProfile(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()
	feed, err := svc.CreateFeedWithSettings(ctx, "https://www.youtube.com/feeds/videos.xml?channel_id=UC1", "atom", FeedOptions{
		ProfileID: "work",
		Settings:  &storage.CollectionSettings{Pipeline: "text.short", Language: "en-US"},
	})
	require.NoError(t, err)
	col, err := svc.store.Collections().GetByFeed(ctx, feed.ID)
	require.NoError(t, err)
	assert.Equal(t, storage.MediumYouTube, col.Medium)
	assert.Equal(t, "work", col.ProfileID)
	assert.Equal(t, storage.CollectionSettings{Pipeline: "text.short", Language: "en-US"}, col.Settings)
}

func TestCreateFeedWithInvalidSettingsCreatesNothing(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()
	require.NoError(t, svc.store.Pipelines().Create(ctx, &storage.Pipeline{
		Name: "archived.pipe", Archived: true, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))
	for name, set := range map[string]storage.CollectionSettings{
		"bad language":            {Language: "english"},
		"pipeline does not exist": {Pipeline: "no.such.pipeline"},
		"pipeline archived":       {Pipeline: "archived.pipe"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.CreateFeedWithSettings(ctx, "https://bad.example/rss", "rss", FeedOptions{Settings: &set})
			require.ErrorIs(t, err, storage.ErrInvalidSettings)
			feeds, err := svc.ListFeeds(ctx, storage.FeedFilter{})
			require.NoError(t, err)
			assert.Empty(t, feeds, "a refused setting must not leave a feed behind")
		})
	}
}

func TestCreateFeedRejectsContainerPipeline(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()
	require.NoError(t, svc.store.Pipelines().Create(ctx, &storage.Pipeline{
		Name:      "fan.out",
		Steps:     []storage.StepRef{{Name: "item_enqueuer"}},
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}))
	_, err := svc.CreateFeedWithSettings(ctx, "https://a.example/rss", "rss", FeedOptions{
		Settings: &storage.CollectionSettings{Pipeline: "fan.out"},
	})
	require.ErrorIs(t, err, storage.ErrInvalidSettings)
}

func TestExistingFeedGetsItsCollectionLazily(t *testing.T) {
	svc, ctx := newFeedTestService(t), ownerCtx()
	old := &storage.Feed{ID: "feed_old00001", URL: "https://old.example/rss", Format: "rss", Status: "active"}
	require.NoError(t, svc.store.Feeds().Create(ctx, old))
	_, err := svc.store.Collections().GetByFeed(ctx, old.ID)
	require.ErrorIs(t, err, storage.ErrNotFound)

	jobID, err := svc.SyncFeed(ctx, old.ID)
	require.NoError(t, err)
	assert.NotEmpty(t, jobID)

	col, err := svc.store.Collections().GetByFeed(ctx, old.ID)
	require.NoError(t, err)
	assert.Equal(t, old.ID, col.FeedID)
	assert.Equal(t, storage.CollectionKindFeed, col.Kind)
}

func TestSyncFeedPropagatesSettingsAndProfile(t *testing.T) {
	svc, ctx := newFeedTestService(t), ownerCtx()
	feed, err := svc.CreateFeedWithSettings(ctx, "https://pod.example/rss", "rss", FeedOptions{
		ProfileID: "research",
		Medium:    storage.MediumPodcast,
		Settings:  &storage.CollectionSettings{Pipeline: "text.short", Language: "fr-CA"},
	})
	require.NoError(t, err)

	jobID, err := svc.SyncFeed(ctx, feed.ID)
	require.NoError(t, err)

	job, err := svc.store.Jobs().Get(ctx, jobID)
	require.NoError(t, err)
	assert.Equal(t, "research", job.UserProfile)
	colData, ok := job.UserData[storageutil.CollectionDataKey].(map[string]any)
	require.True(t, ok, "UserData = %v", job.UserData)
	assert.Equal(t, "text.short", colData[storageutil.CollectionPipelineKey])
	assert.Equal(t, "fr-CA", colData[storageutil.CollectionLanguageKey])
}

func TestUpdateFeedSettingsPatchAndClear(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()
	feed, err := svc.CreateFeed(ctx, "https://a.example/rss", "rss")
	require.NoError(t, err)

	col, err := svc.UpdateFeedSettings(ctx, feed.ID, CollectionSettingsPatch{
		Pipeline: strp("text.short"),
		Language: strp("de"),
	})
	require.NoError(t, err)
	assert.Equal(t, storage.CollectionSettings{Pipeline: "text.short", Language: "de"}, col.Settings)

	col, err = svc.UpdateFeedSettings(ctx, feed.ID, CollectionSettingsPatch{Pipeline: strp("")})
	require.NoError(t, err)
	assert.Equal(t, storage.CollectionSettings{Language: "de"}, col.Settings)

	_, err = svc.UpdateFeedSettings(ctx, "feed_missing", CollectionSettingsPatch{Language: strp("en")})
	require.ErrorIs(t, err, storage.ErrNotFound)
}

func TestDeleteFeedRemovesItsCollectionAndKeepsObjects(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()
	feed, err := svc.CreateFeed(ctx, "https://a.example/rss", "rss")
	require.NoError(t, err)
	col, err := svc.GetFeedSettings(ctx, feed.ID)
	require.NoError(t, err)

	now := time.Now()
	require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj_keep1", Type: "note", Status: "active", CreatedAt: now, UpdatedAt: now,
	}))
	added, err := svc.AddCollectionItem(ctx, &storage.CollectionItem{
		CollectionID: col.ID, ObjectID: "obj_keep1", ItemKey: "rss:1", Home: true,
	})
	require.NoError(t, err)
	assert.True(t, added)

	require.NoError(t, svc.DeleteFeed(ctx, feed.ID))

	_, err = svc.GetCollection(ctx, col.ID)
	require.ErrorIs(t, err, storage.ErrNotFound)
	obj, err := svc.store.Objects().Get(ctx, "obj_keep1")
	require.NoError(t, err)
	assert.Equal(t, "obj_keep1", obj.ID)
}

func TestSelectionCollectionCRUDAndItems(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()
	col, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:      storage.CollectionKindSelection,
		Name:      "Reading List",
		Medium:    storage.MediumPodcast,
		ProfileID: "personal",
		Settings:  storage.CollectionSettings{Language: "en"},
	})
	require.NoError(t, err)
	assert.Equal(t, "Reading List", col.Name)
	assert.Equal(t, "personal", col.ProfileID)

	list, err := svc.ListCollections(ctx, storage.CollectionFilter{ProfileID: "personal", Kind: storage.CollectionKindSelection})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, col.ID, list[0].ID)

	updated, err := svc.UpdateCollectionSettings(ctx, col.ID, CollectionSettingsPatch{Pipeline: strp("text.short")})
	require.NoError(t, err)
	assert.Equal(t, storage.CollectionSettings{Pipeline: "text.short", Language: "en"}, updated.Settings)

	now := time.Now()
	require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj_sel1", Type: "note", Status: "active", CreatedAt: now, UpdatedAt: now,
	}))
	added, err := svc.AddCollectionItem(ctx, &storage.CollectionItem{
		CollectionID: col.ID, ObjectID: "obj_sel1", ItemKey: "ep:1",
	})
	require.NoError(t, err)
	assert.True(t, added)

	items, err := svc.ListCollectionItems(ctx, col.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "ep:1", items[0].ItemKey)

	require.NoError(t, svc.RemoveCollectionItem(ctx, col.ID, "ep:1"))
	items, err = svc.ListCollectionItems(ctx, col.ID, 0, 0)
	require.NoError(t, err)
	assert.Empty(t, items)

	require.NoError(t, svc.DeleteCollection(ctx, col.ID))
	_, err = svc.GetCollection(ctx, col.ID)
	require.ErrorIs(t, err, storage.ErrNotFound)
}
