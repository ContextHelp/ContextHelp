package builtins

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

var contractModel = registry.Model{ModelID: "m1", Provider: "fake", Dimension: 3, IsDefault: true}

// fakeModels is a registry holding one default model.
type fakeModels struct{}

func (fakeModels) Default(context.Context) (*registry.Model, error) {
	m := contractModel
	return &m, nil
}

func (fakeModels) Populating(context.Context, time.Time) ([]registry.Model, error) {
	return []registry.Model{contractModel}, nil
}

// fakeEmbedder returns the same vector for every text.
type fakeEmbedder struct{}

func (fakeEmbedder) Name() string                                     { return "fake" }
func (fakeEmbedder) Dimensions() int                                  { return 3 }
func (fakeEmbedder) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0, 0}, nil }

type fakeResolver struct{}

func (fakeResolver) ForModel(context.Context, registry.Model) (providers.EmbeddingProvider, error) {
	return fakeEmbedder{}, nil
}

func (fakeResolver) ForRegistration(context.Context) (providers.EmbeddingProvider, json.RawMessage, error) {
	return nil, nil, errors.New("not used")
}

// fakeEntities knows no entity, so every mention is a new placeholder.
type fakeEntities struct{ storage.EntityStore }

func (fakeEntities) Resolve(context.Context, string) (*storage.Entity, error) {
	return nil, storage.ErrNotFound
}
func (fakeEntities) UpsertThin(context.Context, *storage.Entity) error { return nil }

// fakeEdges accepts every edge and holds none.
type fakeEdges struct{ storage.EdgeStore }

func (fakeEdges) CreateMissing(context.Context, []*storage.Edge) (int, error) { return 0, nil }
func (fakeEdges) ListFrom(context.Context, string, string) ([]*storage.Edge, error) {
	return nil, nil
}
func (fakeEdges) Create(context.Context, *storage.Edge) error { return nil }

// fakeObjects lists one stored object.
type fakeObjects struct {
	storage.ObjectStore
	objs []*storage.KnowledgeObject
}

func (f fakeObjects) List(context.Context, storage.ObjectFilter) ([]*storage.KnowledgeObject, int, error) {
	return f.objs, len(f.objs), nil
}

// storeScenarios are the runs of the steps that read a store or a
// registry: each is given one that makes it write.
func storeScenarios(t *testing.T, name string) []contractScenario {
	t.Helper()
	switch name {
	case "html_cleaner":
		d := textDraft("page.html", "<html><head><title>Page</title></head><body><p>Hello there.</p></body></html>")
		d.ContentType = "text/html"
		return scenarios1(steps.NewHTMLCleaner(), d)
	case "embedding":
		return scenarios1(steps.NewEmbeddingGenerator(fakeModels{}, fakeResolver{}), textDraft("note.md", contractMarkdown))
	case "entity_resolver":
		d := textDraft("note.md", contractMarkdown)
		d.Mentions = mentions.ParseSlice([]string{"@person.bob"})
		return scenarios1(steps.NewEntityResolverWithStores(fakeEntities{}, fakeEdges{}), d)
	case "dedup":
		store := storagetest.NewMemEmbeddingStore()
		ctx := context.Background()
		if err := store.EnsureIndex(ctx, storage.EmbeddingModelSpec{ModelID: contractModel.ModelID, Dimension: 3}); err != nil {
			t.Fatalf("dedup fixture: %v", err)
		}
		vec := []float32{1, 0, 0}
		if err := store.Put(ctx, "other", []storage.ObjectVector{{ModelID: contractModel.ModelID, Vector: vec}}); err != nil {
			t.Fatalf("dedup fixture: %v", err)
		}
		d := textDraft("note.md", contractMarkdown)
		d.Vectors = []storage.ObjectVector{{ModelID: contractModel.ModelID, Vector: vec}}
		cfg := config.DuplicatesConfig{CheckSimilar: true, SimilarityThreshold: 0.5, Policy: "keep"}
		return scenarios1(steps.NewDedupStep(fakeModels{}, store, nil, cfg), d)
	case "alternative_detector":
		mk := func(id string) *storage.KnowledgeObject {
			d := textDraft("note.md", contractMarkdown)
			d.ID = id
			d.Tags = []storage.Tag{{Label: "storage"}}
			d.Mentions = mentions.ParseSlice([]string{"@person.bob"})
			return d
		}
		return scenarios1(steps.NewAlternativeDetectorWithStores(fakeObjects{objs: []*storage.KnowledgeObject{mk("other")}}, fakeEdges{}), mk("obj1"))
	case "content_classes":
		rules := []sharing.ClassRule{{Class: storage.ClassPersonal, Source: "note.md"}}
		return scenarios1(steps.NewContentClasses(rules), textDraft("note.md", contractMarkdown))
	}
	return nil
}
