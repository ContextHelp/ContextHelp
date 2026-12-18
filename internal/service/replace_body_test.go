package service

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	uri "hop.top/cite/scheme"
	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	psteps "github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

const (
	rbSig    = "sig-regr-current"
	rbModel  = "rb-model"
	rbOther  = "rb-other"
	rbBodyV1 = "aardvark burrows in the savanna"
	rbBodyV2 = "pangolin scales in the forest"
)

// rbService is a service over a fresh store with two embedding models
// registered and the pipeline "regr" built from steps, with pruned the
// steps a missing capability left out of it.
func rbService(t *testing.T, steps []pipeline.PipelineStep, pruned ...pipeline.PrunedStep) (*Service, storage.StorageDriver) {
	t.Helper()
	ctx := context.Background()
	driver := storageutil.NewTestDriver(t)
	reg, err := registry.ForDriver(driver)
	require.NoError(t, err)
	for _, m := range []registry.Model{
		{ModelID: rbModel, Provider: "fixture", Dimension: 3, ConfigJSON: "{}"},
		{ModelID: rbOther, Provider: "fixture", Dimension: 3, ConfigJSON: "{}"},
	} {
		require.NoError(t, reg.Register(ctx, m, m.ModelID == rbModel))
		require.NoError(t, driver.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)))
	}
	// The signed entries cover the configured steps, pruned ones too, and
	// the configured llm model when a step needing one was pruned.
	var entries []string
	for _, st := range steps {
		entries = append(entries, st.Name()+"@1")
	}
	for _, pr := range pruned {
		entries = append(entries, pr.Name+"@1")
		if pr.Generative() == pipeline.ResourceLLM && !slices.Contains(entries, "llm=fixture/m") {
			entries = append(entries, "llm=fixture/m")
		}
	}
	pipes := pipeline.DefaultRegistry()
	pipes.Upsert("regr", &pipeline.Pipeline{PipelineName: "regr", Steps: steps, Pruned: pruned, Signature: rbSig, Entries: entries})
	return New(driver, jobs.NewQueue(driver.Jobs()), pipes, search.NewEngine(driver), "", nil), driver
}

// rbTagger is a step that needs no provider: it tags the body by its
// first word, as a heuristic tagger would.
func rbTagger() pipeline.PipelineStep {
	return funcStep{"tagger", []string{"Tags"}, func(d *storage.KnowledgeObject) {
		var first string
		_, _ = fmt.Sscan(d.RawContent, &first)
		d.Tags = append(d.Tags, storage.Tag{Label: first, Source: "auto", Weight: 0.5})
	}}
}

// funcStep is a step that runs fn and declares it produces produces.
type funcStep struct {
	name     string
	produces []string
	fn       func(*storage.KnowledgeObject)
}

func (s funcStep) Name() string { return s.name }
func (s funcStep) Contract() pipeline.StepContract {
	return pipeline.StepContract{Produces: s.produces}
}
func (s funcStep) Run(_ context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	s.fn(d)
	return d, nil
}

// llmPruned are the generative steps a build without an LLM leaves out.
var llmPruned = []pipeline.PrunedStep{
	{Name: "summarizer", Resources: []string{pipeline.ResourceLLM}},
	{Name: "structured_metadata", Resources: []string{pipeline.ResourceLLM}},
	{Name: "graph_extractor", Resources: []string{pipeline.ResourceLLM}},
	{Name: "entity_extractor", Resources: []string{pipeline.ResourceLLM}},
}

// rbSeed stores a derived object under source key key: everything an LLM
// pipeline derived from rbBodyV1 (summary, sections, decisions, tasks, LLM
// and auto tags, an extracted mention, structured metadata, step-stamped
// graph nodes and edges, vectors under two models) beside what no step
// derives (the user's tags and mention, the caller's data, the ambient
// envelope, the note).
func rbSeed(t *testing.T, driver storage.StorageDriver, id, key string) *storage.KnowledgeObject {
	t.Helper()
	ctx := ownerCtx()
	userM := mentions.ParseSlice([]string{"@user.one"})[0]
	autoM := mentions.ParseSlice([]string{"@v1.extracted"})[0]
	mentionNode := storage.NewNodeID(id, storage.NodeTypeEntityMention, 1)
	conceptNode := storage.NewNodeID(id, storage.NodeTypeSection, 0)
	obj := &storage.KnowledgeObject{
		ID: id, Type: "text", RawContent: rbBodyV1, TextContent: rbBodyV1, Pipeline: "regr@v0",
		SourceKey: key, Status: storage.ObjectStatusActive, ContentType: "text/plain",
		ContentHash: storageutil.DraftContentHash(rbBodyV1, id, nil),
		CreatedAt:   regrNow, UpdatedAt: regrNow, ReinforcementCount: 1, InboxNote: "a note",
		Metadata: map[string]any{
			storageutil.MetadataDataKey:      map[string]any{"k": "v"},
			"ambient_source":                 "clipboard",
			"title":                          "v1 title",
			"enrichment.structured_metadata": map[string]any{"topic": "aardvarks"},
			"metadata_status":                "complete",
		},
		Summaries: []string{"v1 summary"},
		Sections:  []storage.Section{{Title: "v1 section"}},
		Decisions: []storage.Decision{{Title: "v1 decision"}},
		Tasks:     []storage.Task{{Title: "v1 task"}},
		Tags: []storage.Tag{
			{Label: "keep-me", Source: "user", Weight: 1}, {Label: "patched", Source: "manual", Weight: 1},
			{Label: "v1-llm", Source: "llm", Weight: 0.4}, {Label: "v1-auto", Source: "auto", Weight: 0.4},
		},
		Mentions: []uri.URI{userM, autoM},
		Graph: &storage.ObjectGraph{Stamped: true, Nodes: []storage.GraphNode{
			{
				ID: storage.NewNodeID(id, storage.NodeTypeEntityMention, 0), NodeType: storage.NodeTypeEntityMention,
				Label: userM.String(), Metadata: map[string]any{storage.ProvenanceSourceField: storage.MentionSourceMentions},
			},
			{
				ID: mentionNode, NodeType: storage.NodeTypeEntityMention, Label: autoM.String(),
				Metadata: map[string]any{storage.ProvenanceSourceField: storage.MentionSourceRawContent, storage.ProducedByKey: "entity_extractor"},
			},
			{ID: conceptNode, NodeType: storage.NodeTypeSection, Label: "aardvark ecology", Metadata: map[string]any{storage.ProducedByKey: "graph_extractor"}},
		}, Edges: []storage.GraphEdge{
			{ID: "e1", FromID: conceptNode, ToID: mentionNode, EdgeType: "relates_to", Metadata: map[string]any{storage.ProducedByKey: "graph_extractor"}},
		}},
	}
	require.NoError(t, driver.Objects().Create(ctx, obj))
	require.NoError(t, driver.Embeddings().Put(ctx, id, []storage.ObjectVector{
		{ModelID: rbModel, Vector: []float32{1, 0, 0}},
		{ModelID: rbOther, Vector: []float32{0, 1, 0}},
	}))
	got := regrGet(t, driver, id)
	return got
}

func vectorsOf(t *testing.T, driver storage.StorageDriver, id, model string) []storage.ObjectVector {
	t.Helper()
	vs, err := driver.Embeddings().Get(context.Background(), id, model)
	require.NoError(t, err)
	return vs
}

func missing(t *testing.T, driver storage.StorageDriver, model string) []string {
	t.Helper()
	ids, err := driver.Embeddings().ListMissing(context.Background(), model, "", 0)
	require.NoError(t, err)
	return ids
}

// requireNoV1Derived fails when anything derived from rbBodyV1 survived on
// got, and checks what no step derives stayed.
func requireNoV1Derived(t *testing.T, driver storage.StorageDriver, got *storage.KnowledgeObject) {
	t.Helper()
	assert.Equal(t, rbBodyV2, got.RawContent)
	assert.NotContains(t, got.TextContent, "aardvark")
	assert.Empty(t, got.Summaries, "v1 summary survived")
	assert.Empty(t, got.Sections, "v1 sections survived")
	assert.Empty(t, got.Decisions, "v1 decisions survived")
	assert.Empty(t, got.Tasks, "v1 tasks survived")
	assert.NotContains(t, labels(got.Tags), "v1-llm")
	assert.NotContains(t, labels(got.Tags), "v1-auto")
	assert.Subset(t, labels(got.Tags), []string{"keep-me", "patched"})
	assert.False(t, hasMention(got.Mentions, "@v1.extracted"), "v1 extracted mention survived")
	assert.True(t, hasMention(got.Mentions, "@user.one"), "the user's mention was lost")
	for _, k := range []string{"title", "enrichment.structured_metadata", "metadata_status"} {
		assert.NotContains(t, got.Metadata, k, "v1 step metadata survived")
	}
	assert.Equal(t, map[string]any{"k": "v"}, got.Metadata[storageutil.MetadataDataKey])
	assert.Equal(t, "clipboard", got.Metadata["ambient_source"])
	require.NotNil(t, got.Graph)
	for _, n := range got.Graph.Nodes {
		assert.NotEqual(t, "aardvark ecology", n.Label, "a graph node a step derived from v1 survived")
		assert.NotEqual(t, "entity_extractor", n.ProducedBy(), "an extracted mention node of v1 survived")
	}
	assert.Empty(t, got.Graph.Edges, "a graph edge a step derived from v1 survived")
	assert.Empty(t, vectorsOf(t, driver, got.ID, rbOther), "a v1 vector survived")
}

// A replaced body in a build without an LLM: the generative steps are
// pruned, and nothing they derived from the old body survives on the new
// one; the steps that can run derive the new body.
func TestReplaceBody_NoLLMLeavesNoV1Derived(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()}, llmPruned...)
	rbSeed(t, driver, "rb-1", "doc:1")

	out, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{
		Content: rbBodyV2, Pipeline: "regr", Submission: storageutil.Submission{Note: "v2 note"},
	})
	require.NoError(t, err)
	require.Equal(t, storageutil.BodyReplaced, out)

	got := regrGet(t, driver, "rb-1")
	requireNoV1Derived(t, driver, got)
	assert.Contains(t, labels(got.Tags), "pangolin", "the runnable steps derive the new body")
	assert.Equal(t, "v2 note", got.InboxNote)
	assert.Equal(t, 2, got.ReinforcementCount)
}

// A replaced body in a build without an embedding provider: no vector of
// the old body survives, under any model, and the backfill lists the object
// as missing so it computes the new body's.
func TestReplaceBody_NoEmbeddingDeletesV1Vectors(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()},
		pipeline.PrunedStep{Name: "embedding", Resources: []string{pipeline.ResourceEmbedding}})
	rbSeed(t, driver, "rb-1", "doc:1")
	require.NotContains(t, missing(t, driver, rbModel), "rb-1", "fixture: v1 has vectors")

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)

	assert.Empty(t, vectorsOf(t, driver, "rb-1", rbModel))
	assert.Empty(t, vectorsOf(t, driver, "rb-1", rbOther))
	assert.Contains(t, missing(t, driver, rbModel), "rb-1", "the backfill must compute the new body's vectors")
	assert.Contains(t, missing(t, driver, rbOther), "rb-1")
}

// With an embedding step, the new body's vector replaces the old one and
// a model the step does not write keeps no vector of the old body.
func TestReplaceBody_EmbeddingStepReplacesVectors(t *testing.T) {
	embed := funcStep{"embedding", []string{"Vectors"}, func(d *storage.KnowledgeObject) {
		d.Vectors = []storage.ObjectVector{{ModelID: rbModel, Vector: []float32{0, 0, 1}}}
	}}
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger(), embed})
	rbSeed(t, driver, "rb-1", "doc:1")

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)
	vs := vectorsOf(t, driver, "rb-1", rbModel)
	require.Len(t, vs, 1)
	assert.Equal(t, []float32{0, 0, 1}, vs[0].Vector)
	assert.Empty(t, vectorsOf(t, driver, "rb-1", rbOther))
}

// --raw: the old body's vectors are deleted and the backfill lists the
// object; everything derived is cleared; the object is stored as a fresh
// raw capture is (status raw, no pipeline), and its object.updated event
// names the fields that changed.
func TestReplaceBody_RawClearsVectorsAndDerived(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	rec := &payloadBus{}
	svc.Bus = rec
	rbSeed(t, driver, "rb-1", "doc:1")

	out, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Raw: true})
	require.NoError(t, err)
	require.Equal(t, storageutil.BodyReplaced, out)

	got := regrGet(t, driver, "rb-1")
	requireNoV1Derived(t, driver, got)
	assert.NotContains(t, labels(got.Tags), "pangolin", "a raw capture runs no step")
	assert.Equal(t, "raw", got.Status)
	assert.Empty(t, got.Pipeline)
	assert.Empty(t, vectorsOf(t, driver, "rb-1", rbModel))
	assert.Contains(t, missing(t, driver, rbModel), "rb-1")

	ev := rec.updated(t, "rb-1")
	for _, f := range []string{"raw_content", "text_content", "content_hash", "summaries", "sections", "decisions", "tasks", "tags", "mentions", "graph", "metadata", "pipeline", "status"} {
		assert.Contains(t, ev.Fields, f)
	}
}

// A raw replacement sets status raw only on an active or raw object; an
// archived, discarded or inbox object keeps its status (the body is
// still replaced), as a derived replacement keeps it.
func TestReplaceBody_RawKeepsNonActiveStatus(t *testing.T) {
	for _, tc := range []struct{ from, want string }{
		{"archived", "archived"},
		{"discarded", "discarded"},
		{"inbox", "inbox"},
		{storage.ObjectStatusActive, "raw"},
		{"raw", "raw"},
	} {
		t.Run(tc.from, func(t *testing.T) {
			svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
			obj := rbSeed(t, driver, "rb-1", "doc:1")
			obj.Status = tc.from
			require.NoError(t, driver.Objects().Update(ownerCtx(), obj))

			_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Raw: true})
			require.NoError(t, err)
			got := regrGet(t, driver, "rb-1")
			assert.Equal(t, tc.want, got.Status)
			assert.Equal(t, rbBodyV2, got.RawContent)
			assert.Empty(t, got.Pipeline)
		})
	}
}

// payloadBus keeps the object.updated payloads published.
type payloadBus struct {
	recordingBus
	payloads []events.ObjectUpdatedPayload
}

func (b *payloadBus) Publish(ctx context.Context, e kitbus.Event) error {
	b.mu.Lock()
	if p, ok := e.Payload.(events.ObjectUpdatedPayload); ok {
		b.payloads = append(b.payloads, p)
	}
	b.mu.Unlock()
	return b.recordingBus.Publish(ctx, e)
}

func (b *payloadBus) updated(t *testing.T, id string) events.ObjectUpdatedPayload {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, p := range b.payloads {
		if p.ObjectID == id {
			return p
		}
	}
	t.Fatalf("no object.updated for %s", id)
	return events.ObjectUpdatedPayload{}
}

// A derived replacement of a raw object stores it active, as an analysis
// of the body would.
func TestReplaceBody_DerivedOverRawIsActive(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	raw := &storage.KnowledgeObject{ID: "rb-raw", Type: "text", RawContent: rbBodyV1, Status: "raw", SourceKey: "doc:raw",
		CreatedAt: regrNow, UpdatedAt: regrNow, ContentHash: storageutil.ContentHash(rbBodyV1, "")}
	require.NoError(t, driver.Objects().Create(ownerCtx(), raw))

	_, err := svc.ReplaceBody(ownerCtx(), "rb-raw", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)
	got := regrGet(t, driver, "rb-raw")
	assert.Equal(t, storage.ObjectStatusActive, got.Status)
	assert.Equal(t, "regr@v0", got.Pipeline)
}

// A type detector's verdict on the new body is kept: the type is not
// forced back to the old body's.
func TestReplaceBody_KeepsTypeDetectedOnNewBody(t *testing.T) {
	detect := funcStep{"typedetector", []string{"Type", "Subtype"}, func(d *storage.KnowledgeObject) {
		d.Type, d.Subtype = "animal", "pangolin"
	}}
	svc, driver := rbService(t, []pipeline.PipelineStep{detect})
	rbSeed(t, driver, "rb-1", "doc:1")

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)
	got := regrGet(t, driver, "rb-1")
	assert.Equal(t, "animal", got.Type)
	assert.Equal(t, "pangolin", got.Subtype)
}

// rbNearDupSeed puts a near-duplicate marker on rb-1 naming other-object.
func rbNearDupSeed(t *testing.T, driver storage.StorageDriver) {
	t.Helper()
	regrSeed(t, driver, "other-object", "the other object's text")
	obj := rbSeed(t, driver, "rb-1", "doc:1")
	obj.Metadata[metaDuplicateOf] = "other-object"
	obj.Metadata[metaDuplicateKind] = string(DuplicateSimilar)
	obj.Metadata[metaDuplicateSimilarity] = 0.97
	require.NoError(t, driver.Objects().Update(ownerCtx(), obj))
}

// The near-duplicate marker the dedup step put on the old body is
// measured again on the new one: kept at the new similarity while still
// similar, dropped below the threshold, and dropped when nothing can
// measure it (it judged a body the object no longer holds).
func TestReplaceBody_RechecksNearDuplicateMarker(t *testing.T) {
	for _, c := range []struct {
		name string
		vec  []float32 // nil: no embedding step, nothing to measure
		kept bool
		sim  float64
	}{
		{"still similar", []float32{1, 0.1, 0}, true, 0.995037},
		{"no longer similar", []float32{0, 1, 0}, false, 0},
		{"unmeasurable", nil, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			idx := embeddingtest.NewMemStore()
			require.NoError(t, idx.EnsureIndex(ctx, storage.EmbeddingModelSpec{ModelID: ndModel, Provider: "ollama", Dimension: 3}))
			require.NoError(t, idx.Put(ctx, "other-object", []storage.ObjectVector{{ModelID: ndModel, Vector: []float32{1, 0, 0}}}))
			var steps []pipeline.PipelineStep
			if c.vec != nil {
				steps = append(steps, ndEmbed{pipeline.NewBaseContract(pipeline.StepContract{Produces: []string{"Vectors"}}), c.vec})
			}
			steps = append(steps, psteps.NewDedupStep(ndModels, idx, nil,
				config.DuplicatesConfig{CheckSimilar: true, SimilarityThreshold: 0.9, Policy: "warn"}))
			svc, driver := rbService(t, steps)
			rbNearDupSeed(t, driver)

			_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
			require.NoError(t, err)
			got := regrGet(t, driver, "rb-1")
			if !c.kept {
				for _, k := range []string{metaDuplicateOf, metaDuplicateKind, metaDuplicateSimilarity} {
					assert.NotContains(t, got.Metadata, k)
				}
				return
			}
			assert.Equal(t, "other-object", got.Metadata[metaDuplicateOf])
			assert.InDelta(t, c.sim, got.Metadata[metaDuplicateSimilarity], 1e-5, "similarity not re-measured")
		})
	}
}

// --raw drops the near-duplicate marker: no dedup judges a raw capture,
// and the marker judged the old body.
func TestReplaceBody_RawDropsNearDuplicateMarker(t *testing.T) {
	svc, driver := rbService(t, nil)
	rbNearDupSeed(t, driver)

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Raw: true})
	require.NoError(t, err)
	got := regrGet(t, driver, "rb-1")
	for _, k := range []string{metaDuplicateOf, metaDuplicateKind, metaDuplicateSimilarity} {
		assert.NotContains(t, got.Metadata, k)
	}
}

// A content-hash marker the old body earned is cleared once the new body's
// hash is the object's own.
func TestReplaceBody_ClearsStaleHashMarker(t *testing.T) {
	for _, raw := range []bool{false, true} {
		t.Run(fmt.Sprintf("raw=%v", raw), func(t *testing.T) {
			svc, driver := rbService(t, nil)
			obj := rbSeed(t, driver, "rb-1", "doc:1")
			obj.Metadata[metaDuplicateOf] = "gone-object"
			obj.Metadata[metaDuplicateKind] = duplicateKindHash
			obj.ContentHash = ""
			require.NoError(t, driver.Objects().Update(ownerCtx(), obj))

			_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr", Raw: raw})
			require.NoError(t, err)
			got := regrGet(t, driver, "rb-1")
			assert.NotContains(t, got.Metadata, metaDuplicateOf)
			assert.NotContains(t, got.Metadata, metaDuplicateKind)
			assert.NotEmpty(t, got.ContentHash)
		})
	}
}

// injectStep runs inject between a run's load and its write, the first
// times times it runs.
func injectStep(times int, inject func()) pipeline.PipelineStep {
	n := 0
	return funcStep{"inject", nil, func(*storage.KnowledgeObject) {
		if n < times {
			n++
			inject()
		}
	}}
}

// A reanalysis that loaded the object before a body replacement landed
// must not write the old body back: it fails, retryable, and the
// replacement stands.
func TestReanalysisDoesNotUndoReplacedBody(t *testing.T) {
	var svc *Service
	steps := []pipeline.PipelineStep{injectStep(1, func() {
		_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Raw: true})
		require.NoError(t, err)
	})}
	svc, driver := rbService(t, steps)
	rbSeed(t, driver, "rb-1", "doc:1")

	_, _, err := svc.ReanalyzeObject(ownerCtx(), "rb-1")
	require.ErrorIs(t, err, storage.ErrObjectChanged)
	got := regrGet(t, driver, "rb-1")
	assert.Equal(t, rbBodyV2, got.RawContent, "the reanalysis wrote the old body back")
	assert.Equal(t, "raw", got.Status)
}

// Two re-submissions of one key racing: the one that writes last does not
// write the state it loaded over the other's; it loads the object again
// and applies itself to it. The other's note and reinforcement stay.
func TestReplaceBodyRetriesOnConcurrentReplace(t *testing.T) {
	var svc *Service
	steps := []pipeline.PipelineStep{injectStep(1, func() {
		_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{
			Content: "third body from the other worker", Raw: true, Submission: storageutil.Submission{Note: "from B"},
		})
		require.NoError(t, err)
	}), rbTagger()}
	svc, driver := rbService(t, steps)
	rbSeed(t, driver, "rb-1", "doc:1")

	out, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.NoError(t, err)
	require.Equal(t, storageutil.BodyReplaced, out)
	got := regrGet(t, driver, "rb-1")
	assert.Equal(t, rbBodyV2, got.RawContent)
	assert.Equal(t, "from B", got.InboxNote, "the other re-submission's note was overwritten by a stale load")
	assert.Equal(t, 3, got.ReinforcementCount, "both re-submissions count")
	assert.Equal(t, storage.ObjectStatusActive, got.Status)
	assert.Contains(t, labels(got.Tags), "pangolin")
}

// A replacement that keeps losing to other writes gives up, retryable,
// after replaceBodyAttempts loads.
func TestReplaceBodyGivesUpAfterAttempts(t *testing.T) {
	var svc *Service
	n := 0
	steps := []pipeline.PipelineStep{injectStep(100, func() {
		n++
		_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: fmt.Sprintf("other body %d", n), Raw: true})
		require.NoError(t, err)
	})}
	svc, driver := rbService(t, steps)
	rbSeed(t, driver, "rb-1", "doc:1")

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
	require.ErrorIs(t, err, storage.ErrObjectChanged)
	assert.Equal(t, replaceBodyAttempts, n)
	assert.Equal(t, fmt.Sprintf("other body %d", n), regrGet(t, driver, "rb-1").RawContent)
}

// A pipeline that fetches its content, stages a container's items or reads
// the source file does not derive the object from the submitted content:
// no body replacement, nothing written, the caller runs the pipeline.
func TestReplaceBody_NotABodyForFetchContainerSourcePipelines(t *testing.T) {
	for _, step := range []string{"url_fetcher", "feed_fetcher", "batch_enqueuer", "item_enqueuer", "email_enqueuer", "pdf_extractor"} {
		t.Run(step, func(t *testing.T) {
			svc, driver := rbService(t, []pipeline.PipelineStep{funcStep{step, nil, func(*storage.KnowledgeObject) {}}})
			before := rbSeed(t, driver, "rb-1", "doc:1")

			out, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr"})
			require.NoError(t, err)
			assert.Equal(t, storageutil.NotABody, out)
			after := regrGet(t, driver, "rb-1")
			assert.Equal(t, before.ChangeSeq, after.ChangeSeq, "a NotABody re-submission wrote the object")
		})
	}
}

// The stored pipeline decides when the submission names none.
func TestReplaceBody_NotABodyByStoredPipeline(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{funcStep{"url_fetcher", nil, func(*storage.KnowledgeObject) {}}})
	rbSeed(t, driver, "rb-1", "doc:1")
	out, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2})
	require.NoError(t, err)
	assert.Equal(t, storageutil.NotABody, out)
}

// An encrypted object's body is never replaced. The same plaintext again
// (and a body that cannot be decrypted to compare) keeps the body: the
// note is applied, sealed. A body that decrypts to other content is
// refused. Without the key the note cannot be sealed: the submission is
// refused rather than write it in clear.
func TestReplaceBody_EncryptedBodyNeverReplaced(t *testing.T) {
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	svc, drv := newEncryptTestService(t, kp)
	ctx := ownerCtx()
	const secret = "confidential board notes v1"
	id, err := svc.Analyze(ctx, AnalyzeRequest{Content: secret, Type: "text", Raw: true, Encrypt: true, SourceKey: "enc:1"})
	require.NoError(t, err)
	stored, err := drv.Objects().Get(ctx, id)
	require.NoError(t, err)
	require.True(t, stored.Encrypted)
	require.NotEqual(t, secret, stored.RawContent, "fixture: the body is stored sealed")

	// The same plaintext with a new note: the note lands sealed, the body
	// stays.
	id2, err := svc.Analyze(ctx, AnalyzeRequest{Content: secret, Type: "text", Raw: true, SourceKey: "enc:1", Note: "new note"})
	require.NoError(t, err)
	require.Equal(t, id, id2)
	got, err := drv.Objects().Get(ctx, id)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(got.InboxNote, keys.FieldCiphertextPrefix), "note not sealed: %q", got.InboxNote)
	assert.Equal(t, stored.RawContent, got.RawContent)
	assert.True(t, got.Encrypted)
	opened := *got
	require.NoError(t, svc.DecryptObject(ctx, &opened))
	assert.Equal(t, "new note", opened.InboxNote)

	// Another body: refused, nothing written.
	_, err = svc.Analyze(ctx, AnalyzeRequest{Content: "confidential board notes v2", Type: "text", Raw: true, SourceKey: "enc:1"})
	require.ErrorIs(t, err, upgrade.ErrCannotReanalyze)
	got2, err := drv.Objects().Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, got.ChangeSeq, got2.ChangeSeq)

	// Without the key nothing can be compared and no note sealed: a
	// submission without a note keeps the body and applies the rest; one
	// with a note is refused, nothing written.
	noKey := NewWithOptions(drv, nil, nil, nil, "", nil, nil, config.Config{})
	_, err = noKey.Analyze(ctx, AnalyzeRequest{Content: "anything else", Type: "text", Raw: true, SourceKey: "enc:1", Hints: []string{"keyless"}})
	require.NoError(t, err)
	got3, err := drv.Objects().Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, got.InboxNote, got3.InboxNote)
	assert.Equal(t, stored.RawContent, got3.RawContent)
	_, err = noKey.Analyze(ctx, AnalyzeRequest{Content: "anything else", Type: "text", Raw: true, SourceKey: "enc:1", Note: "keyless note"})
	require.ErrorIs(t, err, keys.ErrUnavailable)
	got4, err := drv.Objects().Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, got3.ChangeSeq, got4.ChangeSeq)
	assert.NotContains(t, got4.InboxNote, "keyless note")
}

// An object that keeps a captured binary original refuses a text body.
func TestReplaceBody_RefusesObjectWithOriginal(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	obj := &storage.KnowledgeObject{ID: "rb-orig", Type: "image", RawContent: "ocr text", Pipeline: "regr@v0", SourceKey: "doc:orig",
		Status: storage.ObjectStatusActive, CreatedAt: regrNow, UpdatedAt: regrNow}
	require.NoError(t, blob.AttachOriginal(obj, blob.Original{Key: "orig-key", ContentType: "image/png"}, ""))
	require.NoError(t, driver.Objects().Create(ownerCtx(), obj))

	for _, raw := range []bool{false, true} {
		_, err := svc.ReplaceBody(ownerCtx(), "rb-orig", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr", Raw: raw})
		require.ErrorIs(t, err, upgrade.ErrCannotReanalyze, "raw=%v", raw)
	}
	assert.Equal(t, "ocr text", regrGet(t, driver, "rb-orig").RawContent)
}

// --no-fanout reaches the replacement: no fan-out runs after the write
// (the entity side of the mention edges is not written), while a
// replacement without it fans out.
func TestReplaceBody_NoFanOutSkipsFanOut(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	svc.Cfg.FanOut = config.FanOutConfig{Enabled: true, Entities: true}
	rbSeed(t, driver, "rb-1", "doc:1")
	rbSeed(t, driver, "rb-2", "doc:2")
	reverse := func(id string) int {
		es, err := driver.Edges().ListTo(ownerCtx(), storage.EdgeEndpointObject, id)
		require.NoError(t, err)
		n := 0
		for _, e := range es {
			if e.EdgeType == storage.EdgeTypeMentionedIn {
				n++
			}
		}
		return n
	}

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr", NoFanOut: true})
	require.NoError(t, err)
	_, err = svc.ReplaceBody(ownerCtx(), "rb-2", storageutil.BodyReplacement{Content: rbBodyV2 + " too", Pipeline: "regr"})
	require.NoError(t, err)
	assert.Positive(t, reverse("rb-2"), "fixture: a replacement fans out")
	assert.Zero(t, reverse("rb-1"), "fan-out ran on a --no-fanout replacement")
}

// The ambient context of the submission lands on the replaced object.
func TestReplaceBody_AppliesAmbient(t *testing.T) {
	for _, raw := range []bool{false, true} {
		t.Run(fmt.Sprintf("raw=%v", raw), func(t *testing.T) {
			svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
			rbSeed(t, driver, "rb-1", "doc:1")
			_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{
				Content: rbBodyV2, Pipeline: "regr", Raw: raw,
				Ambient: &storage.AmbientContext{Source: "screen", Fingerprint: "fp-2", SessionID: "sess-2"},
			})
			require.NoError(t, err)
			got := regrGet(t, driver, "rb-1")
			assert.Equal(t, "screen", got.Metadata["ambient_source"])
			assert.Equal(t, "fp-2", got.Metadata["fingerprint"])
			assert.Equal(t, "sess-2", got.SessionID)
		})
	}
}

// assignContentHash clears a content-hash marker once the hash it is given
// is no other object's: the draft takes the hash, the marker of the
// collision that no longer exists goes.
func TestAssignContentHash_ClearsStaleHashMarker(t *testing.T) {
	svc, driver := rbService(t, nil)
	rbSeed(t, driver, "rb-1", "doc:1")
	draft := regrGet(t, driver, "rb-1")
	draft.Metadata[metaDuplicateOf] = "gone-object"
	draft.Metadata[metaDuplicateKind] = duplicateKindHash
	draft.ContentHash = ""

	require.NoError(t, svc.assignContentHash(ownerCtx(), draft, "fresh-hash"))
	assert.Equal(t, "fresh-hash", draft.ContentHash)
	assert.NotContains(t, draft.Metadata, metaDuplicateOf)
	assert.NotContains(t, draft.Metadata, metaDuplicateKind)

	// A similarity marker is not the hash's to clear.
	draft.Metadata[metaDuplicateOf] = "other-object"
	draft.Metadata[metaDuplicateKind] = string(DuplicateSimilar)
	require.NoError(t, svc.assignContentHash(ownerCtx(), draft, "fresh-hash"))
	assert.Equal(t, "other-object", draft.Metadata[metaDuplicateOf])
}

// derivationSig reads object id's stored derivation signature.
func derivationSig(t *testing.T, driver storage.StorageDriver, id string) string {
	t.Helper()
	db, ok := driver.(interface{ DB() *sql.DB })
	require.True(t, ok)
	var sig string
	require.NoError(t, db.DB().QueryRow(`SELECT derivation_sig FROM objects WHERE id = ?`, id).Scan(&sig))
	return sig
}

// A replaced body was derived by the current pipeline: the object carries
// its signature, so the re-derive job does not run it again. A raw
// replacement derived nothing: the signature is cleared.
func TestReplaceBody_StampsDerivationSignature(t *testing.T) {
	for _, c := range []struct {
		raw  bool
		want string
	}{{false, rbSig}, {true, ""}} {
		t.Run(fmt.Sprintf("raw=%v", c.raw), func(t *testing.T) {
			svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
			rbSeed(t, driver, "rb-1", "doc:1")
			require.NoError(t, driver.Objects().(storage.DerivationStore).StampDerivation(ownerCtx(), "rb-1", "sig-of-an-old-pipeline"))

			_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "regr", Raw: c.raw})
			require.NoError(t, err)
			assert.Equal(t, c.want, derivationSig(t, driver, "rb-1"))
		})
	}
}

// A pipeline with no signature cannot tell what derived the new body: the
// old body's signature must not stay on it. It is cleared, so the
// re-derive job takes the object up.
func TestReplaceBody_UnsignedPipelineClearsOldSignature(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	svc.Pipes.(interface {
		Upsert(string, *pipeline.Pipeline)
	}).Upsert("nosig", &pipeline.Pipeline{PipelineName: "nosig", Steps: []pipeline.PipelineStep{rbTagger()}})
	rbSeed(t, driver, "rb-1", "doc:1")
	require.NoError(t, driver.Objects().(storage.DerivationStore).StampDerivation(ownerCtx(), "rb-1", "sig-of-an-old-pipeline"))

	_, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{Content: rbBodyV2, Pipeline: "nosig"})
	require.NoError(t, err)
	assert.Equal(t, "", derivationSig(t, driver, "rb-1"))
}

// Binary content under a raw re-submission is never a replacement: the
// text body and what was derived from it stay, the submission applies.
func TestReplaceBody_RawBinaryKeepsBody(t *testing.T) {
	svc, driver := rbService(t, []pipeline.PipelineStep{rbTagger()})
	before := rbSeed(t, driver, "rb-1", "doc:1")
	png := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"

	out, err := svc.ReplaceBody(ownerCtx(), "rb-1", storageutil.BodyReplacement{
		Content: png, Raw: true, Submission: storageutil.Submission{Note: "bin note"},
	})
	require.NoError(t, err)
	assert.Equal(t, storageutil.BodyKept, out)
	got, err := driver.Objects().Get(ownerCtx(), "rb-1")
	require.NoError(t, err)
	assert.Equal(t, rbBodyV1, got.RawContent)
	assert.Equal(t, before.TextContent, got.TextContent)
	assert.Equal(t, before.Summaries, got.Summaries)
	assert.Equal(t, before.Status, got.Status)
	assert.Equal(t, before.Pipeline, got.Pipeline)
	assert.Equal(t, "bin note", got.InboxNote)
}
