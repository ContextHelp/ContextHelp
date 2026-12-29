package cmd

import (
	"fmt"
	"os"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/migrate"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/upgrade"
)

// handleEmbeddingsMigrate registers the embedding migration job handler
// (`ctxt embeddings migrate --to <model_id>` enqueues the job). Progress
// goes to the daemon's upgrade status, so `ctxt upgrade status` and the
// CLI banner show it. Without a readable model registry the handler is
// not registered and migration jobs stay queued.
func handleEmbeddingsMigrate(pool *jobs.WorkerPool, driver storage.StorageDriver, mgr *upgrade.Manager, bus kitbus.Bus, masked bool) {
	reg, err := registry.ForDriver(driver)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: embedding model registry unavailable; embedding migrations will not run: %v\n", err)
		return
	}
	runner := &migrate.Runner{
		Models:   reg,
		Objects:  driver.Objects(),
		Store:    driver.Embeddings(),
		Resolver: embeddings.NewProviderResolver(newEmbeddingResolver()),
		Progress: mgr,
		Bus:      bus,
		Jobs:     driver.Jobs(),
		Masked:   masked,
	}
	pool.Handle(migrate.JobType, runner.Handle)
}
