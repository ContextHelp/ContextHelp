package pipeline

import "slices"

// FetchStage returns the leading steps of p that fetch and extract its
// source: every step before the first one that calls a model (declares
// ResourceLLM, ResourceEmbedding or ResourceVision). fetchStep names the
// first step in that run that reaches the network. A pipeline with no
// network step in the run has no fetch stage: stage is nil.
//
// Running the stage computes what the pipeline would fetch and keep
// without any model call; like RunSteps, it writes nothing.
func FetchStage(p *Pipeline) (stage *Pipeline, fetchStep string) {
	var steps []PipelineStep
	for _, s := range p.Steps {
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
