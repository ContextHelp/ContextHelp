package service

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubObjectsForDup is a minimal ObjectStore stub for duplicate tests.
type stubObjectsForDup struct {
	storage.ObjectStore
	byHash      map[string]*storage.KnowledgeObject
	bySourceKey map[string]*storage.KnowledgeObject
	similar     []*storage.KnowledgeObject // returned by VectorSearch
}

func (s *stubObjectsForDup) GetByContentHash(_ context.Context, hash, _ string) (*storage.KnowledgeObject, error) {
	if hash == "" {
		return nil, nil
	}
	return s.byHash[hash], nil
}

// Get answers an object the stub holds by hash or source key, as the
// exact check's visibility read of a holder needs.
func (s *stubObjectsForDup) Get(_ context.Context, id string) (*storage.KnowledgeObject, error) {
	for _, m := range []map[string]*storage.KnowledgeObject{s.byHash, s.bySourceKey} {
		for _, o := range m {
			if o != nil && o.ID == id {
				return o, nil
			}
		}
	}
	return nil, storage.ErrNotFound
}

func (s *stubObjectsForDup) GetBySourceKey(_ context.Context, key, profileID string) (*storage.KnowledgeObject, error) {
	if key == "" || s.bySourceKey == nil {
		return nil, nil
	}
	return s.bySourceKey[key], nil
}

func (s *stubObjectsForDup) VectorSearch(_ context.Context, _ storage.VectorQuery, _ storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	out := make([]*storage.KnowledgeObject, 0, len(s.similar))
	for _, obj := range s.similar {
		if score, ok := obj.Metadata["score"].(float64); ok && score >= 0 {
			out = append(out, obj)
		}
	}
	return out, nil
}

// stubDriverForDup implements StorageDriver minimally, delegating Objects() to the stub.
type stubDriverForDup struct {
	storage.StorageDriver
	objs *stubObjectsForDup
}

func (d *stubDriverForDup) Objects() storage.ObjectStore { return d.objs }

func TestCheckDuplicates(t *testing.T) {
	existingObj := &storage.KnowledgeObject{ID: "existing-1", ContentHash: "sha256:abc"}
	sourceKeyObj := &storage.KnowledgeObject{ID: "sk-1", SourceKey: "slack:C01/1234.5678"}
	similarObj := &storage.KnowledgeObject{
		ID:       "similar-1",
		Metadata: map[string]any{"score": float64(0.97)},
	}

	tests := []struct {
		name        string
		hash        string
		sourceKey   string
		query       storage.VectorQuery
		cfg         config.DuplicatesConfig
		byHash      map[string]*storage.KnowledgeObject
		bySourceKey map[string]*storage.KnowledgeObject
		similar     []*storage.KnowledgeObject
		wantKind    DuplicateKind
		wantNil     bool
	}{
		{
			name:     "exact match found",
			hash:     "sha256:abc",
			cfg:      config.DuplicatesConfig{CheckExact: true, SimilarityThreshold: 0.95},
			byHash:   map[string]*storage.KnowledgeObject{"sha256:abc": existingObj},
			wantKind: DuplicateExact,
		},
		{
			name:        "source key match found",
			sourceKey:   "slack:C01/1234.5678",
			cfg:         config.DuplicatesConfig{SimilarityThreshold: 0.95},
			bySourceKey: map[string]*storage.KnowledgeObject{"slack:C01/1234.5678": sourceKeyObj},
			wantKind:    DuplicateSourceKey,
		},
		{
			name:     "similar match found",
			query:    storage.VectorQuery{ModelID: "m", Vector: []float32{1, 0, 0}},
			cfg:      config.DuplicatesConfig{CheckSimilar: true, SimilarityThreshold: 0.95},
			similar:  []*storage.KnowledgeObject{similarObj},
			wantKind: DuplicateSimilar,
		},
		{
			name:    "no match",
			hash:    "sha256:xyz",
			cfg:     config.DuplicatesConfig{CheckExact: true, SimilarityThreshold: 0.95},
			byHash:  map[string]*storage.KnowledgeObject{},
			wantNil: true,
		},
		{
			name:    "empty store returns no duplicate",
			hash:    "sha256:fresh",
			cfg:     config.DuplicatesConfig{CheckExact: true, SimilarityThreshold: 0.95},
			byHash:  map[string]*storage.KnowledgeObject{},
			wantNil: true,
		},
		{
			name:    "exact check disabled",
			hash:    "sha256:abc",
			cfg:     config.DuplicatesConfig{CheckExact: false},
			byHash:  map[string]*storage.KnowledgeObject{"sha256:abc": existingObj},
			wantNil: true,
		},
		{
			name:    "similar check disabled",
			query:   storage.VectorQuery{ModelID: "m", Vector: []float32{1, 0, 0}},
			cfg:     config.DuplicatesConfig{CheckSimilar: false, SimilarityThreshold: 0.95},
			similar: []*storage.KnowledgeObject{similarObj},
			wantNil: true,
		},
		{
			name:        "source key empty string returns no match",
			sourceKey:   "",
			cfg:         config.DuplicatesConfig{SimilarityThreshold: 0.95},
			bySourceKey: map[string]*storage.KnowledgeObject{"slack:C01/1234.5678": sourceKeyObj},
			wantNil:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &Service{}
			stub := &stubDriverForDup{
				objs: &stubObjectsForDup{
					byHash:      tt.byHash,
					bySourceKey: tt.bySourceKey,
					similar:     tt.similar,
				},
			}
			svc.store = stub

			result, err := svc.checkDuplicates(ownerCtx(), tt.hash, tt.sourceKey, "", tt.query, tt.cfg)
			require.NoError(t, err)
			if tt.wantNil {
				assert.Nil(t, result)
			} else {
				require.NotNil(t, result)
				assert.Equal(t, tt.wantKind, result.Kind)
			}
		})
	}
}

// The near-duplicate check searches the query's model index and scores by
// similarity (1 - cosine distance): identical vectors under another model
// are not candidates, and a distant neighbour is not a duplicate.
func TestCheckDuplicates_SearchesQueryModelBySimilarity(t *testing.T) {
	ctx := ownerCtx()
	emb := storagetest.NewMemEmbeddingStore()
	drv := storagetest.WithEmbeddings(storageutil.NewTestDriver(t), emb)
	for _, id := range []string{"m-query", "m-other"} {
		require.NoError(t, emb.EnsureIndex(ctx, storage.EmbeddingModelSpec{ModelID: id, Dimension: 3}))
	}
	for id, vs := range map[string][]storage.ObjectVector{
		"near": {{ModelID: "m-query", Vector: []float32{0.99, 0.14, 0}}},
		"far":  {{ModelID: "m-query", Vector: []float32{0, 0, 1}}, {ModelID: "m-other", Vector: []float32{1, 0, 0}}},
	} {
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{ID: id, Type: "text", RawContent: id}))
		require.NoError(t, emb.Put(ctx, id, vs))
	}
	svc := &Service{store: drv}
	cfg := config.DuplicatesConfig{CheckSimilar: true, SimilarityThreshold: 0.95}

	dup, err := svc.checkDuplicates(ctx, "", "", "", storage.VectorQuery{ModelID: "m-query", Vector: []float32{1, 0, 0}}, cfg)
	require.NoError(t, err)
	require.NotNil(t, dup)
	assert.Equal(t, "near", dup.Existing.ID)
	assert.InDelta(t, 0.99, dup.Similarity, 0.001)

	cfg.SimilarityThreshold = 0.999
	dup, err = svc.checkDuplicates(ctx, "", "", "", storage.VectorQuery{ModelID: "m-query", Vector: []float32{1, 0, 0}}, cfg)
	require.NoError(t, err)
	assert.Nil(t, dup, "far (identical only under m-other) must not match an m-query search")
}
