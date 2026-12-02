package podexec

import (
	"context"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
)

// RunRequest is the pod's side of Execute: it runs Stage 1 of req.Job
// against the built-in pipelines plus the stored definitions the request
// carries. A pod has no store and no installed steps, so a stored pipeline
// that needs an installed step fails the job, permanently, naming the step.
func RunRequest(ctx context.Context, req jobs.DraftJobRequest) jobs.DraftJobResult {
	reg := builtins.Registry()
	if len(req.Pipelines) > 0 {
		var opts builtins.BuildOpts
		for i := range req.Pipelines {
			if _, err := builtins.BuildStored(&req.Pipelines[i], opts); err != nil {
				return jobs.DraftJobResult{Permanent: true, Error: err.Error()}
			}
		}
		reg = builtins.WithStored(reg, builtins.DefinitionSource(req.Pipelines), opts)
	}
	draft, err := jobs.RunDraft(ctx, reg, &req.Job, req.MaxHops)
	if err != nil {
		return jobs.DraftJobResult{Permanent: pipeline.IsPermanent(err), Error: err.Error()}
	}
	return jobs.DraftJobResult{Draft: draft}
}
