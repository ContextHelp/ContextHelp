package pipeline

import "slices"

// InstalledStep marks an installed step (out of process, inserted by a
// pipeline override): code the preview does not vouch for.
type InstalledStep interface {
	Installed()
}

// PreviewSafe marks a built-in step a capture preview may run. A step
// declares it only when it runs in process, calls no model, stores and
// enqueues nothing, and, when it reaches the network, dials through the
// safefetch guard, reads under the response size cap and, under
// safefetch.WithHostOnlyLogs, logs and reports the host it fetched only.
type PreviewSafe interface {
	PreviewSafe()
}

func isInstalled(step PipelineStep) bool {
	for _, s := range unwrapped(step) {
		if _, ok := s.(InstalledStep); ok {
			return true
		}
	}
	return false
}

func isPreviewSafe(step PipelineStep) bool {
	for _, s := range unwrapped(step) {
		if _, ok := s.(PreviewSafe); ok {
			return true
		}
	}
	return false
}

// previewable reports whether a preview may run step: it carries the
// PreviewSafe marker (looked up through overrides), and is not installed,
// not opaque (OpaqueStep: it may call providers it does not report, such
// as a browser fetcher) and declares no model resource. The marker is the
// allow list; the rest holds even for a step marked by mistake.
func previewable(step PipelineStep) bool {
	if !isPreviewSafe(step) || isInstalled(step) || isOpaque(step) {
		return false
	}
	res := step.Contract().Resources
	return !slices.Contains(res, ResourceLLM) && !slices.Contains(res, ResourceEmbedding) && !slices.Contains(res, ResourceVision)
}

// FetchStage returns the leading steps of p a capture preview may run:
// every step before the first one that is not previewable (see
// PreviewSafe). fetchStep names the first step in that run that reaches
// the network. A pipeline with no network step in the run has no fetch
// stage: stage is nil.
//
// Running the stage computes what the pipeline would fetch and keep
// without any model call; like RunSteps, it writes nothing.
func FetchStage(p *Pipeline) (stage *Pipeline, fetchStep string) {
	var steps []PipelineStep
	for _, s := range p.Steps {
		if !previewable(s) {
			break
		}
		if fetchStep == "" && slices.Contains(s.Contract().Resources, ResourceNetwork) {
			fetchStep = s.Name()
		}
		steps = append(steps, s)
	}
	if fetchStep == "" {
		return nil, ""
	}
	return &Pipeline{PipelineName: p.PipelineName, Description: p.Description, Steps: steps}, fetchStep
}
