package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const rbBodyV3 = "narwhal tusks in the arctic"

// A raw re-submission of the body another write just stored must not put
// the object back as it was when this one loaded it: the stored object
// was loaded before the other write (a stale snapshot), the submission
// applies to the object as it is now.
func TestUpdateRawBySourceKey_KeptBodyDoesNotWriteStaleSnapshot(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	stale := rbSeed(t, driver, "rb-1", "doc:1")

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Raw: true})
	require.NoError(t, err)

	id, err := svc.updateRawBySourceKey(ownerCtx(), stale, AnalyzeRequest{Content: rbBodyV2, Note: "from B", Hints: []string{"hinted"}})
	require.NoError(t, err)
	require.Equal(t, "rb-1", id)

	got := regrGet(t, driver, "rb-1")
	assert.Equal(t, rbBodyV2, got.RawContent, "the stale snapshot put the old body back")
	assert.Equal(t, "raw", got.Status)
	assert.Empty(t, got.Summaries, "v1 summary came back")
	assert.NotContains(t, labels(got.Tags), "v1-llm")
	assert.Equal(t, "from B", got.InboxNote)
	assert.Contains(t, labels(got.Tags), "hinted")
	assert.Equal(t, 3, got.ReinforcementCount)
}

// A re-submission whose retry finds the body already replaced to its own
// content keeps the body and applies its submission to the row as it
// loaded it, never to the snapshot of its first attempt.
func TestReplaceBody_RetryFindingSameBodyAppliesToLoadedRow(t *testing.T) {
	var svc *Service
	steps := []pipeline.PipelineStep{injectStep(1, func() {
		_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{
			Content: rbBodyV2, Raw: true, Submission: storageutil.Submission{Note: "from A"},
		})
		require.NoError(t, err)
	}), rbTagger()}
	svc, driver := rbService(t, steps)
	rbSeed(t, driver, "rb-1", "doc:1")

	out, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{
		Content: rbBodyV2, Pipeline: "regr", Submission: storageutil.Submission{Note: "from B"},
	})
	require.NoError(t, err)
	require.Equal(t, storageutil.BodyKept, out)

	got := regrGet(t, driver, "rb-1")
	assert.Equal(t, rbBodyV2, got.RawContent)
	assert.Equal(t, "raw", got.Status, "A's body replacement stands")
	assert.Equal(t, "from B", got.InboxNote, "the submission was not applied on the retry")
	assert.Equal(t, 3, got.ReinforcementCount, "A and B each count once")
	assert.Empty(t, got.Summaries)
	assert.Empty(t, vectorsOf(t, driver, "rb-1", rbModel), "an old vector came back")
}

// A body write that does not land leaves the object its vectors: they
// still embed the body it holds.
func TestReplaceBody_FailedWriteKeepsVectors(t *testing.T) {
	var svc *Service
	var driver storage.StorageDriver
	steps := []pipeline.PipelineStep{injectStep(100, func() {
		// A write that moves change_seq and touches no vector.
		o := regrGet(t, driver, "rb-1")
		o.InboxNote += "."
		require.NoError(t, driver.Objects().Update(ownerCtx(), o))
	}), rbTagger()}
	svc, driver = rbService(t, steps)
	rbSeed(t, driver, "rb-1", "doc:1")

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.ErrorIs(t, err, storage.ErrObjectChanged)

	got := regrGet(t, driver, "rb-1")
	assert.Equal(t, rbBodyV1, got.RawContent, "fixture: the replacement did not land")
	assert.NotEmpty(t, vectorsOf(t, driver, "rb-1", rbModel), "vectors deleted by a write that did not land")
	assert.NotEmpty(t, vectorsOf(t, driver, "rb-1", rbOther))
}

// hookBus runs onUpdated once, on the first object.updated published.
type hookBus struct {
	recordingBus
	fired     bool
	onUpdated func()
}

func (b *hookBus) Publish(ctx context.Context, e kitbus.Event) error {
	if e.Topic == events.TopicObjectUpdated && !b.fired {
		b.fired = true
		b.onUpdated()
	}
	return b.recordingBus.Publish(ctx, e)
}

func rbEmbedStep() pipeline.PipelineStep {
	return funcStep{"embedding", []string{"Vectors"}, func(d *storage.KnowledgeObject) {
		d.Vectors = []storage.ObjectVector{{ModelID: rbModel, Vector: []float32{0, 0, 1}}}
	}}
}

// The vectors of a run are stored with its write, before anything that
// follows (the event, the edges, the fan-out): a raw replacement landing
// then deletes them, and nothing puts them back on the new body.
func TestReplaceBody_VectorsPutBeforeLaterWritesCanRace(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger(), rbEmbedStep()})
	svc.Bus = &hookBus{onUpdated: func() {
		_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV3, Raw: true})
		require.NoError(t, err)
	}}
	rbSeed(t, driver, "rb-1", "doc:1")

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)

	got := regrGet(t, driver, "rb-1")
	require.Equal(t, rbBodyV3, got.RawContent)
	assert.Empty(t, vectorsOf(t, driver, "rb-1", rbModel), "a late put left the old body's vector on the new body")
}

// hookDriver gives the service an embedding store that runs beforePut
// ahead of each Put.
type hookDriver struct {
	storage.StorageDriver
	emb storage.EmbeddingStore
}

func (d hookDriver) Embeddings() storage.EmbeddingStore { return d.emb }

type hookEmbeddings struct {
	storage.EmbeddingStore
	beforePut func()
}

func (e hookEmbeddings) Put(ctx context.Context, id string, v []storage.ObjectVector) error {
	e.beforePut()
	return e.EmbeddingStore.Put(ctx, id, v)
}

// A body replaced between a run's write and its vector put is not given
// the run's vectors: they embed a body the object no longer holds.
func TestReplaceBody_VectorPutAfterNewerBodyIsDropped(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger(), rbEmbedStep()})
	rbSeed(t, driver, "rb-1", "doc:1")
	armed := true
	svc.store = hookDriver{StorageDriver: driver, emb: hookEmbeddings{EmbeddingStore: driver.Embeddings(), beforePut: func() {
		if !armed {
			return
		}
		armed = false
		_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV3, Raw: true})
		require.NoError(t, err)
	}}}

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)

	got := regrGet(t, driver, "rb-1")
	require.Equal(t, rbBodyV3, got.RawContent)
	assert.Empty(t, vectorsOf(t, driver, "rb-1", rbModel), "the old body's vector stayed on the new body")
}

// A replacement that ran without the generative steps (no LLM) is not
// stamped as derived by the whole pipeline: its signature lacks the steps
// that did not run, so the re-derive job reads them as added and runs them
// once the provider is configured.
func TestReplaceBody_PrunedStepsAreNotStampedCurrent(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()}, llmPruned...)
	rbSeed(t, driver, "rb-1", "doc:1")

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)

	sig := derivationSig(t, driver, "rb-1")
	require.NotEmpty(t, sig)
	assert.NotEqual(t, rbSig, sig, "stamped current although the llm steps did not run")
	n, err := driver.Objects().(storage.DerivationStore).CountStaleDerivations(ownerCtx(), []string{rbSig})
	require.NoError(t, err)
	assert.Equal(t, 1, n, "the re-derive job must select the object")

	ran, ok, err := driver.Objects().(storage.RederiveStore).DerivationSignatureEntries(ownerCtx(), sig)
	require.NoError(t, err)
	require.True(t, ok, "the stamped signature has no recorded entries")
	cur, _ := pipeline.CurrentRecord(svc.Pipes, "regr")
	diff := pipeline.DiffEntries(ran, cur.Entries)
	assert.ElementsMatch(t, []string{"summarizer", "structured_metadata", "graph_extractor", "entity_extractor"}, diff.Added)
	assert.Contains(t, ran, "tagger@1")
}
