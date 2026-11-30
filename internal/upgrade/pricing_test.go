package upgrade

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// unpricedReanalyzer makes, for every object, a call to a model no price
// covers, and reports it as the service does (UnpricedCalls).
type unpricedReanalyzer struct {
	mu     sync.Mutex
	calls  int
	warned []string
}

func (f *unpricedReanalyzer) ReanalyzeObject(ctx context.Context, _ string) (string, float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	warn, err := UnpricedCalls(ctx, []string{"llm openai/gpt-unpriced"})
	if err != nil {
		return "", 0.01, err
	}
	f.warned = append(f.warned, warn...)
	return "text.short@v1", 0, nil
}

// In a budgeted run, an object whose calls the budget cannot charge stops
// the run there, counted failed.
func TestWorker_BudgetedUnpricedCallStopsRun(t *testing.T) {
	db := fixtureDB(t)
	sel, err := ParseSelector("pipeline=text.short@v0")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	mgr := NewManager("")
	fake := &unpricedReanalyzer{}
	w := NewWorker(db, fake, mgr, nil)

	err = w.Run(context.Background(), sel, WorkerOpts{BudgetUSD: 10})
	if !errors.Is(err, ErrUnpricedModel) {
		t.Fatalf("err = %v, want ErrUnpricedModel", err)
	}
	if fake.calls != 1 {
		t.Errorf("calls = %d, want the run to stop at the first object", fake.calls)
	}
	if snap := mgr.Snapshot(); snap.State != StateFailed {
		t.Errorf("state = %q, want failed", snap.State)
	}
	if sum, _ := w.LastRun(); sum.Failed != 1 || sum.Processed != 0 {
		t.Errorf("summary = %+v, want the object counted failed", sum)
	}
}

// Without a budget the run goes on and each unpriced model is warned
// about once per run, not once per object.
func TestWorker_UnbudgetedUnpricedWarnsOncePerRun(t *testing.T) {
	db := fixtureDB(t)
	sel, err := ParseSelector("pipeline=text.short@v0")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	fake := &unpricedReanalyzer{}
	w := NewWorker(db, fake, NewManager(""), nil)

	if err := w.Run(context.Background(), sel, WorkerOpts{}); err != nil {
		t.Fatalf("run: %v", err)
	}
	if fake.calls < 2 {
		t.Fatalf("fixture: calls = %d, want at least 2 objects", fake.calls)
	}
	if len(fake.warned) != 1 {
		t.Errorf("warned = %v, want one warning for the model", fake.warned)
	}
}

// Outside a run (the daemon's re-derive) every unpriced model is warned
// about and nothing is refused.
func TestUnpricedCalls_OutsideRunWarnsAll(t *testing.T) {
	warn, err := UnpricedCalls(context.Background(), []string{"a/x", "b/y"})
	if err != nil || len(warn) != 2 {
		t.Fatalf("warn, err = %v, %v; want both, nil", warn, err)
	}
}
