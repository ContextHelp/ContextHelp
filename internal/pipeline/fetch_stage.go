package pipeline

import "slices"

// InstalledStep marks an installed step (out of process, inserted by a
// pipeline override): code the preview does not vouch for.
type InstalledStep interface {
	Installed()
}

func isInstalled(step PipelineStep) bool {
	for _, s := range unwrapped(step) {
		if _, ok := s.(InstalledStep); ok {
			return true
		}
	}
	return false
}

// FetchStage returns the leading built-in steps of p that fetch and
// extract its source: every step before the first one that calls a model
// (declares ResourceLLM, ResourceEmbedding or ResourceVision) or is
// installed (InstalledStep, looked up through overrides). fetchStep names the
// first step in that run that reaches the network. A pipeline with no
// network step in the run has no fetch stage: stage is nil.
//
// Running the stage computes what the pipeline would fetch and keep
// without any model call; like RunSteps, it writes nothing.
func FetchStage(p *Pipeline) (stage *Pipeline, fetchStep string) {
	var steps []PipelineStep
	for _, s := range p.Steps {
		if isInstalled(s) {
			break
		}
		res := s.Contract().Resources
		if slices.Contains(res, ResourceLLM) || slices.Contains(res, ResourceEmbedding) || slices.Contains(res, ResourceVision) {
			break
		}
		if fetchStep == "" && slices.Contains(res, ResourceNetwork) {
			fetchStep = s.Name()
		}
		steps = append(steps, s)
	}
	if fetchStep == "" {
		return nil, ""
	}
	return &Pipeline{PipelineName: p.PipelineName, Description: p.Description, Steps: steps}, fetchStep
}
