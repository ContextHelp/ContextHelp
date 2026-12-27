package cardamum

import (
	"context"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// testStore is a minimal in-memory ObjectStore for e2e tests.
type testStore struct {
	objects    map[string]*storage.KnowledgeObject
	sourceKeys map[string]*storage.KnowledgeObject
}

func newTestStore() *testStore {
	return &testStore{
		objects:    make(map[string]*storage.KnowledgeObject),
		sourceKeys: make(map[string]*storage.KnowledgeObject),
	}
}

func (m *testStore) Create(_ context.Context, obj *storage.KnowledgeObject) error {
	m.objects[obj.ID] = obj
	if obj.SourceKey != "" {
		m.sourceKeys[obj.SourceKey] = obj
	}
	return nil
}

func (m *testStore) Get(_ context.Context, id string) (*storage.KnowledgeObject, error) {
	return m.objects[id], nil
}

func (m *testStore) GetByContentHash(_ context.Context, _, _ string) (*storage.KnowledgeObject, error) {
	return nil, nil
}

func (m *testStore) GetBySourceKey(_ context.Context, key, profileID string) (*storage.KnowledgeObject, error) {
	return m.sourceKeys[key], nil
}

func (m *testStore) List(_ context.Context, _ storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	return nil, 0, nil
}

func (m *testStore) UpdateUnchanged(_ context.Context, _ *storage.KnowledgeObject, _ int64) error {
	return nil
}
func (m *testStore) Update(_ context.Context, _ *storage.KnowledgeObject) error { return nil }
func (m *testStore) Delete(_ context.Context, _ string) error                   { return nil }

func (m *testStore) CountBlobRefs(_ context.Context, _ string) (int, error) { return 0, nil }

func (m *testStore) ListBySQL(_ context.Context, _ string, _ []any, _ storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	return nil, 0, nil
}
func (*testStore) MatchBySQL(_ context.Context, _ []string, _ []storage.SQLPredicate) (map[string][]bool, error) {
	return nil, nil
}

func (m *testStore) Reinforce(_ context.Context, _ string, _ *storage.KnowledgeObject) (string, error) {
	return "", nil
}

func (m *testStore) SetReminder(_ context.Context, _ string, _ time.Time) error { return nil }
func (m *testStore) TransitionStatus(_ context.Context, _, _, _ string, _ time.Time) error {
	return nil
}

func (m *testStore) ClearReminder(_ context.Context, _ string) error { return nil }

func (m *testStore) ListDueReminders(_ context.Context, _ time.Time) ([]*storage.KnowledgeObject, error) {
	return nil, nil
}

func (m *testStore) MarkReminded(_ context.Context, _ string, _ time.Time) error { return nil }

func (m *testStore) ListPendingReminders(_ context.Context) ([]*storage.KnowledgeObject, error) {
	return nil, nil
}
func (m *testStore) SetExpiry(_ context.Context, _ string, _ time.Time, _ string) error { return nil }
func (m *testStore) ClearExpiry(_ context.Context, _ string) error                      { return nil }
func (m *testStore) SetStance(_ context.Context, _ string, _ storage.StanceUpdate) (bool, error) {
	return false, nil
}

func (*testStore) SetHighlightColor(_ context.Context, _ string, _ storage.HighlightColorUpdate) (bool, error) {
	return false, nil
}
func (*testStore) Patch(_ context.Context, _ string, _ storage.ObjectPatchWrite) (storage.ObjectPatchResult, error) {
	return storage.ObjectPatchResult{}, nil
}
func (m *testStore) StanceHistory(_ context.Context, _ string) ([]storage.StanceChange, error) {
	return nil, nil
}

func (m *testStore) StanceCounts(_ context.Context, _ storage.ObjectFilter) (map[storage.Stance]int, error) {
	return nil, nil
}

func (m *testStore) StanceCountsBySQL(_ context.Context, _ string, _ []any, _ storage.ObjectFilter) (map[storage.Stance]int, error) {
	return nil, nil
}
func (m *testStore) ListExpired(_ context.Context, _ time.Time, _ storage.ExpiryCursor, _ int) ([]*storage.KnowledgeObject, error) {
	return nil, nil
}

func (m *testStore) VectorSearch(_ context.Context, _ storage.VectorQuery, _ storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	return nil, nil
}

func (m *testStore) FTSSearch(_ context.Context, _ string, _ storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	return nil, nil
}

func (m *testStore) FTSSearchNodeAware(_ context.Context, _ string, _ storage.ObjectFilter, _ storage.NodeAwareFilter) ([]*storage.NodeAwareResult, error) {
	return nil, nil
}

func (m *testStore) VectorSearchNodeAware(_ context.Context, _ storage.VectorQuery, _ storage.ObjectFilter, _ storage.NodeAwareFilter) ([]*storage.NodeAwareResult, error) {
	return nil, nil
}

func (m *testStore) CountByType(_ context.Context) (map[string]int, error) {
	return map[string]int{}, nil
}

func (m *testStore) TagCounts(_ context.Context, _ storage.TagQuery) ([]storage.TagCount, error) {
	return nil, nil
}
