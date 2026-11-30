package upgrade

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// ErrUnpricedModel marks a reanalysis in a budgeted run that made a model
// call (llm, vision, summarization or embedding) the budget cannot charge:
// a hosted model the catalog has no price for, an operator's own server
// off this machine and network, or a hosted reply that reported no usage.
// The object is left as stored and the run stops: its cost is not known.
var ErrUnpricedModel = errors.New("model call has no known price, so the budget cannot charge it")

// runPricing is how a run treats calls a budget cannot charge: a budgeted
// run refuses them, any run warns once per model.
type runPricing struct {
	budgeted bool
	mu       sync.Mutex
	warned   map[string]bool
}

type runPricingKey struct{}

// WithRunPricing returns ctx carrying a run's pricing; budgeted refuses
// unpriced calls.
func WithRunPricing(ctx context.Context, budgeted bool) context.Context {
	return context.WithValue(ctx, runPricingKey{}, &runPricing{budgeted: budgeted, warned: map[string]bool{}})
}

// UnpricedCalls is what a reanalysis does with the calls it made to models
// (named "role backend/model", see providers.CallUsage.Name) that no price
// covers. In a budgeted run it is an
// error wrapping ErrUnpricedModel naming them. Otherwise warn is the ones
// not yet warned about in this run, to be logged once; outside a run,
// every one of them.
func UnpricedCalls(ctx context.Context, models []string) (warn []string, err error) {
	if len(models) == 0 {
		return nil, nil
	}
	p, ok := ctx.Value(runPricingKey{}).(*runPricing)
	if !ok {
		return models, nil
	}
	if p.budgeted {
		return nil, fmt.Errorf("%w: %s", ErrUnpricedModel, strings.Join(models, ", "))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, m := range models {
		if !p.warned[m] {
			p.warned[m] = true
			warn = append(warn, m)
		}
	}
	return warn, nil
}
