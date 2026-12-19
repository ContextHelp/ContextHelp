package ingest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// Runner executes an adapter and persists results.
type Runner struct {
	store      storage.ObjectStore
	classify   Classifier
	tombstones storage.TombstoneStore
}

// Classifier returns the content classes of an object about to be
// stored (ADR-080 §3); nil means none.
type Classifier func(*storage.KnowledgeObject) []string

// RunnerOption configures NewRunner.
type RunnerOption func(*Runner)

// WithClassifier sets the classifier every stored object goes through:
// the class rules on a sharing instance.
func WithClassifier(c Classifier) RunnerOption {
	return func(r *Runner) { r.classify = c }
}

// WithTombstones attaches an erasure tombstone store so Runner refuses
// to re-ingest any source_key that has been erased.
func WithTombstones(t storage.TombstoneStore) RunnerOption {
	return func(r *Runner) { r.tombstones = t }
}

// NewRunner creates a runner wired to the given object store.
func NewRunner(store storage.ObjectStore, opts ...RunnerOption) *Runner {
	r := &Runner{store: store}
	for _, o := range opts {
		o(r)
	}
	return r
}

// Run executes the adapter once, deduplicates by source_key
// (adapter.Name() + ":" + obj.ID), and creates new objects.
func (r *Runner) Run(ctx context.Context, adapter Adapter) (*Result, error) {
	start := time.Now()
	objects, err := adapter.Fetch(ctx)
	if err != nil {
		return nil, fmt.Errorf("adapter %s: fetch: %w", adapter.Name(), err)
	}

	res := &Result{
		Source: adapter.Name(),
		Total:  len(objects),
	}

	for _, obj := range objects {
		sourceKey := keyOf(adapter.Name(), obj)
		if err := r.upsert(ctx, adapter.Name(), sourceKey, obj); err != nil {
			res.Errors++
			continue
		}
		// upsert determines created vs skipped internally;
		// count optimistically as created (dedup returns early)
		res.Created++
	}

	res.Elapsed = time.Since(start)
	return res, nil
}

// RunFromStdin reads a JSON array of Objects from r and ingests them
// using the given source name for dedup keys.
func (r *Runner) RunFromStdin(
	ctx context.Context, source string, reader io.Reader,
) (*Result, error) {
	start := time.Now()

	var objects []Object
	if err := json.NewDecoder(reader).Decode(&objects); err != nil {
		return nil, fmt.Errorf("decode stdin: %w", err)
	}

	// The input names the source and the keys: none may label an object
	// as an access authority record (the authority's feed stores those),
	// and the input is refused whole before anything is stored.
	if err := storage.RefuseAuthorityLabel(ctx, storage.LabelField{Name: "source", Value: source}); err != nil {
		return nil, fmt.Errorf("ingest: %w", err)
	}
	for _, obj := range objects {
		if err := storage.RefuseAuthorityLabel(ctx, storage.LabelField{Name: "source_key", Value: keyOf(source, obj)}); err != nil {
			return nil, fmt.Errorf("ingest: object %q: %w", obj.ID, err)
		}
	}

	res := &Result{
		Source: source,
		Total:  len(objects),
	}

	for _, obj := range objects {
		sourceKey := keyOf(source, obj)
		if err := r.upsert(ctx, source, sourceKey, obj); err != nil {
			res.Errors++
			continue
		}
		res.Created++
	}

	res.Elapsed = time.Since(start)
	return res, nil
}

// keyOf is the source_key of obj from source.
func keyOf(source string, obj Object) string {
	if obj.SourceKey != "" {
		return obj.SourceKey
	}
	return source + ":" + obj.ID
}

func (r *Runner) upsert(
	ctx context.Context, source, sourceKey string, obj Object,
) error {
	if r.tombstones != nil && sourceKey != "" {
		erased, err := r.tombstones.Exists(ctx, sourceKey)
		if err != nil {
			return err
		}
		if erased {
			return nil // erased source_key must never be resurrected
		}
	}
	existing, err := r.store.GetBySourceKey(ctx, sourceKey, "")
	if err != nil {
		return err
	}
	if existing != nil {
		return nil // already ingested
	}

	now := time.Now().Truncate(time.Second)
	// One tag per taglabel.Key, first spelling kept, as everywhere tags
	// are stored.
	labels := taglabel.Dedupe(obj.Tags)
	tags := make([]storage.Tag, 0, len(labels))
	for _, t := range labels {
		tags = append(tags, storage.Tag{Label: t})
	}

	id := uuid.New().String()
	ko := &storage.KnowledgeObject{
		ID:          id,
		Type:        obj.Type,
		RawContent:  obj.Content,
		TextContent: obj.Content,
		Source:      source,
		SourceKey:   sourceKey,
		ContentHash: storageutil.ContentHash(obj.Content, source),
		Tags:        tags,
		Metadata:    obj.Metadata,
		Status:      "raw",
		CreatedAt:   now,
		UpdatedAt:   now,
		Graph:       graphFor(id, obj.Graph),
	}
	storage.DropInvalidTags(ko)
	if r.classify != nil {
		ko.Classes = storage.NormalizeClasses(r.classify(ko))
	}

	return r.store.Create(ctx, ko)
}

// graphFor returns g with every node id assigned from objectID (nodes
// an adapter left without one), nil when g holds no node.
func graphFor(objectID string, g *storage.ObjectGraph) *storage.ObjectGraph {
	if g == nil || len(g.Nodes) == 0 {
		return nil
	}
	// Stamped: no step runs here, so its unstamped nodes are known not to be
	// a step's, and a later reanalysis keeps them.
	out := &storage.ObjectGraph{Nodes: make([]storage.GraphNode, len(g.Nodes)), Edges: g.Edges, Stamped: true}
	for i, n := range g.Nodes {
		if n.ID == "" {
			n.ID = storage.NewNodeID(objectID, n.NodeType, n.Order)
		}
		out.Nodes[i] = n
	}
	return out
}
