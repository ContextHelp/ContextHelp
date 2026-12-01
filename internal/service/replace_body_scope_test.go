package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A restricted writer replacing a body with content a hidden object holds
// is not refused by the unique index, and learns nothing of the hidden
// object: the content hash is read unscoped, the replaced object takes no
// hash and records no near-duplicate pointer.
func TestReplaceBody_HashHeldByHiddenObject(t *testing.T) {
	for _, raw := range []bool{true, false} {
		t.Run(map[bool]string{true: "raw", false: "derived"}[raw], func(t *testing.T) {
			svc, driver := jpEnv(t)
			hash := storageutil.ContentHash(rbBodyV3, "")
			if !raw {
				hash = storageutil.DraftContentHash(rbBodyV3, "", nil)
			}
			hidden := &storage.KnowledgeObject{ID: "jp-hid2", Type: "contact", RawContent: rbBodyV3, TextContent: rbBodyV3,
				SourceKey: "doc:hid2", Status: storage.ObjectStatusActive, CreatedAt: regrNow, UpdatedAt: regrNow, ContentHash: hash}
			require.NoError(t, driver.Objects().Create(ownerCtx(), hidden))
			sctx, _, err := svc.JobScope(asSystemCtx)(ownerCtx(), &storage.Job{UserPrincipal: jpWriter})
			require.NoError(t, err)

			_, err = svc.ReplaceBody(sctx, "jp-vis", storageutil.BodyReplacement{Content: rbBodyV3, Raw: raw, Pipeline: "regr"})
			require.NoError(t, err)

			got := regrGet(t, driver, "jp-vis")
			assert.Equal(t, rbBodyV3, got.RawContent)
			assert.Empty(t, got.ContentHash)
			assert.NotContains(t, got.Metadata, metaDuplicateOf, "the hidden object's ID leaked")
		})
	}
}

// A stored versioned name the registry no longer holds resolves to its
// family when the body is judged: a pipeline that derives from the
// content replaces it, one that fetches does not.
func TestReplaceBody_StoredVersionedNameResolvesFamily(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	seed := rbSeed(t, driver, "rb-1", "doc:1")
	seed.Pipeline = "regr@v7"
	require.NoError(t, driver.Objects().Update(ownerCtx(), seed))
	require.True(t, svc.derivesBody("regr@v7"))

	out, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2})
	require.NoError(t, err)
	assert.Equal(t, storageutil.BodyReplaced, out, "the body was silently kept")
	assert.Equal(t, rbBodyV2, regrGet(t, driver, "rb-1").RawContent)

	svc2, driver2 := rbService(t, []pipeline.PipelineStep{funcStep{"url_fetcher", nil, func(*storage.KnowledgeObject) {}}})
	seed2 := rbSeed(t, driver2, "rb-1", "doc:1")
	seed2.Pipeline = "regr@v7"
	require.NoError(t, driver2.Objects().Update(ownerCtx(), seed2))
	out, err = svc2.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2})
	require.NoError(t, err)
	assert.Equal(t, storageutil.NotABody, out)
}

// A restricted principal re-submitting the exact content of an object it
// cannot see is refused at once, and the hidden object is not reinforced.
func TestHashJob_HiddenObjectRefused(t *testing.T) {
	svc, driver := jpEnv(t)
	first := jpRun(t, svc, driver, &storage.Job{ID: "j-own", Payload: rbBodyV3}, true)
	require.Equal(t, storage.JobCompleted, first.Status, "job error: %s", first.Error)
	before := regrGet(t, driver, first.ResultID)

	got := jpRun(t, svc, driver, &storage.Job{ID: "j-hash", Payload: rbBodyV3, UserNote: "overwritten?", UserPrincipal: jpWriter}, true)
	require.Equal(t, storage.JobFailed, got.Status, "job error: %s", got.Error)
	assert.Contains(t, got.Error, "cannot see")
	after := regrGet(t, driver, first.ResultID)
	assert.Equal(t, before.ChangeSeq, after.ChangeSeq, "the hidden object was written")
	assert.Equal(t, before.ReinforcementCount, after.ReinforcementCount)
	assert.Empty(t, after.InboxNote)
}
