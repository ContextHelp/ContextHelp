package http

import (
	"context"
	"sync"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// faultDriver is a storage driver whose named store methods fail with a
// set error. A key is "Store.Method" ("Objects.Get") or "Store.*" for
// every overridden method of that store; unset keys pass through.
type faultDriver struct {
	storage.StorageDriver
	mu     sync.Mutex
	faults map[string]error
}

func newFaultDriver(d storage.StorageDriver) *faultDriver {
	return &faultDriver{StorageDriver: d, faults: map[string]error{}}
}

// fail makes every key fail with err.
func (d *faultDriver) fail(err error, keys ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, k := range keys {
		d.faults[k] = err
	}
}

func (d *faultDriver) fault(store, method string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err, ok := d.faults[store+"."+method]; ok {
		return err
	}
	return d.faults[store+".*"]
}

func (d *faultDriver) Objects() storage.ObjectStore {
	return faultObjects{d.StorageDriver.Objects(), d}
}
func (d *faultDriver) Entities() storage.EntityStore {
	return faultEntities{d.StorageDriver.Entities(), d}
}
func (d *faultDriver) Jobs() storage.JobStore { return faultJobs{d.StorageDriver.Jobs(), d} }
func (d *faultDriver) Edges() storage.EdgeStore {
	return faultEdges{d.StorageDriver.Edges(), d}
}
func (d *faultDriver) SavedSearches() storage.SavedSearchStore {
	return faultSaved{d.StorageDriver.SavedSearches(), d}
}
func (d *faultDriver) SearchHistory() storage.SearchHistoryStore {
	return faultHistory{d.StorageDriver.SearchHistory(), d}
}

type faultObjects struct {
	storage.ObjectStore
	d *faultDriver
}

func (s faultObjects) Create(ctx context.Context, o *storage.KnowledgeObject) error {
	if err := s.d.fault("Objects", "Create"); err != nil {
		return err
	}
	return s.ObjectStore.Create(ctx, o)
}
func (s faultObjects) Get(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	if err := s.d.fault("Objects", "Get"); err != nil {
		return nil, err
	}
	return s.ObjectStore.Get(ctx, id)
}
func (s faultObjects) GetByContentHash(ctx context.Context, h, p string) (*storage.KnowledgeObject, error) {
	if err := s.d.fault("Objects", "GetByContentHash"); err != nil {
		return nil, err
	}
	return s.ObjectStore.GetByContentHash(ctx, h, p)
}
func (s faultObjects) GetBySourceKey(ctx context.Context, k, p string) (*storage.KnowledgeObject, error) {
	if err := s.d.fault("Objects", "GetBySourceKey"); err != nil {
		return nil, err
	}
	return s.ObjectStore.GetBySourceKey(ctx, k, p)
}
func (s faultObjects) List(ctx context.Context, f storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	if err := s.d.fault("Objects", "List"); err != nil {
		return nil, 0, err
	}
	return s.ObjectStore.List(ctx, f)
}
func (s faultObjects) CountByType(ctx context.Context) (map[string]int, error) {
	if err := s.d.fault("Objects", "CountByType"); err != nil {
		return nil, err
	}
	return s.ObjectStore.CountByType(ctx)
}
func (s faultObjects) TagCounts(ctx context.Context, q storage.TagQuery) ([]storage.TagCount, error) {
	if err := s.d.fault("Objects", "TagCounts"); err != nil {
		return nil, err
	}
	return s.ObjectStore.TagCounts(ctx, q)
}
func (s faultObjects) Update(ctx context.Context, o *storage.KnowledgeObject) error {
	if err := s.d.fault("Objects", "Update"); err != nil {
		return err
	}
	return s.ObjectStore.Update(ctx, o)
}
func (s faultObjects) UpdateUnchanged(ctx context.Context, o *storage.KnowledgeObject, seq int64) error {
	if err := s.d.fault("Objects", "UpdateUnchanged"); err != nil {
		return err
	}
	return s.ObjectStore.UpdateUnchanged(ctx, o, seq)
}
func (s faultObjects) Delete(ctx context.Context, id string) error {
	if err := s.d.fault("Objects", "Delete"); err != nil {
		return err
	}
	return s.ObjectStore.Delete(ctx, id)
}
func (s faultObjects) ListBySQL(ctx context.Context, where string, args []any, f storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	if err := s.d.fault("Objects", "ListBySQL"); err != nil {
		return nil, 0, err
	}
	return s.ObjectStore.ListBySQL(ctx, where, args, f)
}
func (s faultObjects) SetStance(ctx context.Context, id string, u storage.StanceUpdate) (bool, error) {
	if err := s.d.fault("Objects", "SetStance"); err != nil {
		return false, err
	}
	return s.ObjectStore.SetStance(ctx, id, u)
}

func (s faultObjects) SetHighlightColor(ctx context.Context, id string, u storage.HighlightColorUpdate) (bool, error) {
	if err := s.d.fault("Objects", "SetHighlightColor"); err != nil {
		return false, err
	}
	return s.ObjectStore.SetHighlightColor(ctx, id, u)
}

func (s faultObjects) Patch(ctx context.Context, id string, p storage.ObjectPatchWrite) (storage.ObjectPatchResult, error) {
	if err := s.d.fault("Objects", "Patch"); err != nil {
		return storage.ObjectPatchResult{}, err
	}
	return s.ObjectStore.Patch(ctx, id, p)
}
func (s faultObjects) StanceCounts(ctx context.Context, f storage.ObjectFilter) (map[storage.Stance]int, error) {
	if err := s.d.fault("Objects", "StanceCounts"); err != nil {
		return nil, err
	}
	return s.ObjectStore.StanceCounts(ctx, f)
}
func (s faultObjects) StanceCountsBySQL(ctx context.Context, where string, args []any, f storage.ObjectFilter) (map[storage.Stance]int, error) {
	if err := s.d.fault("Objects", "StanceCountsBySQL"); err != nil {
		return nil, err
	}
	return s.ObjectStore.StanceCountsBySQL(ctx, where, args, f)
}
func (s faultObjects) FTSSearch(ctx context.Context, q string, f storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	if err := s.d.fault("Objects", "FTSSearch"); err != nil {
		return nil, err
	}
	return s.ObjectStore.FTSSearch(ctx, q, f)
}
func (s faultObjects) FTSSearchNodeAware(ctx context.Context, q string, f storage.ObjectFilter, n storage.NodeAwareFilter) ([]*storage.NodeAwareResult, error) {
	if err := s.d.fault("Objects", "FTSSearchNodeAware"); err != nil {
		return nil, err
	}
	return s.ObjectStore.FTSSearchNodeAware(ctx, q, f, n)
}
func (s faultObjects) TransitionStatus(ctx context.Context, id, from, to string, at time.Time) error {
	if err := s.d.fault("Objects", "TransitionStatus"); err != nil {
		return err
	}
	return s.ObjectStore.TransitionStatus(ctx, id, from, to, at)
}

type faultEntities struct {
	storage.EntityStore
	d *faultDriver
}

func (s faultEntities) Get(ctx context.Context, slug string) (*storage.Entity, error) {
	if err := s.d.fault("Entities", "Get"); err != nil {
		return nil, err
	}
	return s.EntityStore.Get(ctx, slug)
}
func (s faultEntities) List(ctx context.Context, f storage.EntityFilter) ([]*storage.Entity, error) {
	if err := s.d.fault("Entities", "List"); err != nil {
		return nil, err
	}
	return s.EntityStore.List(ctx, f)
}
func (s faultEntities) Resolve(ctx context.Context, m string) (*storage.Entity, error) {
	if err := s.d.fault("Entities", "Resolve"); err != nil {
		return nil, err
	}
	return s.EntityStore.Resolve(ctx, m)
}

type faultJobs struct {
	storage.JobStore
	d *faultDriver
}

func (s faultJobs) Create(ctx context.Context, j *storage.Job) error {
	if err := s.d.fault("Jobs", "Create"); err != nil {
		return err
	}
	return s.JobStore.Create(ctx, j)
}
func (s faultJobs) Get(ctx context.Context, id string) (*storage.Job, error) {
	if err := s.d.fault("Jobs", "Get"); err != nil {
		return nil, err
	}
	return s.JobStore.Get(ctx, id)
}
func (s faultJobs) GetByIdempotencyKey(ctx context.Context, p, k string) (*storage.Job, error) {
	if err := s.d.fault("Jobs", "GetByIdempotencyKey"); err != nil {
		return nil, err
	}
	return s.JobStore.GetByIdempotencyKey(ctx, p, k)
}
func (s faultJobs) List(ctx context.Context, f storage.JobFilter) ([]*storage.Job, int, error) {
	if err := s.d.fault("Jobs", "List"); err != nil {
		return nil, 0, err
	}
	return s.JobStore.List(ctx, f)
}

type faultEdges struct {
	storage.EdgeStore
	d *faultDriver
}

func (s faultEdges) ListFrom(ctx context.Context, t, id string) ([]*storage.Edge, error) {
	if err := s.d.fault("Edges", "ListFrom"); err != nil {
		return nil, err
	}
	return s.EdgeStore.ListFrom(ctx, t, id)
}
func (s faultEdges) ListTo(ctx context.Context, t, id string) ([]*storage.Edge, error) {
	if err := s.d.fault("Edges", "ListTo"); err != nil {
		return nil, err
	}
	return s.EdgeStore.ListTo(ctx, t, id)
}
func (s faultEdges) RelatedObjectIDs(ctx context.Context, id string, depth, limit int) ([]string, error) {
	if err := s.d.fault("Edges", "RelatedObjectIDs"); err != nil {
		return nil, err
	}
	return s.EdgeStore.RelatedObjectIDs(ctx, id, depth, limit)
}
func (s faultEdges) DeleteByObject(ctx context.Context, id string) error {
	if err := s.d.fault("Edges", "DeleteByObject"); err != nil {
		return err
	}
	return s.EdgeStore.DeleteByObject(ctx, id)
}

type faultSaved struct {
	storage.SavedSearchStore
	d *faultDriver
}

func (s faultSaved) Create(ctx context.Context, x *storage.SavedSearch) error {
	if err := s.d.fault("SavedSearches", "Create"); err != nil {
		return err
	}
	return s.SavedSearchStore.Create(ctx, x)
}
func (s faultSaved) GetByName(ctx context.Context, n string) (*storage.SavedSearch, error) {
	if err := s.d.fault("SavedSearches", "GetByName"); err != nil {
		return nil, err
	}
	return s.SavedSearchStore.GetByName(ctx, n)
}
func (s faultSaved) List(ctx context.Context, f storage.SavedSearchFilter) ([]*storage.SavedSearch, error) {
	if err := s.d.fault("SavedSearches", "List"); err != nil {
		return nil, err
	}
	return s.SavedSearchStore.List(ctx, f)
}
func (s faultSaved) Delete(ctx context.Context, n string) error {
	if err := s.d.fault("SavedSearches", "Delete"); err != nil {
		return err
	}
	return s.SavedSearchStore.Delete(ctx, n)
}

type faultHistory struct {
	storage.SearchHistoryStore
	d *faultDriver
}

func (s faultHistory) Append(ctx context.Context, e *storage.SearchHistoryEntry) error {
	if err := s.d.fault("SearchHistory", "Append"); err != nil {
		return err
	}
	return s.SearchHistoryStore.Append(ctx, e)
}
func (s faultHistory) List(ctx context.Context, f storage.SearchHistoryFilter) ([]*storage.SearchHistoryEntry, error) {
	if err := s.d.fault("SearchHistory", "List"); err != nil {
		return nil, err
	}
	return s.SearchHistoryStore.List(ctx, f)
}
func (s faultHistory) Clear(ctx context.Context, f storage.SearchHistoryFilter) error {
	if err := s.d.fault("SearchHistory", "Clear"); err != nil {
		return err
	}
	return s.SearchHistoryStore.Clear(ctx, f)
}
func (s faultHistory) ClearAll(ctx context.Context, profileID string) error {
	if err := s.d.fault("SearchHistory", "ClearAll"); err != nil {
		return err
	}
	return s.SearchHistoryStore.ClearAll(ctx, profileID)
}

// Outbox passes the base driver's event outbox through, with Head and
// Since failing on "Outbox.Head" / "Outbox.Since"; nil when the base
// driver keeps none.
func (d *faultDriver) Outbox() storage.OutboxStore {
	p, ok := d.StorageDriver.(interface{ Outbox() storage.OutboxStore })
	if !ok {
		return nil
	}
	return faultOutbox{p.Outbox(), d}
}

type faultOutbox struct {
	storage.OutboxStore
	d *faultDriver
}

func (s faultOutbox) Head(ctx context.Context) (int64, error) {
	if err := s.d.fault("Outbox", "Head"); err != nil {
		return 0, err
	}
	return s.OutboxStore.Head(ctx)
}
func (s faultOutbox) Since(ctx context.Context, after int64, limit int) ([]storage.OutboxRow, error) {
	if err := s.d.fault("Outbox", "Since"); err != nil {
		return nil, err
	}
	return s.OutboxStore.Since(ctx, after, limit)
}
