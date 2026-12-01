package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// namesLLM answers every entity prompt with a fixed structured reply.
type namesLLM struct{ reply string }

func (namesLLM) Name() string { return "names" }
func (l namesLLM) Generate(context.Context, string) (string, error) {
	return l.reply, nil
}

const (
	frDoc = "Le gouvernement a annoncé que la visite en Allemagne aura lieu pour les équipes qui ont besoin de ces accords, dans le cadre du projet que nous avons préparé."
	enDoc = "The government said that the visit to Germany will take place for the teams that need these agreements, as part of the project that we have prepared."
)

func ingestNamed(t *testing.T, svc *Service, id, text, reply string) string {
	t.Helper()
	pipes := pipeline.NewRegistry()
	name := "test.labels-" + id
	pipes.Register(name, &pipeline.Pipeline{
		PipelineName: name,
		Steps: []pipeline.PipelineStep{
			steps.NewDocLanguage(),
			steps.NewEntityExtractorWithLLM(namesLLM{reply}),
			steps.NewEntityResolver(),
		},
	})
	now := time.Now().Truncate(time.Second)
	return runIngest(t, svc, pipes, &storage.Job{
		ID: "job-" + id, Type: "ingest:text", Status: storage.JobPending, Payload: text, Pipeline: name,
		Source: "test-" + id, MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
	})
}

// A French and an English document that name the same country (a place,
// whatever namespace the model wrote, since its type is "country"): the
// labels land on the entities with the language and the source object,
// the French placeholder redirects to the entity that already carries its
// name, and neither slug nor edge moves (ADR-087 section 2).
func TestIngestRecordsLabelsAndMergesExactNames(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	require.NoError(t, svc.store.Entities().Upsert(ctx, &storage.Entity{
		Slug: "place/germany", Title: "Germany", Namespace: "place", Aliases: []string{"Allemagne"},
		ContentStatus: storage.ContentStatusFull, CreatedAt: time.Now().Add(-time.Hour), UpdatedAt: time.Now(),
	}))

	// The French reply files the country under concept; its type settles it
	// in place, where the entity that already carries the name lives.
	frID := ingestNamed(t, svc, "fr", frDoc, `[{"ns":"concept","name":"Allemagne","type":"country"}]`)
	ingestNamed(t, svc, "en", enDoc, `[{"ns":"place","name":"Germany","type":"country"}]`)

	fr, err := svc.GetEntity(ctx, "place/allemagne")
	require.NoError(t, err)
	assert.Equal(t, "place/germany", fr.MergedInto, "the French placeholder redirects to germany")
	labels, err := svc.store.Entities().Labels(ctx, "place/germany")
	require.NoError(t, err)
	var got []string
	for _, l := range labels {
		if l.SourceObjectID != "" {
			assert.Equal(t, "place/germany", l.Canonical)
			assert.NotEmpty(t, l.SourceObjectID, "a label carries its source object")
			got = append(got, l.Lang+"|"+l.Label)
		}
	}
	assert.ElementsMatch(t, []string{"fr|Allemagne", "en|Germany"}, got)

	// The edge of the French document still names the placeholder's slug.
	obj, err := svc.store.Objects().Get(ctx, frID)
	require.NoError(t, err)
	edges, err := svc.store.Edges().ListFrom(ctx, "object", frID)
	require.NoError(t, err)
	require.Len(t, edgesByTarget(edges, storage.EdgeTypeMentions)["ctxt://entity/place/allemagne"], 1, "the mention edge is not rewritten")
	assert.Equal(t, "fr", obj.Metadata[steps.MetaDocLanguage], "doc_language is stored")
}

// An unmerge holds: the next mention of the same name does not join the
// pair again.
func TestIngestDoesNotRejoinASplitPair(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	require.NoError(t, svc.store.Entities().Upsert(ctx, &storage.Entity{
		Slug: "concept/germany", Title: "Germany", Namespace: "concept", Aliases: []string{"Allemagne"},
		ContentStatus: storage.ContentStatusFull, CreatedAt: time.Now().Add(-time.Hour), UpdatedAt: time.Now(),
	}))
	ingestNamed(t, svc, "fr1", frDoc, `[{"ns":"concept","name":"Allemagne"}]`)
	require.NoError(t, svc.store.Entities().Unmerge(ctx, "concept/allemagne"))

	ingestNamed(t, svc, "fr2", frDoc+" Encore.", `[{"ns":"concept","name":"Allemagne"}]`)
	e, err := svc.GetEntity(ctx, "concept/allemagne")
	require.NoError(t, err)
	assert.Empty(t, e.MergedInto, "the operator's split holds")
}

// A step that adds mentions to a stored object (reprocess, re-derivation)
// persists the labels of its entity_mention nodes as the worker does.
func TestPersistMentionEdgesRecordsLabels(t *testing.T) {
	svc := newFanOutService(t)
	ctx := ownerCtx()
	obj := &storage.KnowledgeObject{
		ID: "obj-labels", Type: "text", RawContent: frDoc,
		Mentions: mentionURIs("concept/allemagne"),
		Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{{
			ID: "obj-labels/entity_mention/0", NodeType: storage.NodeTypeEntityMention, Label: "ctxt://entity/concept/allemagne",
			Metadata: map[string]any{
				storage.ProvenanceSourceField: storage.MentionSourceRawContent,
				storage.MentionMetaLabel:      "Allemagne", storage.MentionMetaLabelLang: "fr",
			},
		}}},
	}
	require.NoError(t, svc.store.Objects().Create(ctx, obj))
	require.NoError(t, svc.PersistMentionEdges(ctx, obj))

	labels, err := svc.store.Entities().Labels(ctx, "concept/allemagne")
	require.NoError(t, err)
	var fr []string
	for _, l := range labels {
		if l.Lang == "fr" {
			assert.Equal(t, "obj-labels", l.SourceObjectID)
			fr = append(fr, l.Label)
		}
	}
	assert.Equal(t, []string{"Allemagne"}, fr)
}
