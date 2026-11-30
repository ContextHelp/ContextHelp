package providers

import (
	"context"
	"errors"
	"fmt"
	"time"

	"hop.top/aim"
	kitllm "hop.top/kit/go/ai/llm"
	"hop.top/kit/go/core/netpolicy"
)

// ErrCatalogUnavailable marks a model catalog that could not be brought up
// to date: --offline kept it from being fetched, or the fetch failed, and
// what is cached (if anything) is all prices can read.
var ErrCatalogUnavailable = errors.New("model catalog unavailable")

// aimDefaultTTL is how long aim keeps a cached catalog when neither the
// cache nor its metadata says otherwise.
const aimDefaultTTL = 24 * time.Hour

// RefreshCatalog brings up to date the model catalog that prices LLM calls
// (the aim cache of kit's default registry, under the XDG cache dir).
// Without force a fresh cache, as aim judges by its TTL, is left as it is
// and nothing is fetched, offline or not; force fetches whatever the
// cache's age. fetched reports whether a new catalog was read, in which
// case prices read it from now on.
//
// err wraps ErrCatalogUnavailable when a fetch was due and none came: a
// context marked offline fetches nothing (err wraps netpolicy.ErrOffline
// too), and a failed fetch leaves the cache as it was. aim serves a stale
// cache on a network error without saying so; the cache's age after the
// fetch tells, and a forced fetch that did not renew it is a failure too.
func RefreshCatalog(ctx context.Context, force bool) (fetched bool, err error) {
	reg, err := kitllm.Default(ctx)
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrCatalogUnavailable, err)
	}
	cache := reg.Cache()
	before := cache.Meta()
	if !force && catalogFresh(cache, before) {
		return false, nil
	}
	if netpolicy.IsOffline(ctx) {
		return false, fmt.Errorf("%w: catalog %s, not refreshed: %w", ErrCatalogUnavailable, catalogState(cache, before), netpolicy.ErrOffline)
	}
	_, refreshErr := cache.Refresh(ctx, force)
	after := cache.Meta()
	if after.Present && after.LastFetch.After(before.LastFetch) {
		// kit keeps the catalog it last read for the registry in memory;
		// installing the same registry again makes prices read the new one.
		kitllm.SetDefaultRegistry(func(context.Context) (*aim.Registry, error) { return reg, nil })
		return true, nil
	}
	if refreshErr != nil {
		return false, fmt.Errorf("%w: refresh: %w", ErrCatalogUnavailable, refreshErr)
	}
	return false, fmt.Errorf("%w: catalog %s; refresh failed", ErrCatalogUnavailable, catalogState(cache, before))
}

// catalogFresh reports whether the cache meta describes is younger than
// its TTL: the one aim recorded with it, else the cache's own, else aim's
// default.
func catalogFresh(cache *aim.Cache, meta aim.Meta) bool {
	if !meta.Present {
		return false
	}
	ttl := meta.TTL
	if ttl <= 0 {
		ttl = cache.TTL
	}
	if ttl <= 0 {
		ttl = aimDefaultTTL
	}
	return time.Since(meta.LastFetch) < ttl
}

// catalogState names the state of the cache meta describes, for a message.
func catalogState(cache *aim.Cache, meta aim.Meta) string {
	switch {
	case !meta.Present:
		return "missing"
	case catalogFresh(cache, meta):
		return "cached"
	}
	return "stale"
}
