package cmd

import (
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/server/stack"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// handleClaimLink registers the claim-link job handler (ADR-087 section
// 3): the job the ingest worker queues for an object whose pipeline left
// claims. It runs with this instance's local models and writes the links
// and the link_truncated flag as the system.
func handleClaimLink(pool *jobs.WorkerPool, st *stack.Stack, driver storage.StorageDriver, cfg *config.Config) {
	l := &jobs.ClaimLinker{
		Objects: systemReprocessObjects{svc: st.Service},
		Driver:  storage.System(driver),
		Models:  st.ClaimLinkModels,
		Config:  func() config.ClaimLinkConfig { return cfg.Knowledge.Claims.Link },
	}
	pool.Handle(jobs.ClaimLinkJobType, l.Handle)
}
