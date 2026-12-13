package events

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// An announced object, by pointer or value, carries no owner-private
// field (stance, history) and no version; the caller's object keeps
// them.
func TestAnnounce_StripsOwnerPrivateFields(t *testing.T) {
	agree := storage.StanceAgree
	obj := &storage.KnowledgeObject{ID: "o-1", Stance: &agree, Version: 3,
		StanceHistory: []storage.StanceChange{{Next: &agree}}}

	_, ev := Announce(context.Background(), TopicObjectRawStored, "test", OriginAPI, "", obj.ID, obj)
	got, ok := ev.Payload.(*storage.KnowledgeObject)
	require.True(t, ok, "payload %T", ev.Payload)
	assert.Nil(t, got.Stance)
	assert.Nil(t, got.StanceHistory)
	assert.Zero(t, got.Version)
	assert.Equal(t, "o-1", got.ID)
	assert.NotNil(t, obj.Stance, "the caller's object lost its stance")

	_, ev = Announce(context.Background(), TopicObjectRawStored, "test", OriginAPI, "", obj.ID, *obj)
	val, ok := ev.Payload.(storage.KnowledgeObject)
	require.True(t, ok, "payload %T", ev.Payload)
	assert.Nil(t, val.Stance)

	_, ev = Announce(context.Background(), TopicObjectUpdated, "test", OriginAPI, "", obj.ID, ObjectUpdatedPayload{ObjectID: obj.ID, Fields: []string{"stance"}})
	assert.IsType(t, ObjectUpdatedPayload{}, ev.Payload)
}
