package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// Once an expiry deleted the original, a re-analysis does not run a step
// that reads media on the redacted text, and a body replacement treats
// the object as one without an original.
func TestExpiryDeletedOriginal_ReanalyzeAndReplace(t *testing.T) {
	svc := blobTestService(t)
	ctx := ownerCtx()
	seedOriginalObjectText(t, svc, "img-x", "mail bob@example.com today")
	expire(t, svc.store, "img-x", "emails", time.Now().UTC())
	svc.AllowPartialExpiry()
	_, err := svc.SweepExpired(ctx, time.Now().UTC(), 10)
	require.NoError(t, err)
	want := "mail " + expiredRedactionPlaceholder + " today"

	svc.Pipes.Upsert("blobtest@v1", &pipeline.Pipeline{
		PipelineName: "blobtest@v1",
		Steps:        []pipeline.PipelineStep{steps.NewOCRExtractor(steps.WithOCRProvider(textRejectingOCR{}))},
	})
	_, _, err = svc.ReanalyzeObject(ctx, "img-x")
	require.ErrorIs(t, err, upgrade.ErrCannotReanalyze)
	stored, err := svc.store.Objects().Get(ctx, "img-x")
	require.NoError(t, err)
	assert.Equal(t, want, stored.RawContent)
	assert.NoError(t, svc.refuseReplaceBody(ctx, stored))

	var seen string
	svc.Pipes.Upsert("blobtest@v1", &pipeline.Pipeline{
		PipelineName: "blobtest@v1",
		Steps:        []pipeline.PipelineStep{newBinRecorder(&seen)},
	})
	_, _, err = svc.ReanalyzeObject(ctx, "img-x")
	require.NoError(t, err)
	assert.Equal(t, want, seen)
}
