package providers_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"hop.top/aim"
	kitllm "hop.top/kit/go/ai/llm"
	"hop.top/kit/go/core/breaker"
	"hop.top/kit/go/core/netpolicy"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/providertest"
)

// servedCatalog is a models.dev catalog an httptest server serves to kit's
// default registry, into a cache under the test's temp dir.
type servedCatalog struct {
	hits   atomic.Int32
	price  atomic.Value // what openai/gpt-x costs per input token
	status atomic.Int32 // the status the server answers with
	srv    *httptest.Server
}

// useServedCatalog makes kit's default registry read the catalog a test
// server serves; ttlZero makes every cache stale at once. The source has
// a breaker of its own, so a failure here trips no other test's.
func useServedCatalog(t *testing.T, ttlZero bool) *servedCatalog {
	t.Helper()
	c := &servedCatalog{}
	c.price.Store(1.0)
	c.status.Store(http.StatusOK)
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c.hits.Add(1)
		if code := int(c.status.Load()); code != http.StatusOK {
			http.Error(w, "down", code)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]*aim.Provider{
			"openai": {ID: "openai", Name: "OpenAI", Models: map[string]*aim.Model{
				"gpt-x": {ID: "gpt-x", Cost: &aim.Cost{Input: c.price.Load().(float64), Output: 1}},
			}},
		})
	}))
	t.Cleanup(c.srv.Close)
	opts := []aim.CacheOption{aim.WithCacheDir(t.TempDir())}
	if ttlZero {
		opts = append(opts, aim.WithTTL(1)) // every cache is stale at once
	}
	name := "catalog-test-" + t.Name()
	b := breaker.New(name)
	t.Cleanup(func() { breaker.Unregister(name) })
	src := &aim.ModelsDevSource{URL: c.srv.URL, Client: c.srv.Client(), Breaker: b}
	reg := aim.NewRegistry(aim.WithSource(src), aim.WithCacheOpts(opts...))
	kitllm.SetDefaultRegistry(func(context.Context) (*aim.Registry, error) { return reg, nil })
	t.Cleanup(kitllm.ResetDefaultRegistry)
	return c
}

// A missing catalog is fetched, and prices read it; a fresh one is not
// fetched again.
func TestRefreshCatalogFillsMissingCache(t *testing.T) {
	c := useServedCatalog(t, false)
	ctx := context.Background()
	gptX := providers.Target{Backend: "openai", Model: "gpt-x"}
	if gptX.Priced(ctx, nil) {
		t.Fatal("fixture: no catalog cached yet, nothing priced")
	}
	if fetched, err := providers.RefreshCatalog(ctx, false); err != nil || !fetched {
		t.Fatalf("refresh: fetched %v, %v", fetched, err)
	}
	if !gptX.Priced(ctx, nil) {
		t.Error("the refreshed catalog prices gpt-x")
	}
	if fetched, err := providers.RefreshCatalog(ctx, false); err != nil || fetched {
		t.Fatalf("second refresh: fetched %v, %v; want nothing fetched", fetched, err)
	}
	if c.hits.Load() != 1 {
		t.Errorf("fetches = %d, want 1: a fresh cache is not fetched again", c.hits.Load())
	}
}

// A forced refresh fetches a fresh cache again.
func TestRefreshCatalogForceFetchesFreshCache(t *testing.T) {
	c := useServedCatalog(t, false)
	ctx := context.Background()
	if _, err := providers.RefreshCatalog(ctx, false); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	c.price.Store(7.0)
	if fetched, err := providers.RefreshCatalog(ctx, true); err != nil || !fetched {
		t.Fatalf("forced refresh: fetched %v, %v", fetched, err)
	}
	if c.hits.Load() != 2 {
		t.Errorf("fetches = %d, want 2", c.hits.Load())
	}
	if p, _ := kitllm.PriceOf(ctx, "openai", "gpt-x"); p.Input != 7 {
		t.Errorf("input price = %v, want the re-fetched 7", p.Input)
	}
}

// A stale catalog already read is fetched again and the new prices are
// the ones read.
func TestRefreshCatalogReplacesStaleCache(t *testing.T) {
	c := useServedCatalog(t, true)
	ctx := context.Background()
	if _, err := providers.RefreshCatalog(ctx, false); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if p, ok := kitllm.PriceOf(ctx, "openai", "gpt-x"); !ok || p.Input != 1 {
		t.Fatalf("fixture: price = %+v, %v", p, ok)
	}
	c.price.Store(5.0)
	if _, err := providers.RefreshCatalog(ctx, false); err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if p, _ := kitllm.PriceOf(ctx, "openai", "gpt-x"); p.Input != 5 {
		t.Errorf("input price = %v, want the refreshed 5", p.Input)
	}
}

// A stale catalog whose refresh fails is an error, whether the source
// answers 500 or cannot be reached at all (aim then serves the stale cache
// without one): prices still read the cached catalog.
func TestRefreshCatalogStaleRefreshFails(t *testing.T) {
	for name, fail := range map[string]func(*servedCatalog){
		"500":         func(c *servedCatalog) { c.status.Store(http.StatusInternalServerError) },
		"unreachable": func(c *servedCatalog) { c.srv.Close() },
	} {
		t.Run(name, func(t *testing.T) {
			c := useServedCatalog(t, true)
			ctx := context.Background()
			if _, err := providers.RefreshCatalog(ctx, false); err != nil {
				t.Fatalf("fixture refresh: %v", err)
			}
			fail(c)
			fetched, err := providers.RefreshCatalog(ctx, false)
			if !errors.Is(err, providers.ErrCatalogUnavailable) || fetched {
				t.Fatalf("fetched %v, err = %v; want ErrCatalogUnavailable", fetched, err)
			}
			if _, ok := kitllm.PriceOf(ctx, "openai", "gpt-x"); !ok {
				t.Error("the cached catalog still prices gpt-x")
			}
		})
	}
}

// --offline fetches nothing: a missing or stale catalog is an error, a
// fresh one is fine as it is.
func TestRefreshCatalogOffline(t *testing.T) {
	for name, tc := range map[string]struct {
		seed, ttlZero, wantErr bool
	}{
		"missing": {false, false, true},
		"stale":   {true, true, true},
		"fresh":   {true, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			c := useServedCatalog(t, tc.ttlZero)
			if tc.seed {
				if _, err := providers.RefreshCatalog(context.Background(), false); err != nil {
					t.Fatalf("seed: %v", err)
				}
			}
			seeded := c.hits.Load()
			_, err := providers.RefreshCatalog(netpolicy.WithOffline(context.Background(), true), false)
			if tc.wantErr != errors.Is(err, netpolicy.ErrOffline) {
				t.Fatalf("err = %v, want ErrOffline %v", err, tc.wantErr)
			}
			if tc.wantErr && !errors.Is(err, providers.ErrCatalogUnavailable) {
				t.Errorf("err = %v, want ErrCatalogUnavailable", err)
			}
			if c.hits.Load() != seeded {
				t.Errorf("fetches = %d, want none offline", c.hits.Load()-seeded)
			}
		})
	}
}

// Priced applies the rule a completed call is charged by.
func TestLLMTargetPriced(t *testing.T) {
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-x", Input: 1, Output: 1})
	ctx := context.Background()
	for _, tc := range []struct {
		t    providers.Target
		want bool
	}{
		{providers.Target{Backend: "openai", Model: "gpt-x"}, true},
		{providers.Target{Backend: "openai", Model: "gpt-y"}, false},
		{providers.Target{Backend: "ollama", Model: "m", Endpoint: "http://127.0.0.1:11434"}, true},
		{providers.Target{Backend: "ollama", Model: "m", Endpoint: "https://ollama.example.com"}, false},
		{providers.Target{Backend: "openai-compatible", Model: "m", Endpoint: "http://127.0.0.1:8080/v1"}, true},
		{providers.Target{Backend: "openai-compatible", Model: "m", Endpoint: "https://llm.example.com/v1"}, false},
	} {
		if got := tc.t.Priced(ctx, nil); got != tc.want {
			t.Errorf("%+v: Priced = %v, want %v", tc.t, got, tc.want)
		}
	}
}

// A server on a host providers.local_hosts declares local is free, so
// priced, and needs no catalog price; not declared, it is a remote server
// of the operator's, unpriced. A proxy that would carry the call makes it
// remote again.
func TestTargetPricedDeclaredLocalHosts(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "no_proxy", "all_proxy"} {
		t.Setenv(k, "")
	}
	providertest.UseCatalog(t, providertest.Price{Scheme: "openai", Model: "gpt-x", Input: 1, Output: 1})
	ctx := context.Background()
	hosts := []string{"ollama", ".lan"}
	for _, tc := range []struct {
		t        providers.Target
		hosts    []string
		priced   bool
		needsCat bool
	}{
		{providers.Target{Backend: "ollama", Model: "m", Endpoint: "http://ollama:11434"}, nil, false, false},
		{providers.Target{Backend: "ollama", Model: "m", Endpoint: "http://ollama:11434"}, hosts, true, false},
		{providers.Target{Backend: "ollama", Model: "m", Endpoint: "http://GPU.lan.:11434"}, hosts, true, false},
		{providers.Target{Backend: "ollama", Model: "m", Endpoint: "http://lan:11434"}, hosts, false, false},
		{providers.Target{Backend: "openai-compatible", Model: "m", Endpoint: "http://gpu.lan:8080/v1"}, nil, false, false},
		{providers.Target{Backend: "openai-compatible", Model: "m", Endpoint: "http://gpu.lan:8080/v1"}, hosts, true, false},
		{providers.Target{Backend: "openai", Model: "gpt-y", Endpoint: "http://gpu.lan:8080/v1"}, nil, false, true},
		{providers.Target{Backend: "openai", Model: "gpt-y", Endpoint: "http://gpu.lan:8080/v1"}, hosts, true, false},
	} {
		if got := tc.t.Priced(ctx, tc.hosts); got != tc.priced {
			t.Errorf("%+v, local_hosts %v: Priced = %v, want %v", tc.t, tc.hosts, got, tc.priced)
		}
		if got := tc.t.NeedsCatalogPrice(tc.hosts); got != tc.needsCat {
			t.Errorf("%+v, local_hosts %v: NeedsCatalogPrice = %v, want %v", tc.t, tc.hosts, got, tc.needsCat)
		}
	}
	t.Setenv("HTTP_PROXY", "http://proxy.example.net:3128")
	t.Setenv("http_proxy", "http://proxy.example.net:3128")
	if (providers.Target{Backend: "ollama", Model: "m", Endpoint: "http://ollama:11434"}).Priced(ctx, hosts) {
		t.Error("declared host behind a proxy priced as local")
	}
}
