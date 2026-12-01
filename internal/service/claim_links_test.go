package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func linkObject(id, typ, lang, prop, asOf string) *storage.KnowledgeObject {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	nid := id + "/claim/0"
	quote := prop + "."
	return &storage.KnowledgeObject{
		ID: id, Type: typ, Status: storage.ObjectStatusActive, Pipeline: "text.long", RawContent: quote, ContentHash: "h-" + id,
		CreatedAt: now, UpdatedAt: now,
		Graph: &storage.ObjectGraph{Stamped: true, Nodes: []storage.GraphNode{{
			ID: nid, NodeType: storage.NodeTypeClaim, Label: prop, Content: quote,
			Metadata: map[string]any{
				storage.ClaimMetaQuoteStart: 0, storage.ClaimMetaQuoteEnd: len([]rune(quote)), storage.ClaimMetaLang: lang,
				storage.ClaimMetaAsOf: asOf, storage.ClaimMetaStableKey: "k-" + id, storage.ProducedByKey: "claim_extractor",
			},
		}}},
	}
}

func claimEdge(id, from, typ, to string) *storage.Edge {
	return &storage.Edge{
		ID: id, FromType: "claim", FromID: from, ToType: "claim", ToID: to, EdgeType: typ, Weight: 0.8,
		Metadata: map[string]any{
			claimlink.MetaReason: "r", claimlink.MetaDetectedBy: claimlink.DetectedBy, claimlink.MetaModel: "m",
			claimlink.MetaDetectedAt: "2026-12-01T09:00:00Z", claimlink.MetaOrderUnknown: true,
		},
		CreatedAt: time.Now(),
	}
}

func TestClaimLinks_ListedWithBothClaimsAndHiddenWithEitherObject(t *testing.T) {
	svc := newRealEnv(t).svc
	ctx := ownerCtx()
	for _, o := range []*storage.KnowledgeObject{
		linkObject("clk-fr", "note", "fr", "Le prix baisse", "2020"),
		linkObject("clk-en", "note", "en", "The price falls", "2021"),
		linkObject("clk-priv", "doc", "en", "The price is secret", "2021"),
	} {
		require.NoError(t, svc.store.Objects().Create(ctx, o))
	}
	for _, e := range []*storage.Edge{
		claimEdge("l1", "clk-en/claim/0", "contradicts", "clk-fr/claim/0"),
		claimEdge("l1i", "clk-fr/claim/0", "contradicted-by", "clk-en/claim/0"),
		claimEdge("l2", "clk-fr/claim/0", "complements", "clk-priv/claim/0"),
		claimEdge("l3", "clk-fr/claim/0", "judged", "clk-priv/claim/0"),
	} {
		require.NoError(t, svc.store.Edges().Create(ctx, e))
	}

	got, err := svc.ClaimLinks(ctx, ClaimLinkFilter{ObjectID: "clk-fr"})
	require.NoError(t, err)
	require.Len(t, got, 2, "the inverse and the judged marker are not links of their own")
	byType := map[string]ClaimLinkView{}
	for _, l := range got {
		byType[l.Type] = l
	}
	c := byType["contradicts"]
	assert.Equal(t, "The price falls", c.From.Proposition)
	assert.Equal(t, "Le prix baisse", c.To.Proposition)
	assert.True(t, c.OrderUnknown)
	assert.Equal(t, claimlink.DetectedBy, c.DetectedBy)
	assert.Equal(t, 0.8, c.Confidence)

	byClaim, err := svc.ClaimLinks(ctx, ClaimLinkFilter{ClaimID: "clk-en/claim/0"})
	require.NoError(t, err)
	assert.Len(t, byClaim, 1)
	onlyComp, err := svc.ClaimLinks(ctx, ClaimLinkFilter{ObjectID: "clk-fr", Type: "complements"})
	require.NoError(t, err)
	assert.Len(t, onlyComp, 1)

	// A viewer who sees notes only never sees the link to the doc, nor
	// the doc's claim; the link between two notes stays.
	viewer := sharing.WithViewer(context.Background(), shareViewer(t, "content", "graph"))
	seen, err := svc.ClaimLinks(viewer, ClaimLinkFilter{ObjectID: "clk-fr"})
	require.NoError(t, err)
	require.Len(t, seen, 1)
	assert.Equal(t, "contradicts", seen[0].Type)
	_, err = svc.ClaimLinks(viewer, ClaimLinkFilter{ObjectID: "clk-priv"})
	assert.ErrorIs(t, err, storage.ErrNotFound, "a hidden object has no links to show")

	_, err = svc.ClaimLinks(ctx, ClaimLinkFilter{ObjectID: "clk-fr", Type: "bogus"})
	assert.ErrorIs(t, err, ErrInvalidClaimQuery)
	_, err = svc.ClaimLinks(ctx, ClaimLinkFilter{})
	assert.ErrorIs(t, err, ErrInvalidClaimQuery)
	_, err = svc.ClaimLinks(ctx, ClaimLinkFilter{ClaimID: "clk-fr/section/0"})
	assert.ErrorIs(t, err, ErrInvalidClaimQuery)
	_, err = svc.ClaimLinks(ctx, ClaimLinkFilter{ObjectID: "nobody"})
	assert.ErrorIs(t, err, storage.ErrNotFound)

	// Deleting an object deletes the links of its claims.
	require.NoError(t, svc.store.Edges().DeleteByObject(ctx, "clk-en"))
	left, err := svc.ClaimLinks(ctx, ClaimLinkFilter{ObjectID: "clk-fr"})
	require.NoError(t, err)
	assert.Len(t, left, 1, "only the link to the doc is left")
}

func TestClaimLinks_ReanalysisQueuesTheJobOnlyWhenTheInstanceRunsIt(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprintf("jobs=%v", enabled), func(t *testing.T) {
			e := newRealEnv(t)
			e.llm.answer(promptClaims, claimReply(map[string]any{"proposition": "The ledger lives in SQLite", "quote": claimDecided, "kind": "decision"}))
			o := e.ingest(t, "text.long", "test", llmDoc)
			if enabled {
				WithClaimLinkJobs()(e.svc)
			}
			_, _, err := e.svc.ReanalyzeObject(ownerCtx(), o.ID)
			require.NoError(t, err)
			queued, _, err := e.svc.Queue.List(ownerCtx(), storage.JobFilter{Type: jobs.ClaimLinkJobType})
			require.NoError(t, err)
			if enabled {
				require.Len(t, queued, 1)
				assert.Contains(t, queued[0].Payload, o.ID)
			} else {
				assert.Empty(t, queued)
			}
		})
	}
}
