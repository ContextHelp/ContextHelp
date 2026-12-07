package service

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestFoldCollectionName(t *testing.T) {
	assert.Equal(t, "sleep notes", FoldCollectionName("Sleep-Notes"))
	assert.Equal(t, "sleep notes", FoldCollectionName("sleep notes"))
	assert.Equal(t, "sleep notes", FoldCollectionName("sleep_notes"))
	assert.Equal(t, "sleep notes", FoldCollectionName("  SLEEP--__Notes  "))
	assert.Equal(t, "a b c", FoldCollectionName("a/b.c"))
}

func TestResolveCollectionExactCloseAndAmbiguous(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()

	cSleep, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:      storage.CollectionKindSelection,
		Name:      "Sleep-Notes",
		Medium:    storage.MediumPodcast,
		ProfileID: "research",
	})
	require.NoError(t, err)

	cSleepOtherProfile, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:      storage.CollectionKindSelection,
		Name:      "Sleep-Notes",
		Medium:    storage.MediumPodcast,
		ProfileID: "personal",
	})
	require.NoError(t, err)

	cFocus, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:      storage.CollectionKindSelection,
		Name:      "Focus Protocol",
		Medium:    storage.MediumYouTube,
		ProfileID: "research",
	})
	require.NoError(t, err)

	cFocusLab, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:      storage.CollectionKindSelection,
		Name:      "Focus Labs",
		Medium:    storage.MediumYouTube,
		ProfileID: "research",
	})
	require.NoError(t, err)

	t.Run("exact ID match returns immediately", func(t *testing.T) {
		got, err := svc.ResolveCollection(ctx, cSleep.ID, "research")
		require.NoError(t, err)
		assert.Equal(t, cSleep.ID, got.ID)
	})

	t.Run("exact case and joiner folded match within profile", func(t *testing.T) {
		for _, q := range []string{"sleep notes", "sleep_notes", "SLEEP-NOTES"} {
			got, err := svc.ResolveCollection(ctx, q, "research")
			require.NoError(t, err)
			assert.Equal(t, cSleep.ID, got.ID)
		}
		gotPersonal, err := svc.ResolveCollection(ctx, "sleep_notes", "personal")
		require.NoError(t, err)
		assert.Equal(t, cSleepOtherProfile.ID, gotPersonal.ID)
	})

	t.Run("single close edit-distance match returns suggestion error", func(t *testing.T) {
		_, err := svc.ResolveCollection(ctx, "slep-notes", "research")
		require.ErrorIs(t, err, storage.ErrNotFound)
		var resErr *CollectionResolutionError
		require.True(t, errors.As(err, &resErr))
		require.NotNil(t, resErr.Suggestion)
		assert.Equal(t, cSleep.ID, resErr.Suggestion.ID)
		assert.Contains(t, err.Error(), "Sleep-Notes")
	})

	t.Run("multiple close matches lists all and refuses", func(t *testing.T) {
		_, err := svc.ResolveCollection(ctx, "focus", "research")
		require.ErrorIs(t, err, ErrAmbiguousCollection)
		var resErr *CollectionResolutionError
		require.True(t, errors.As(err, &resErr))
		require.Len(t, resErr.Candidates, 2)
		assert.Contains(t, err.Error(), cFocus.Name)
		assert.Contains(t, err.Error(), cFocus.ID)
		assert.Contains(t, err.Error(), cFocusLab.Name)
		assert.Contains(t, err.Error(), cFocusLab.ID)
	})
}

func TestSecondaryCollectionNeverOverridesHome(t *testing.T) {
	svc, ctx := newTestService(t), ownerCtx()

	now := time.Now()
	require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: "obj_home_1", Type: "url", Status: storage.ObjectStatusActive,
		SourceKey: "youtube:HomeVid0001", CreatedAt: now, UpdatedAt: now,
	}))

	colA, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:     storage.CollectionKindSelection,
		Name:     "Primary",
		Medium:   storage.MediumYouTube,
		Settings: storage.CollectionSettings{Language: "fr"},
	})
	require.NoError(t, err)

	colB, err := svc.CreateCollection(ctx, CollectionSpec{
		Kind:     storage.CollectionKindSelection,
		Name:     "Secondary",
		Medium:   storage.MediumYouTube,
		Settings: storage.CollectionSettings{Language: "de"},
	})
	require.NoError(t, err)

	added, err := svc.AddCollectionItem(ctx, &storage.CollectionItem{
		CollectionID: colA.ID,
		ObjectID:     "obj_home_1",
		ItemKey:      "youtube:HomeVid0001",
		Home:         true,
	})
	require.NoError(t, err)
	assert.True(t, added)

	added, err = svc.AddCollectionItem(ctx, &storage.CollectionItem{
		CollectionID: colB.ID,
		ObjectID:     "obj_home_1",
		ItemKey:      "youtube:HomeVid0001",
		Home:         true,
	})
	require.NoError(t, err)
	assert.True(t, added)

	itemsA, err := svc.ListCollectionItems(ctx, colA.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, itemsA, 1)
	assert.True(t, itemsA[0].Home)

	itemsB, err := svc.ListCollectionItems(ctx, colB.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, itemsB, 1)
	assert.False(t, itemsB[0].Home, "secondary collection must not override home=true")
}
