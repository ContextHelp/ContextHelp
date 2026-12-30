package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A pushed object is queued to be embedded here, one of an accept that fails
// later included: the resend finds it present and skips it.
func TestFederationAccept_QueuesWhatItStoresToBeEmbedded(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	reg, err := registry.ForDriver(svc.store)
	require.NoError(t, err)
	require.NoError(t, reg.Register(ctx, registry.Model{ModelID: "stub-embed@1", Provider: "ollama", Dimension: 8}, true))
	now := time.Now().UTC()
	obj := func(id string) storage.KnowledgeObject {
		return storage.KnowledgeObject{ID: id, Type: "text", RawContent: "text of " + id, Source: "peer://x", ContentHash: "h-" + id, CreatedAt: now, UpdatedAt: now}
	}
	twin := obj("one") // the same id with other content: its row is refused
	twin.ContentHash = "h-twin"

	_, err = svc.FederationAccept(ctx, []storage.KnowledgeObject{obj("one"), twin, obj("two")}, nil, nil)
	require.Error(t, err)
	require.Equal(t, [][]string{{"one"}}, queuedToEmbed(t, svc))

	_, err = svc.FederationAccept(ctx, []storage.KnowledgeObject{obj("one"), obj("two")}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, [][]string{{"one", "two"}}, queuedToEmbed(t, svc))
}

func queuedToEmbed(t *testing.T, svc *Service) [][]string {
	t.Helper()
	jobs, _, err := svc.store.Jobs().List(ownerCtx(), storage.JobFilter{Type: migrate.JobType, Status: storage.JobPending})
	require.NoError(t, err)
	var out [][]string
	for _, j := range jobs {
		req, err := migrate.Decode(j.Payload)
		require.NoError(t, err)
		out = append(out, req.Objects)
	}
	return out
}
