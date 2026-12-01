package stack

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	embregistry "github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// entityModels supplies the models of the semantic entity merge from the
// configured providers: the default embedding model of the registry, and
// the LLM provider. Both must run on this machine or its private
// network; a hosted one is deferred (ADR-087: the merge pass never sends
// names and passages to a hosted model without consent), which leaves the
// pairs that need it pending.
type entityModels struct {
	driver   storage.StorageDriver
	resolver *embeddings.Resolver
	factory  *providers.Factory
}

// newEntityModels returns the models source of the semantic merge.
func newEntityModels(driver storage.StorageDriver, r *embeddings.Resolver, f *providers.Factory) *entityModels {
	return &entityModels{driver: driver, resolver: r, factory: f}
}

// KnowledgeModels are the local models of the knowledge steps: the entity
// merge pass and the claim linker.
type KnowledgeModels interface {
	service.EntityModels
	jobs.ClaimLinkModels
}

// NewKnowledgeModels builds them from the configured providers, for a
// process that runs the steps outside the daemon (ctxt upgrade rederive).
// The same locality rule holds: a hosted model is never supplied.
func NewKnowledgeModels(driver storage.StorageDriver, r *embeddings.Resolver, f *providers.Factory) KnowledgeModels {
	return newEntityModels(driver, r, f)
}

// EntityModels implements service.EntityModels.
func (m *entityModels) EntityModels(ctx context.Context) (entitymerge.Embedder, entitymerge.Adjudicator, []string) {
	var notes []string
	var emb entitymerge.Embedder = &defaultEmbedder{m: m}
	var adj entitymerge.Adjudicator
	if m.factory == nil {
		return emb, nil, append(notes, "no provider factory: the language model is unavailable")
	}
	llm := m.factory.LLM()
	switch {
	case llm == nil || providers.IsStub(llm):
		notes = append(notes, "no language model is configured: pairs that need a verdict stay pending")
	case providers.IsFailed(llm):
		notes = append(notes, fmt.Sprintf("the language model is unavailable (%s): pairs that need a verdict stay pending", llm.Name()))
	case !netloc.Local(providers.EndpointOf(llm)):
		notes = append(notes, fmt.Sprintf("the language model (%s) is not local: deferred, pairs that need a verdict stay pending", llm.Name()))
	default:
		adj = entitymerge.LLMAdjudicator{LLM: llm}
	}
	return emb, adj, notes
}

// defaultEmbedder embeds with the registry's default model through its
// provider, once resolved for the pass. Model reports why there is none:
// no default model, no provider, a provider that is not local.
type defaultEmbedder struct {
	m    *entityModels
	once sync.Once
	id   string
	prov providers.EmbeddingProvider
	err  error
}

func (e *defaultEmbedder) resolve(ctx context.Context) {
	e.once.Do(func() {
		reg, err := embregistry.ForDriver(e.m.driver)
		if err != nil {
			e.err = err
			return
		}
		model, err := reg.Default(ctx)
		if errors.Is(err, embregistry.ErrNoDefaultModel) {
			e.err = errors.New("no default embedding model; register one with 'ctxt embeddings register'")
			return
		}
		if err != nil {
			e.err = err
			return
		}
		if e.m.resolver == nil {
			e.err = errors.New("no embedding provider resolver")
			return
		}
		p, err := embeddings.NewProviderResolver(e.m.resolver).ForModel(ctx, *model)
		if err != nil {
			e.err = fmt.Errorf("model %s: %w", model.ModelID, err)
			return
		}
		if !netloc.Local(providers.EndpointOf(p)) {
			e.err = fmt.Errorf("model %s is not local: deferred", model.ModelID)
			return
		}
		e.id, e.prov = model.ModelID, p
	})
}

// Model implements entitymerge.Embedder.
func (e *defaultEmbedder) Model(ctx context.Context) (string, error) {
	e.resolve(ctx)
	return e.id, e.err
}

// Embed implements entitymerge.Embedder.
func (e *defaultEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	e.resolve(ctx)
	if e.err != nil {
		return nil, e.err
	}
	return e.prov.Embed(ctx, text)
}
