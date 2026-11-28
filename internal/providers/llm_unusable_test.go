package providers

import (
	"context"
	"errors"
	"testing"
)

// cutOffLLM answers like a provider whose model stopped at its output
// limit: it signals the reply as unusable rather than returning it.
type cutOffLLM struct{}

func (cutOffLLM) Name() string { return "cutoff" }
func (cutOffLLM) Generate(context.Context, string) (string, error) {
	return "", &UnusableReplyError{Step: "cutoff llm", Why: "reply cut off at the output limit", Provider: "llm"}
}

// A reply the model cut off at its output limit is the provider answering,
// not an outage: a provider signals it with an UnusableReplyError, and the
// recorder takes it as an unusable reply for this input, never as a failed
// call.
func TestRecordedLLMTruncatedReplyIsUnusable(t *testing.T) {
	llm := recordLLM(cutOffLLM{})
	ctx, rec := WithCallRecorder(context.Background())
	out, err := llm.Generate(ctx, "p")
	var unusable *UnusableReplyError
	if !errors.As(err, &unusable) || unusable.Provider != "llm" {
		t.Fatalf("err = %v, want an UnusableReplyError of kind llm", err)
	}
	if out != "" {
		t.Errorf("reply = %q, want none from a cut-off answer", out)
	}
	var callErr *CallError
	if errors.As(rec.Err(), &callErr) {
		t.Errorf("recorder holds a CallError: %v", rec.Err())
	}
	if !errors.As(rec.Err(), &unusable) {
		t.Errorf("recorder = %v, want the unusable reply", rec.Err())
	}
	if rec.Calls()["llm"] != 0 {
		t.Errorf("a cut-off reply counted as a completed call: %v", rec.Calls())
	}
}

type countingLLM struct{ calls int }

func (c *countingLLM) Name() string { return "count" }
func (c *countingLLM) Generate(context.Context, string) (string, error) {
	c.calls++
	return "ok", nil
}

// Once a run has an unusable reply on record, its recorded LLM makes no
// further call: the object fails anyway, and the calls only cost time.
func TestRecordedLLMStopsAfterAnUnusableReply(t *testing.T) {
	inner := &countingLLM{}
	llm := recordLLM(inner)
	ctx, rec := WithCallRecorder(context.Background())
	if _, err := llm.Generate(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	ReportUnusableReply(ctx, "tagger", "empty tag list")
	_, err := llm.Generate(ctx, "p")
	if !errors.Is(err, ErrSkippedAfterUnusableReply) {
		t.Fatalf("err = %v, want ErrSkippedAfterUnusableReply", err)
	}
	if inner.calls != 1 {
		t.Errorf("provider called %d times, want 1", inner.calls)
	}
	var callErr *CallError
	if errors.As(rec.Err(), &callErr) {
		t.Errorf("the skip was recorded as a call failure: %v", rec.Err())
	}
	// Another context, another run: calls go through.
	if _, err := llm.Generate(context.Background(), "p"); err != nil || inner.calls != 2 {
		t.Errorf("a fresh context was held back: %v, %d calls", err, inner.calls)
	}
}
