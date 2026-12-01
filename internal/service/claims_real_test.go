package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	promptClaims = "Extract the factual claims"
	claimDecided = "We decided to keep the ledger in SQLite because the rangers work offline for most of the season and need a single file."
	claimTracks  = "The numbat project tracks sightings near the dryandra woodland and records each one in a ledger kept by the rangers every week."
)

func claimReply(items ...map[string]any) string {
	b, _ := json.Marshal(items)
	return string(b)
}

// An object ingested through the built-in text.long pipeline carries the
// claims the model quoted, each the source at its offsets; a paraphrase is
// dropped; a re-derivation replaces them; deleting the object takes them
// and their index rows with it.
func TestClaims_ThroughThePipelineAndTheStore(t *testing.T) {
	e := newRealEnv(t)
	e.llm.answer(promptClaims, claimReply(
		map[string]any{"proposition": "The ledger lives in SQLite", "quote": claimDecided, "kind": "decision"},
		map[string]any{"proposition": "Sightings are logged weekly", "quote": claimTracks, "kind": "fact"},
		map[string]any{"proposition": "A paraphrase", "quote": "The rangers keep the ledger in SQLite since they are offline."},
	))
	o := e.ingest(t, "text.long", "test", llmDoc)

	got := e.get(t, o.ID)
	cs := got.Claims()
	require.Len(t, cs, 2, "the paraphrase is dropped")
	for _, c := range cs {
		assert.True(t, c.Verify(got.RawContent), "claim %s: quote is not the source at [%d,%d)", c.ID, c.QuoteStart, c.QuoteEnd)
		assert.Equal(t, "en", c.Lang)
	}
	assert.Equal(t, storage.ClaimKindDecision, cs[0].Kind)
	assert.Equal(t, "claim_extractor", got.Graph.Nodes[nodeIndex(t, got, cs[0].ID)].ProducedBy())

	listed, err := e.svc.Claims(ownerCtx(), ClaimFilter{})
	require.NoError(t, err)
	assert.Len(t, listed, 2)
	byKind, err := e.svc.Claims(ownerCtx(), ClaimFilter{Kind: "decision", Lang: "en"})
	require.NoError(t, err)
	require.Len(t, byKind, 1)
	require.NotNil(t, byKind[0].SourceVerified)
	assert.True(t, *byKind[0].SourceVerified)
	_, err = e.svc.Claims(ownerCtx(), ClaimFilter{Kind: "gossip"})
	assert.ErrorIs(t, err, ErrInvalidClaimQuery)

	// Re-derivation: a different answer replaces the claims, and the one
	// statement that stays keeps its stable key.
	keyBefore := cs[0].StableKey
	e.llm.mu.Lock()
	e.llm.replies = nil
	e.llm.mu.Unlock()
	e.llm.answer(promptClaims, claimReply(map[string]any{"proposition": "Same statement", "quote": claimDecided}))
	_, _, err = e.svc.ReanalyzeObject(ownerCtx(), o.ID)
	require.NoError(t, err)
	after := e.get(t, o.ID).Claims()
	require.Len(t, after, 1, "the earlier run's claims are replaced, not added to")
	assert.Equal(t, keyBefore, after[0].StableKey)

	// Delete: the claims go with the object.
	require.NoError(t, e.driver.Objects().Delete(ownerCtx(), o.ID))
	gone, err := e.svc.Claims(ownerCtx(), ClaimFilter{})
	require.NoError(t, err)
	assert.Empty(t, gone)
	_, err = e.svc.Claim(ownerCtx(), o.ID+"/claim/0")
	assert.ErrorIs(t, err, storage.ErrNotFound)
}

func nodeIndex(t *testing.T, o *storage.KnowledgeObject, id string) int {
	t.Helper()
	for i, n := range o.Graph.Nodes {
		if n.ID == id {
			return i
		}
	}
	t.Fatalf("no node %s", id)
	return -1
}

// With no model the extractor adds nothing and records nothing.
func TestClaims_NoModelNoClaims(t *testing.T) {
	e := newRealEnv(t)
	e.llm.setMode("fail")
	o := e.get(t, e.ingest(t, "text.long", "test", llmDoc).ID)
	assert.Empty(t, o.Claims())
	_, truncated := o.Metadata[storage.MetaClaimsTruncated]
	assert.False(t, truncated)
}
