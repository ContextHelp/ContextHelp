package cmd

import (
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// The embedding resolver carries providers.local_hosts, so an embedding
// call to a declared host is priced as local.
func TestEmbeddingResolverCarriesLocalHosts(t *testing.T) {
	prev := cfg
	t.Cleanup(func() { cfg = prev })
	cfg = &config.Config{Providers: config.ProvidersConfig{LocalHosts: []string{"ollama", ".lan"}}}
	if got := newEmbeddingResolver().LocalHosts; !slices.Equal(got, []string{"ollama", ".lan"}) {
		t.Errorf("resolver LocalHosts = %v, want [ollama .lan]", got)
	}
}
