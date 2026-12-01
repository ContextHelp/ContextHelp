package stack

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
)

// claimLinkReplyTokens caps the reply of one judging call where the
// provider honours a token limit; the call's own deadline covers the rest.
const claimLinkReplyTokens = 1024

var _ jobs.ClaimLinkModels = (*entityModels)(nil)

// ClaimLinkModels implements jobs.ClaimLinkModels with the models the
// entity merge uses: the registry's default embedding model and the
// configured language model, each only when it runs on this machine or
// its private network (ADR-087: hosted models wait for consent).
func (m *entityModels) ClaimLinkModels(ctx context.Context) (claimlink.Embedder, claimlink.Generator, string, []string) {
	var notes []string
	emb := &defaultEmbedder{m: m}
	if _, err := emb.Model(ctx); err != nil {
		return nil, nil, "", append(notes, fmt.Sprintf("no embedding model: %v", err))
	}
	if m.factory == nil {
		return nil, nil, "", append(notes, "no provider factory: the language model is unavailable")
	}
	llm := m.factory.LLM()
	switch {
	case llm == nil || providers.IsStub(llm):
		return nil, nil, "", append(notes, "no language model is configured")
	case providers.IsFailed(llm):
		return nil, nil, "", append(notes, fmt.Sprintf("the language model is unavailable (%s)", llm.Name()))
	case !netloc.Local(providers.EndpointOf(llm)):
		return nil, nil, "", append(notes, fmt.Sprintf("the language model (%s) is not local: deferred", llm.Name()))
	}
	return emb, providers.WithMaxTokens(llm, claimLinkReplyTokens), llm.Name(), notes
}
