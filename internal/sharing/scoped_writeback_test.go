package sharing_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// writeBacks are the scoped object store's writes of a whole object a
// viewer read: each must refuse a copy the viewer sees rendered.
func writeBacks(objects storage.ObjectStore) map[string]func(context.Context, *storage.KnowledgeObject) error {
	return map[string]func(context.Context, *storage.KnowledgeObject) error{
		"Update": objects.Update,
		"UpdateUnchanged": func(ctx context.Context, o *storage.KnowledgeObject) error {
			return objects.UpdateUnchanged(ctx, o, o.ChangeSeq)
		},
		"Patch": func(ctx context.Context, o *storage.KnowledgeObject) error {
			_, err := objects.Patch(ctx, o.ID, storage.ObjectPatchWrite{Object: o})
			return err
		},
	}
}

// A write back of a copy the viewer sees through a masking policy is
// refused by every write of the whole object, even when the grant
// projects every field: the copy holds the masked text, written back it
// would replace the stored one. The stored row is untouched.
func TestScopedWriteBackRefusesAMaskedCopy(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	v := seedTwoNotes(t, driver)
	ctx := scopedCtx(v)
	objects := sharing.Scoped(ctx, driver, nil).Objects()

	for name, write := range writeBacks(objects) {
		t.Run(name, func(t *testing.T) {
			for _, id := range []string{"note-shared", "note-private"} {
				got, err := objects.Get(ctx, id)
				require.NoError(t, err)
				got.Tags = append(got.Tags, storage.Tag{Label: "edited"})
				require.ErrorIs(t, write(ctx, got), storage.ErrRestrictedViewer, id)
			}
			raw, err := driver.Objects().Get(context.Background(), "note-shared")
			require.NoError(t, err)
			assert.Equal(t, sharedBody, raw.RawContent, "the stored row is untouched")
			assert.Len(t, raw.Tags, 2)
		})
	}
}

// Every write back of a whole object a restricted viewer read is
// refused, whatever the grants covering it project: the rendered copy
// never carries the classes, content hash, sealing fields, expiry,
// session, reminder, reinforcement or registry fields of the row, so
// written back it would erase them, even from a copy the viewer sees
// whole and unmasked. A write of the row goes through the unscoped
// driver (service.writeTarget). The stored rows are untouched.
func TestScopedWriteBackRefusesEveryRenderedCopy(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	now := time.Date(2026, 10, 16, 9, 0, 0, 0, time.UTC)
	expires := now.Add(72 * time.Hour)
	for _, o := range []*storage.KnowledgeObject{
		{ID: "note-open", Type: "note", Status: storage.ObjectStatusActive, RawContent: "open body",
			ContentHash: "sha256:open", Classes: []string{"health"}, ExpiresAt: &expires, ExpiryScope: "the dates",
			SessionID: "ses-1", ReinforcementCount: 3, RegistryInfluences: []string{"reg-a"},
			CreatedAt: now, UpdatedAt: now},
		{ID: "contact-titled", Type: "contact", Status: storage.ObjectStatusActive, RawContent: "contact body",
			ContentHash: "sha256:titled", Metadata: map[string]any{"title": "Ada"}, CreatedAt: now, UpdatedAt: now},
	} {
		require.NoError(t, driver.Objects().Create(context.Background(), o))
	}
	sharingtest.EnsurePrincipal(t, driver, "prn_whole", storage.PrincipalKindPerson, "writer")
	sharingtest.Grant(t, driver, sharing.Policy{
		Name: "notes-whole", Data: "type==note", Fields: map[string][]string{"note": {sharing.FieldAll}},
	}, "prn_whole")
	sharingtest.Grant(t, driver, sharing.Policy{
		Name: "contact-titles", Data: "type==contact", Fields: map[string][]string{"contact": {sharing.FieldTitle}},
	}, "prn_whole")
	v, err := sharing.CompileFor(context.Background(), driver.Sharing(), "prn_whole", "", time.Now())
	require.NoError(t, err)
	ctx := scopedCtx(v)
	objects := sharing.Scoped(ctx, driver, nil).Objects()

	for name, write := range writeBacks(objects) {
		for _, id := range []string{"note-open", "contact-titled"} {
			got, err := objects.Get(ctx, id)
			require.NoError(t, err)
			got.Tags = []storage.Tag{{Label: name}}
			require.ErrorIs(t, write(ctx, got), storage.ErrRestrictedViewer, name+" "+id)
		}
		raw, err := driver.Objects().Get(context.Background(), "note-open")
		require.NoError(t, err)
		assert.Empty(t, raw.Tags, name)
		assert.Equal(t, []string{"health"}, raw.Classes, name)
		assert.Equal(t, "sha256:open", raw.ContentHash, name)
		require.NotNil(t, raw.ExpiresAt, name)
		assert.Equal(t, "ses-1", raw.SessionID, name)
		raw, err = driver.Objects().Get(context.Background(), "contact-titled")
		require.NoError(t, err)
		assert.Equal(t, "contact body", raw.RawContent, name)
		assert.Empty(t, raw.Tags, name)
	}
}

// A patch with no object part writes no field of the row and passes.
func TestScopedPatchWithoutObjectPasses(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	v := seedTwoNotes(t, driver)
	ctx := scopedCtx(v)
	objects := sharing.Scoped(ctx, driver, nil).Objects()
	_, err := objects.Patch(ctx, "note-shared", storage.ObjectPatchWrite{})
	assert.NotErrorIs(t, err, storage.ErrRestrictedViewer)
}
