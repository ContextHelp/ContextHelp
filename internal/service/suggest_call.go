package service

import (
	"context"
	"sync/atomic"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

// suggestCall is the model one suggestion request may ask. It records
// whether the draft was sent, and gives up at its context's end even
// when the provider does not: the caller gets the match-only rows on
// time and the late reply is dropped.
type suggestCall struct {
	llm    providers.LLMProvider
	hosted bool
	sent   atomic.Bool
}

var _ providers.LLMProvider = (*suggestCall)(nil)

type generated struct {
	reply string
	err   error
}

// Generate sends prompt to the model, bounded by ctx.
func (c *suggestCall) Generate(ctx context.Context, prompt string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	c.sent.Store(true)
	done := make(chan generated, 1)
	go func() {
		reply, err := c.llm.Generate(ctx, prompt)
		done <- generated{reply, err}
	}()
	select {
	case g := <-done:
		return g.reply, g.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Name is the wrapped model's.
func (c *suggestCall) Name() string { return c.llm.Name() }

// Unwrap is the wrapped model (providers.IsStub, LLMUsable).
func (c *suggestCall) Unwrap() providers.LLMProvider { return c.llm }

// used is the model the draft was sent to: SuggestModelNone when it was
// not (no model, or none of the steps asked it).
func (c *suggestCall) used() string {
	switch {
	case c == nil || !c.sent.Load():
		return SuggestModelNone
	case c.hosted:
		return SuggestModelHosted
	}
	return SuggestModelLocal
}

// kind is the model's kind whether or not a draft was sent:
// SuggestModelNone for no model.
func (c *suggestCall) kind() string {
	switch {
	case c == nil:
		return SuggestModelNone
	case c.hosted:
		return SuggestModelHosted
	}
	return SuggestModelLocal
}
