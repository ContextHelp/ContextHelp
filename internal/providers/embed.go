package providers

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// ZeroVectorError is an embedding call answered with a vector whose
// components are all zero. Such a vector ranks nothing and is never
// stored, so the call failed.
type ZeroVectorError struct {
	Provider  string
	Dimension int
}

func (e *ZeroVectorError) Error() string {
	return fmt.Sprintf("%s returned an all-zero vector (%d dimensions)", e.Provider, e.Dimension)
}

// embedTimeout bounds one embedding call, whatever the backend: a call that
// hangs would hold a worker or a migration for good. It covers the time the
// call waits in the model server, so it is no shorter than the limit of an
// LLM call that may be ahead of it there. A variable for the tests.
var embedTimeout time.Duration = llmCallTimeout

// Embed calls p.Embed, for at most embedTimeout, and fails an all-zero
// answer with a *ZeroVectorError. Whatever consumes a vector embeds through
// it, or through EmbedQuestion. A model that can be unloaded is reloaded and
// asked again first. An empty answer passes: the dimension checks of the
// callers judge it.
func Embed(ctx context.Context, p EmbeddingProvider, text string) ([]float32, error) {
	return embed(ctx, p, text, false)
}

// EmbedQuestion is Embed for a caller someone is waiting on: a zero answer
// fails at once, and the model is unloaded for the next call.
func EmbedQuestion(ctx context.Context, p EmbeddingProvider, text string) ([]float32, error) {
	return embed(ctx, p, text, true)
}

func embed(ctx context.Context, p EmbeddingProvider, text string, question bool) ([]float32, error) {
	callCtx, cancel := context.WithTimeout(ctx, embedTimeout)
	defer cancel()
	ask := func(text string) ([]float32, error) {
		vec, err := p.Embed(callCtx, text)
		if err == nil && len(vec) > 0 && !slices.ContainsFunc(vec, func(f float32) bool { return f != 0 }) {
			return nil, &ZeroVectorError{Provider: p.Name(), Dimension: len(vec)}
		}
		return vec, err
	}
	u, canUnload := p.(unloader)
	var gate *modelGate
	var seen uint64
	if canUnload {
		gate = gateFor(u)
		seen = gate.unloads.Load()
	}
	vec, err := ask(text)
	if canUnload && zeroAnswer(err) {
		if question {
			gate.drop(callCtx, u, seen)
		} else {
			vec, err = gate.recover(callCtx, u, seen, err, text, ask)
		}
	}
	if canUnload && err == nil {
		gate.failures.Store(0)
	}
	if err != nil {
		if !zeroAnswer(err) && callCtx.Err() != nil && ctx.Err() == nil {
			// Not wrapped: a deadline of ours is the provider's failure,
			// not the caller giving up.
			return nil, fmt.Errorf("%s gave no answer within %s: %s", p.Name(), embedTimeout, err.Error())
		}
		return nil, err
	}
	return vec, nil
}
