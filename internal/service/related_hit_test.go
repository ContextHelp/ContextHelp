package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A hit for anyone but the owner carries none of the owner-private
// fields, whatever the row it was built from still holds: no stance, no
// stance history, no highlight colour. The owner's hit keeps them.
func TestRelatedHit_NonOwnerGetsNoOwnerPrivateField(t *testing.T) {
	row := func() *storage.KnowledgeObject {
		agree, pink := storage.StanceAgree, storage.HighlightPink
		return &storage.KnowledgeObject{
			ID: "o", Type: "note", Stance: &agree, HighlightColor: &pink,
			StanceHistory: []storage.StanceChange{{Next: &agree}},
		}
	}

	h := relatedHit(row(), RelatedSameSource, false)
	assert.Nil(t, h.Stance)
	assert.Nil(t, h.Object.Stance)
	assert.Nil(t, h.Object.StanceHistory)
	assert.Nil(t, h.Object.HighlightColor)
	assert.Equal(t, "o", h.Object.ID)
	assert.Equal(t, RelatedSameSource, h.Reason)

	h = relatedHit(row(), RelatedSameSource, true)
	assert.NotNil(t, h.Stance)
	assert.NotNil(t, h.Object.HighlightColor)
	assert.NotNil(t, h.Object.StanceHistory)
}
