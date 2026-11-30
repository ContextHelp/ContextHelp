package service

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	psteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const ndModel = "nd-default@1"

var ndModels = embeddingtest.Models{{ModelID: ndModel, Provider: "ollama", Dimension: 3, IsDefault: true}}

// ndEmbed stands in for the embedding step: the re-derived content gets
// vec under the default model.
type ndEmbed struct {
	pipeline.BaseContract
	vec []float32
}

func (ndEmbed) Name() string { return "embedding" }
func (s ndEmbed) Run(_ context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	d.Vectors = []storage.ObjectVector{{ModelID: ndModel, Vector: s.vec}}
	return d, nil
}

// ndService runs fetch (content replaced), embedding (vec) and the real
// dedup step over an index holding the target's vector (1, 0, 0).
func ndService(t *testing.T, driver storage.StorageDriver, vec []float32) *Service {
	t.Helper()
	ctx := context.Background()
	idx := embeddingtest.NewMemStore()
	require.NoError(t, idx.EnsureIndex(ctx, storage.EmbeddingModelSpec{ModelID: ndModel, Provider: "ollama", Dimension: 3}))
	require.NoError(t, idx.Put(ctx, "other-object", []storage.ObjectVector{{ModelID: ndModel, Vector: []float32{1, 0, 0}}}))
	cfg := config.DuplicatesConfig{CheckSimilar: true, SimilarityThreshold: 0.9, Policy: "warn"}
	fetch := networkStep{pipeline.NewBaseContract(pipeline.StepContract{Produces: []string{"RawContent"}}), "url_fetcher", "", new(atomic.Int32)}
	embed := ndEmbed{pipeline.NewBaseContract(pipeline.StepContract{Produces: []string{"Vectors"}}), vec}
	return regrServiceSteps(t, driver, []pipeline.PipelineStep{fetch, embed, psteps.NewDedupStep(ndModels, idx, nil, cfg)})
}

func ndSeed(t *testing.T, driver storage.StorageDriver, kind string) {
	t.Helper()
	seeded := regrSeed(t, driver, "nd-1", "stored snapshot")
	seeded.Metadata["duplicate_of"] = "other-object"
	seeded.Metadata["duplicate_kind"] = kind
	seeded.Metadata["duplicate_similarity"] = 0.97
	require.NoError(t, driver.Objects().Update(ownerCtx(), seeded))
}

// Content that changed on reanalysis is measured again against the
// object its near-duplicate marker names, with the dedup step's model and
// threshold: still similar keeps the marker at the new similarity; below
// the threshold, or with the target gone, the marker is dropped.
func TestReanalyzeNearDuplicate_ReMeasuredOnChangedContent(t *testing.T) {
	for _, c := range []struct {
		name       string
		vec        []float32
		target     bool
		kept       bool
		similarity float64
	}{
		{"still similar", []float32{1, 0.1, 0}, true, true, 0.995037},
		{"no longer similar", []float32{0, 1, 0}, true, false, 0},
		{"target gone", []float32{1, 0.1, 0}, false, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			driver := storageutil.NewTestDriver(t)
			svc := ndService(t, driver, c.vec)
			if c.target {
				regrSeed(t, driver, "other-object", "the other object's text")
			}
			ndSeed(t, driver, "similar")

			_, _, err := svc.ReanalyzeObjectWith(ownerCtx(), "nd-1", ReanalyzeOptions{AllowNetwork: true})
			require.NoError(t, err)
			got := regrGet(t, driver, "nd-1")
			require.Equal(t, "LIVE PAGE NOW", got.RawContent)
			if !c.kept {
				for _, k := range []string{"duplicate_of", "duplicate_kind", "duplicate_similarity"} {
					assert.NotContains(t, got.Metadata, k)
				}
				return
			}
			assert.Equal(t, "other-object", got.Metadata["duplicate_of"])
			assert.Equal(t, "similar", got.Metadata["duplicate_kind"])
			assert.InDelta(t, c.similarity, got.Metadata["duplicate_similarity"], 1e-5, "similarity not re-measured")
		})
	}
}

// A content-hash marker is not a similarity judgement: it is not
// re-measured, whatever the vectors say.
func TestReanalyzeNearDuplicate_HashMarkerNotReMeasured(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	svc := ndService(t, driver, []float32{1, 0.1, 0})
	regrSeed(t, driver, "other-object", "the other object's text")
	ndSeed(t, driver, duplicateKindHash)

	_, _, err := svc.ReanalyzeObjectWith(ownerCtx(), "nd-1", ReanalyzeOptions{AllowNetwork: true})
	require.NoError(t, err)
	got := regrGet(t, driver, "nd-1")
	assert.NotEqual(t, "similar", got.Metadata["duplicate_kind"], "a hash marker became a similarity marker")
	assert.NotContains(t, got.Metadata, "duplicate_of", "a hash marker of content no other object holds survived")
}
