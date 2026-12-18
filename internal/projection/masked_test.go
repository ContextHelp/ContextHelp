package projection_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ideacrafterslabs/ctxt/internal/pii"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The masked projection replaces every detected email, phone number and
// IP address by its category, so none is a search term of the masked
// index, and keeps the values apart per category: a viewer whose policy
// leaves a category unmasked matches those.
func TestProjectIndex_MaskedReplacesPIISpans(t *testing.T) {
	text := "kickoff: write sam.rivera@acme.com, call +1 415 555 0134, host 203.0.113.7."
	ko := &storage.KnowledgeObject{ID: "n1", Type: "note", RawContent: text, TextContent: text}
	idx := projection.ProjectIndex(ko)

	assert.Contains(t, idx.FTSBody, "sam.rivera@acme.com", "the raw index keeps the values")
	for _, raw := range []string{"sam.rivera", "acme.com", "415 555 0134", "203.0.113.7"} {
		assert.NotContains(t, idx.MaskedFTSBody, raw)
		assert.NotContains(t, idx.MaskedEmbeddingText, raw)
	}
	assert.Contains(t, idx.MaskedFTSBody, "[email]")
	assert.Contains(t, idx.MaskedFTSBody, "[phone]")
	assert.Contains(t, idx.MaskedFTSBody, "[ip]")
	assert.Contains(t, idx.MaskedEmbeddingText, "kickoff: write [email], call [phone], host [ip].")
	assert.Equal(t, map[string]string{
		pii.Email: "sam.rivera@acme.com",
		pii.Phone: "+1 415 555 0134",
		pii.IP:    "203.0.113.7",
	}, idx.MaskedPII)
	assert.Equal(t, idx.MaskedEmbeddingText, projection.MaskedEmbeddingText(ko))
}

// A contact's searchable minimum is masked the same way: an email in
// its role is no search term of the masked index.
func TestProjectIndex_ContactMinimumMasksPII(t *testing.T) {
	ko := &storage.KnowledgeObject{ID: "c1", Type: projection.TypeContact, Metadata: map[string]any{
		"name": "Dana", "role": "Ops, desk +442079460958", "org": "Globex, mail dana@globex.example",
	}}
	idx := projection.ProjectIndex(ko)
	assert.NotContains(t, idx.MaskedFTSBody, "dana@globex.example")
	assert.NotContains(t, idx.MaskedFTSBody, "7946")
	assert.True(t, strings.HasPrefix(idx.MaskedFTSBody, "Dana | Ops, desk [phone] @ Globex, mail [email]"), idx.MaskedFTSBody)
	assert.Equal(t, "dana@globex.example", idx.MaskedPII[pii.Email])
	assert.Equal(t, "+442079460958", idx.MaskedPII[pii.Phone])
}

// Text without such values masks to the raw projection, with no values.
func TestProjectIndex_MaskedWithoutPIIIsTheRawProjection(t *testing.T) {
	ko := &storage.KnowledgeObject{ID: "n2", Type: "note", RawContent: "plain kickoff notes", TextContent: "plain kickoff notes"}
	idx := projection.ProjectIndex(ko)
	assert.Equal(t, idx.FTSBody, idx.MaskedFTSBody)
	assert.Equal(t, idx.EmbeddingText, idx.MaskedEmbeddingText)
	assert.Empty(t, idx.MaskedPII)
}
