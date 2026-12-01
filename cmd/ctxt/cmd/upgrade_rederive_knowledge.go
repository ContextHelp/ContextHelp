package cmd

import (
	"context"
	"io"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/rederive"
	"github.com/ideacrafterslabs/ctxt/internal/server/stack"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// rederiveModels holds the local models of the knowledge steps once the
// store is open: the service runs the merge pass with them, the claim
// linker with the same ones.
type rederiveModels struct{ m stack.KnowledgeModels }

// serviceOptions are the service options that give the merge pass its
// models; the models are built from the driver the command opened.
func (r *rederiveModels) serviceOptions(warn io.Writer) func(storage.StorageDriver) []service.Option {
	return func(driver storage.StorageDriver) []service.Option {
		secrets := secretStore(warn)
		r.m = stack.NewKnowledgeModels(driver, newEmbeddingResolver(), providers.NewFactory(cfg.Providers, secrets))
		return []service.Option{service.WithEntityModels(r.m)}
	}
}

// ownerObjects reads and writes objects for the claim linker as the
// owner at the terminal.
type ownerObjects struct{ svc *service.Service }

func (o ownerObjects) GetObject(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	return o.svc.GetObject(asOwner(ctx), id)
}

func (o ownerObjects) UpdateObject(ctx context.Context, obj *storage.KnowledgeObject) error {
	return o.svc.UpdateObject(asOwner(ctx), obj)
}

var _ jobs.ClaimLinkObjects = ownerObjects{}

// knowledge is the knowledge steps of the re-derive in this process: the
// claim linker runs in the command (no daemon runs it), the merge pass is
// the service's.
func (r *rederiveModels) knowledge(ctx context.Context, svc *service.Service) *rederive.Knowledge {
	driver := svc.Store(asOwner(ctx))
	linker := &jobs.ClaimLinker{
		Objects: ownerObjects{svc}, Driver: storage.System(driver), Models: r.m,
		Config: func() config.ClaimLinkConfig { return cfg.Knowledge.Claims.Link },
	}
	return &rederive.Knowledge{
		Objects: driver.Objects(), Entities: driver.Entities(),
		Link: func(ctx context.Context, id string) (bool, []string, error) {
			_, ok, notes, err := linker.LinkObject(ctx, id)
			return ok, notes, err
		},
		Merge: func(ctx context.Context, dryRun bool) (entitymerge.Report, error) {
			return svc.SemanticMergeEntities(ctx, "", dryRun)
		},
		LinkConfig: cfg.Knowledge.Claims.Link,
	}
}
