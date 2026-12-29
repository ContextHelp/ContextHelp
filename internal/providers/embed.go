package providers

import (
	"context"
	"fmt"
	"slices"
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

// Embed calls p.Embed and fails an all-zero answer with a
// *ZeroVectorError. Whatever consumes a vector embeds through it. An empty
// answer passes: the dimension checks of the callers judge it.
func Embed(ctx context.Context, p EmbeddingProvider, text string) ([]float32, error) {
	vec, err := p.Embed(ctx, text)
	if err != nil {
		return nil, err
	}
	if len(vec) > 0 && !slices.ContainsFunc(vec, func(f float32) bool { return f != 0 }) {
		return nil, &ZeroVectorError{Provider: p.Name(), Dimension: len(vec)}
	}
	return vec, nil
}
