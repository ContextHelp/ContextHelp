package classes

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/testguard"
)

// Embeddings replay xrr cassettes recorded against a real Ollama serving
// snowflake-arctic-embed2 (1024 dimensions). Record once, replay always:
//
//	XRR_MODE=record XRR_OLLAMA_UPSTREAM=http://<host>:11434 \
//	  go test -tags fts5 -count=1 -run TestScorecard ./internal/eval/classes/
const (
	cassettes = "testdata/cassettes/embedding-ollama"
	modelID   = "snowflake-arctic-embed2@eval"
	// embedBytes is the most input bytes the provider sends for this
	// model: its 8192-token context minus the special-token reserve.
	embedBytes = 8192 - 8
)

func TestMain(m *testing.M) { os.Exit(testguard.Main(m, nil)) }

func ownerCtx() context.Context {
	return sharing.WithViewer(context.Background(), sharing.Unrestricted)
}

// rig is the real find path over a SQLite driver holding the corpus.
type rig struct {
	svc *service.Service
	sem retrieval.SemanticSource
	// embedded is each object's embedding input, as the pipeline built it.
	embedded map[string]string
}

// newRig ingests docs through the real sectioner and embedding steps and
// stores objects and vectors in a real SQLite driver with its vec index.
func newRig(t *testing.T, docs []Doc) *rig {
	t.Helper()
	ctx := ownerCtx()
	drv := storageutil.NewTestDriver(t)
	models, err := registry.ForDriver(drv)
	if err != nil {
		t.Fatal(err)
	}
	client, _ := providertest.OllamaClient(t, cassettes)
	pr := embeddings.NewProviderResolver(&embeddings.Resolver{
		LookupEnv:  func(string) (string, bool) { return "", false },
		HTTPClient: client,
	})
	m := registry.Model{
		ModelID: modelID, Provider: "ollama", Dimension: 1024,
		ConfigJSON: `{"backend":"ollama","model":"snowflake-arctic-embed2","endpoint":"http://127.0.0.1:11434"}`,
	}
	if err := models.Register(ctx, m, true); err != nil {
		t.Fatal(err)
	}
	if err := drv.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)); err != nil {
		t.Fatal(err)
	}
	r := &rig{
		sem:      retrieval.SemanticSource{Models: models, Resolver: pr},
		embedded: map[string]string{},
		svc:      servicetest.NewHybridFixture(t, drv, false).Svc,
	}
	pipes, err := builtins.ConfiguredRegistryWithOpts(builtins.BuildOpts{})
	if err != nil {
		t.Fatal(err)
	}
	sectioner, embedder := steps.NewSectioner(), steps.NewEmbeddingGenerator(models, pr)
	for _, d := range docs {
		now := time.Now().Truncate(time.Second)
		ko := &storage.KnowledgeObject{ID: d.ID, Type: "text", RawContent: d.Text, CreatedAt: now, UpdatedAt: now}
		// Short unstructured text goes to text.short, which has no
		// sectioner; the product picks the pipeline from the content.
		list := []pipeline.PipelineStep{embedder}
		if pipes.SelectPipeline("", d.Text) == pipeline.TextLong {
			list = []pipeline.PipelineStep{sectioner, embedder}
		}
		for _, s := range list {
			if ko, err = s.Run(ctx, ko); err != nil {
				t.Fatalf("%s: step %s: %v", d.ID, s.Name(), err)
			}
		}
		if len(ko.Vectors) != 1 {
			t.Fatalf("%s: %d vectors, want 1 (embedding failed?)", d.ID, len(ko.Vectors))
		}
		r.embedded[d.ID] = projection.EmbeddingText(ko)
		ko.Sections = projection.ProjectDocument(ko).Sections
		ko.Tags = projection.ProjectIndex(ko).Tags
		if err := drv.Objects().Create(ctx, ko); err != nil {
			t.Fatalf("%s: create: %v", d.ID, err)
		}
		if err := drv.Embeddings().Put(ctx, d.ID, ko.Vectors); err != nil {
			t.Fatalf("%s: put vectors: %v", d.ID, err)
		}
	}
	return r
}

// Search runs service Find on one leg. The semantic legs may not fall back
// to full text: a fallback would score the FTS leg as the vector leg.
func (r *rig) Search(ctx context.Context, leg Leg, query string, limit int) ([]Hit, error) {
	noFallback := false
	res, err := r.svc.Find(sharing.WithViewer(ctx, sharing.Unrestricted), service.FindRequest{
		Query: query, Mode: string(leg), Limit: limit,
		Search:  service.FindSearch{FallbackToFTS: &noFallback},
		Explain: leg == Hybrid,
	}, r.sem)
	if err != nil {
		return nil, err
	}
	if leg != FTS {
		if rep := res.Diagnostics.Semantic; rep == nil || !rep.OK() {
			return nil, fmt.Errorf("semantic leg did not run: %+v", rep)
		}
	}
	hits := make([]Hit, len(res.Objects))
	for i, o := range res.Objects {
		hits[i] = Hit{ID: o.ID}
		if leg == Hybrid {
			b := res.Explain[i].Breakdown
			hits[i] = Hit{ID: o.ID, Score: b.Total, FTS: b.FTS, Vector: b.Vector, Scored: true}
		}
	}
	return hits, nil
}
