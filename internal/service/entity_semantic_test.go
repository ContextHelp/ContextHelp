package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

type svcEmbedder struct{ vecs map[string][]float32 }

func (svcEmbedder) Model(context.Context) (string, error) { return "svc@1", nil }
func (e svcEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	for label, v := range e.vecs {
		if len(text) >= len(label) && text[:len(label)] == label {
			return v, nil
		}
	}
	return []float32{0, 0, 1}, nil
}

type svcJudge struct {
	verdict entitymerge.Verdict
	asked   int
}

func (j *svcJudge) Adjudicate(_ context.Context, b []entitymerge.Brief) ([]entitymerge.Verdict, error) {
	j.asked += len(b)
	out := make([]entitymerge.Verdict, len(b))
	for i := range out {
		out[i] = j.verdict
	}
	return out, nil
}

type svcModels struct {
	emb   entitymerge.Embedder
	adj   entitymerge.Adjudicator
	notes []string
}

func (m svcModels) EntityModels(context.Context) (entitymerge.Embedder, entitymerge.Adjudicator, []string) {
	return m.emb, m.adj, m.notes
}

// seedMentions makes two objects that both name berlin, one with each entity, so the pair has a co-mention signal.
func seedCoMention(t *testing.T, svc *Service, a, b string) {
	t.Helper()
	seedEntity(t, svc, "place/berlin", "Berlin", nil, 5*time.Hour)
	ctx := ownerCtx()
	for i, ent := range []string{a, b} {
		id := []string{"doc-a", "doc-b"}[i]
		require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{ID: id, Type: "note", RawContent: "x", CreatedAt: time.Now(), UpdatedAt: time.Now()}))
		for _, slug := range []string{ent, "place/berlin"} {
			require.NoError(t, svc.store.Edges().Create(ctx, &storage.Edge{
				ID: id + slug, FromType: storage.EdgeEndpointObject, FromID: id, ToType: storage.EdgeEndpointEntity,
				ToID: "ctxt://entity/" + slug, EdgeType: storage.EdgeTypeMentions, Weight: 1, CreatedAt: time.Now(),
			}))
		}
	}
}

func TestSemanticMergeEntitiesUsesTheModelsAndTheConfiguredThresholds(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	seedEntity(t, svc, "place/germany", "Germany", nil, 3*time.Hour)
	seedEntity(t, svc, "place/allemagne", "Allemagne", nil, time.Hour)
	seedCoMention(t, svc, "place/germany", "place/allemagne")
	emb := svcEmbedder{vecs: map[string][]float32{"Germany": {1, 0, 0}, "Allemagne": {0.93, 0.37, 0}}}
	judge := &svcJudge{verdict: entitymerge.VerdictSame}
	svc.entityModels = svcModels{emb: emb, adj: judge}

	rep, err := svc.SemanticMergeEntities(ctx, "", true)
	require.NoError(t, err)
	assert.True(t, rep.DryRun)
	assert.Zero(t, judge.asked, "a dry run asks no model")

	rep, err = svc.SemanticMergeEntities(ctx, "", false)
	require.NoError(t, err)
	require.Equal(t, 1, rep.Merged, "%+v", rep)
	e, _ := svc.GetEntity(ctx, "place/allemagne")
	assert.Equal(t, "place/germany", e.MergedInto)
	assert.Equal(t, string(storage.MergeSemantic), e.MergeMethod)

	// A stricter configured auto threshold holds the pair back.
	svc2 := newFanOutService(t)
	svc2.Cfg.Knowledge.Entities.Merge = config.EntityMergeConfig{AutoThreshold: 0.99, ReviewThreshold: 0.8}
	seedEntity(t, svc2, "place/germany", "Germany", nil, 3*time.Hour)
	seedEntity(t, svc2, "place/allemagne", "Allemagne", nil, time.Hour)
	seedCoMention(t, svc2, "place/germany", "place/allemagne")
	svc2.entityModels = svcModels{emb: emb, adj: &svcJudge{verdict: entitymerge.VerdictSame}}
	rep, err = svc2.SemanticMergeEntities(ctx, "", false)
	require.NoError(t, err)
	assert.Zero(t, rep.Merged)
	assert.Equal(t, 1, rep.Pending)
}

func TestSemanticMergeEntitiesWithoutModelsLeavesPairsPending(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	seedEntity(t, svc, "person/mohamed-ali", "Mohamed Ali", nil, 3*time.Hour)
	seedEntity(t, svc, "person/muhammad-ali", "Muhammad Ali", nil, time.Hour)
	svc.entityModels = svcModels{notes: []string{"the language model is hosted: deferred"}}
	rep, err := svc.SemanticMergeEntities(ctx, "", false)
	require.NoError(t, err)
	assert.Zero(t, rep.Merged)
	require.Equal(t, 1, rep.Pending)
	assert.Contains(t, rep.Notes[0], "deferred")

	q, err := svc.EntityMergeQueue(ctx, "", "pending")
	require.NoError(t, err)
	require.Len(t, q, 1)
	assert.Equal(t, "skeleton", q[0].Method)

	_, err = svc.EntityMergeQueue(ctx, "", "bogus")
	assert.True(t, errors.Is(err, ErrInvalidMergeStatus))

	require.NoError(t, svc.DistinctEntities(ctx, "person/mohamed-ali", "person/muhammad-ali", false))
	q, _ = svc.EntityMergeQueue(ctx, "", "pending")
	assert.Empty(t, q)
	q, _ = svc.EntityMergeQueue(ctx, "", "distinct")
	assert.Len(t, q, 1)
	require.ErrorIs(t, svc.DistinctEntities(ctx, "person/mohamed-ali", "person/nobody", false), storage.ErrNotFound)

	// Without a models option at all the pass still runs, and says so.
	svc.entityModels = nil
	rep, err = svc.SemanticMergeEntities(ctx, "", true)
	require.NoError(t, err)
	assert.NotEmpty(t, rep.Notes)
}
