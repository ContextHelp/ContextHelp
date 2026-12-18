package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const heldWriter = "prn_held_writer"

// heldEnv is a sealed env whose writer principal sees text objects only,
// with the owner's contact (hidden from the writer) holding hash.
func heldEnv(t *testing.T, cfg config.Config, hash string) (*sealedEnv, context.Context) {
	t.Helper()
	e := newSealedEnv(t, storageutil.NewTestDriver(t), cfg)
	sharingtest.EnsurePrincipal(t, e.drv, heldWriter, storage.PrincipalKindPerson, authn.RoleWriter)
	sharingtest.Grant(t, e.drv, sharing.Policy{Name: "held-text", Data: "type==text", Fields: map[string][]string{"text": {sharing.FieldAll}}}, heldWriter)
	v, err := sharing.CompileFor(context.Background(), e.drv.Sharing(), heldWriter, "", time.Now())
	require.NoError(t, err)
	now := time.Now().UTC()
	require.NoError(t, e.drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "held-hidden", Type: "contact", RawContent: sealedText, Source: sealedSource, ContentHash: hash,
		Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))
	return e, sharing.WithViewer(context.Background(), v)
}

// A duplicate the policy drops is looked up along the held-hash chain, as
// the worker's reinforce is: a writer whose own object holds the derived
// hash of content a hidden object holds gets its repeat dropped onto its
// own object, with no job, exactly as when no one else holds the content.
// The hidden object is never the answer.
func TestDuplicateDropFollowsTheHeldHashChain(t *testing.T) {
	plain := storageutil.ContentHash(sealedText, sealedSource)
	e, ctx := heldEnv(t, config.Config{Duplicates: config.DuplicatesConfig{Policy: "drop", CheckExact: true}}, plain)
	now := time.Now().UTC()
	require.NoError(t, e.drv.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "held-own", Type: "text", RawContent: sealedText, Source: sealedSource,
		ContentHash: storageutil.HeldContentHash(plain), Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now,
	}))

	res, err := e.svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: sealedText, Type: "text", Pipeline: "regr", Source: sealedSource, SuppliedContent: true})
	require.NoError(t, err)
	assert.Empty(t, res.JobID, "the repeat was enqueued: a hidden holder changed the answer")
	assert.Equal(t, "held-own", res.ObjectID)
}

// With no object of its own on the chain, the writer's capture of
// content a hidden object holds is no duplicate: it is enqueued, as a
// capture of content no one holds is.
func TestDuplicateDropIgnoresAHiddenHolder(t *testing.T) {
	plain := storageutil.ContentHash(sealedText, sealedSource)
	e, ctx := heldEnv(t, config.Config{Duplicates: config.DuplicatesConfig{Policy: "drop", CheckExact: true}}, plain)
	res, err := e.svc.AnalyzeSubmission(ctx, AnalyzeRequest{Content: sealedText, Type: "text", Pipeline: "regr", Source: sealedSource, SuppliedContent: true})
	require.NoError(t, err)
	assert.NotEmpty(t, res.JobID)
	assert.NotEqual(t, "held-hidden", res.ObjectID)
}

// A plaintext raw capture of content a hidden object holds is stored,
// under the derived hash, as the worker stores it: the unique index never
// refuses it, so the outcome does not tell the writer the hidden object
// exists, and the hidden object is untouched. A repeat of content an
// object the caller sees holds is refused as before.
func TestRawCaptureFollowsTheHeldHashChain(t *testing.T) {
	plain := storageutil.ContentHash(sealedText, sealedSource)
	e, ctx := heldEnv(t, config.Config{}, plain)
	before := e.object(t, "held-hidden")
	req := sealedRaw()
	req.Encrypt = false

	id := e.rawCapture(ctx, t, req)
	require.NotEqual(t, "held-hidden", id)
	assert.Equal(t, storageutil.HeldContentHash(plain), e.object(t, id).ContentHash)
	assert.Equal(t, before.ChangeSeq, e.object(t, "held-hidden").ChangeSeq, "the hidden object was written")

	owner := sealedRaw()
	owner.Encrypt = false
	_, err := e.svc.AnalyzeSubmission(ownerCtx(), owner)
	require.ErrorIs(t, err, storage.ErrAlreadyExists, "a repeat of content a visible object holds is refused as before")
}
