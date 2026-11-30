package providertest

import (
	"context"
	"testing"

	"hop.top/aim"
	kitllm "hop.top/kit/go/ai/llm"
)

// Price is one model's catalog rate per million tokens; CacheRead and
// CacheWrite are its prompt-cache rates (0: none).
type Price struct {
	Scheme, Model         string
	Input, Output         float64
	CacheRead, CacheWrite float64
}

// UseCatalog makes the model catalog that prices LLM calls hold exactly
// prices, from a cache under t's temp dir, for the rest of the test. No
// catalog is fetched and the user's cache is never read. Tests that call
// it must not run in parallel: the catalog is process-wide.
func UseCatalog(t testing.TB, prices ...Price) {
	t.Helper()
	byScheme := map[string]*aim.Provider{}
	for _, p := range prices {
		pr, ok := byScheme[p.Scheme]
		if !ok {
			pr = &aim.Provider{ID: p.Scheme, Name: p.Scheme, Models: map[string]*aim.Model{}}
			byScheme[p.Scheme] = pr
		}
		pr.Models[p.Model] = &aim.Model{ID: p.Model, Cost: &aim.Cost{Input: p.Input, Output: p.Output, CacheRead: p.CacheRead, CacheWrite: p.CacheWrite}}
	}
	reg := aim.NewRegistry(
		aim.WithSource(catalogSource(byScheme)),
		aim.WithCacheOpts(aim.WithCacheDir(t.TempDir())),
	)
	if err := reg.Refresh(context.Background()); err != nil {
		t.Fatalf("seed catalog: %v", err)
	}
	kitllm.SetDefaultRegistry(func(context.Context) (*aim.Registry, error) { return reg, nil })
	t.Cleanup(kitllm.ResetDefaultRegistry)
}

type catalogSource map[string]*aim.Provider

func (s catalogSource) Fetch(context.Context) (map[string]*aim.Provider, error) {
	out := make(map[string]*aim.Provider, len(s))
	for id, p := range s {
		cp := *p
		out[id] = &cp
	}
	return out, nil
}
