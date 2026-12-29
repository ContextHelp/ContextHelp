package steps

import (
	"context"
	"slices"
	"testing"
)

// zeroWhen answers an all-zero vector for the texts it matches.
type zeroWhen func(text string) bool

func (p zeroWhen) Embed(_ context.Context, text string) ([]float32, error) {
	if p(text) {
		return []float32{0, 0}, nil
	}
	return []float32{1, 1}, nil
}
func (zeroWhen) Dimensions() int { return 2 }
func (zeroWhen) Name() string    { return "zero" }

// A zero vector is no vector: the model is noted for repair, for the raw
// text and for the masked one.
func TestEmbeddingGenerator_ZeroVector(t *testing.T) {
	for name, c := range map[string]struct {
		zero     zeroWhen
		variants int
		failed   []string
	}{
		"raw":    {zero: func(string) bool { return true }, failed: []string{"fixture@1"}},
		"masked": {zero: func(s string) bool { return s == "Sarah leads ops at Acme" }, variants: 1, failed: []string{"fixture@1"}},
		"none":   {zero: func(string) bool { return false }, variants: 2},
	} {
		t.Run(name, func(t *testing.T) {
			step := NewEmbeddingGenerator(maskedModels(), fixedResolver{p: c.zero}, WithMaskedVariant(true))
			got, err := step.Run(context.Background(), classedDraft())
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Vectors) != c.variants || !slices.Equal(got.Unembedded, c.failed) {
				t.Fatalf("vectors %d failed %v, want %d and %v", len(got.Vectors), got.Unembedded, c.variants, c.failed)
			}
		})
	}
}
