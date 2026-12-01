package sharing_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const claimQuote = "hire two engineers before December"

// claimNote is a note whose graph holds a claim quoted from its text.
func claimNote() *storage.KnowledgeObject {
	o := noteObject()
	o.Pipeline = "text.long"
	o.Graph.Nodes = append(o.Graph.Nodes, storage.GraphNode{
		ID: "obj-note/claim/0", NodeType: storage.NodeTypeClaim, Label: "Two engineers are to be hired", Content: claimQuote, Order: 2,
		Metadata: map[string]any{storage.ClaimMetaQuoteStart: 20, storage.ClaimMetaQuoteEnd: 54, storage.ClaimMetaKind: "commitment"},
	})
	return o
}

// textLongWithClaims is the provenance of a note analysed with the real
// claim_extractor contract.
func textLongWithClaims(name string) ([]sharing.StepContract, bool) {
	if name != "text.long" {
		return nil, false
	}
	c := steps.NewClaimExtractor().Contract()
	return []sharing.StepContract{{Name: "claim_extractor", Requires: c.Requires, Produces: c.Produces}}, true
}

func graphHas(r sharing.Rendered, id string) bool {
	return r.Object.Graph != nil && r.Object.Graph.FindNode(id) != nil
}

// A claim is cut from the object's text: a viewer who is not shown the
// text is shown no claim, whatever else of the graph its policy projects.
func TestRenderClaimsFollowTheObjectsText(t *testing.T) {
	hidden := sharing.Render(viewerFor(t, notePolicy("graph", "title")), claimNote(), oneGrant, textLongWithClaims)
	assert.False(t, graphHas(hidden, "obj-note/claim/0"), "the quote is text the viewer is not shown")
	assert.Contains(t, withheldValues(hidden), claimQuote)

	shown := sharing.Render(viewerFor(t, notePolicy("graph", "content")), claimNote(), oneGrant, textLongWithClaims)
	require.True(t, graphHas(shown, "obj-note/claim/0"))
	got := shown.Object.Claims()
	require.Len(t, got, 1)
	assert.Equal(t, claimQuote, got[0].Quote)
}
