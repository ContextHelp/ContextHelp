package service

// StoredContentSteps are the steps, of steps (a pipeline's step names in
// order), that a reanalysis on stored content runs, by the rules the
// reanalysis applies (storedContentStepIndices, network steps not
// allowed, as in `upgrade run`): the ones that decide an ingest, fetch,
// or only make sense on freshly acquired content are dropped. ok is false
// when the pipeline is not re-run at all: a step stages a container's
// items, or needs what a skipped fetch provides.
//
// Refusals that depend on the object (a step reading the source file of
// a given subtype, a generative provider missing at build) are not
// judged here: a pipeline they would refuse is still listed, so a check
// built on this is over-conservative for it, never under.
func StoredContentSteps(steps []string) (run []string, ok bool) {
	keep, err := storedContentStepIndices(steps, false)
	if err != nil {
		return nil, false
	}
	for _, i := range keep {
		run = append(run, steps[i])
	}
	return run, true
}
