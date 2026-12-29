package providers_test

import (
	"context"
	"errors"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

type vectorProvider []float32

func (p vectorProvider) Embed(context.Context, string) ([]float32, error) { return p, nil }
func (p vectorProvider) Dimensions() int                                  { return len(p) }
func (p vectorProvider) Name() string                                     { return "fixed" }

func TestEmbed_ZeroVector(t *testing.T) {
	_, err := providers.Embed(context.Background(), vectorProvider{0, 0, 0}, "x")
	var zero *providers.ZeroVectorError
	if !errors.As(err, &zero) || zero.Dimension != 3 {
		t.Fatalf("err = %v, want a ZeroVectorError of 3 dimensions", err)
	}
	for _, v := range []vectorProvider{{0, 0, 0.1}, {-1, 0, 0}, {}} {
		if _, err := providers.Embed(context.Background(), v, "x"); err != nil {
			t.Errorf("%v: %v", []float32(v), err)
		}
	}
}

// A zero answer counts for the embedder's breaker like any failed call.
func TestEmbed_ZeroVectorOpensTheBreaker(t *testing.T) {
	b := providers.NewBreakers(providers.BreakersOptions{})
	defer b.Close()
	run := b.NewRun()
	defer run.Release()
	ctx := providers.WithRunGuard(context.Background(), run)

	var last error
	for range 100 {
		last = providers.GuardEmbed(ctx, func(ctx context.Context) error {
			_, err := providers.Embed(ctx, vectorProvider{0, 0}, "x")
			return err
		})
		if errors.Is(last, providers.ErrProviderUnavailable) {
			return
		}
	}
	t.Fatalf("breaker never opened; last error %v", last)
}
