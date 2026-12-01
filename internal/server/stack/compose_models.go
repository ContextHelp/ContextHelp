package stack

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// composeReplyTokens caps the reply of one writer call where the provider
// honours a token limit; the call's own deadline covers the rest.
const composeReplyTokens = 3072

var _ service.ComposeModels = (*entityModels)(nil)

// ComposeModel implements service.ComposeModels with the configured
// language model. Unlike the entity merge and the claim linker, a hosted
// model is supplied: compose sends passages to it on every request, so the
// service applies the owner, price, budget and content-class rules before
// a call (ADR-087 section 5); here the model is only described.
func (m *entityModels) ComposeModel(_ context.Context) service.ComposeModel {
	if m.factory == nil {
		return service.ComposeModel{Why: "no provider factory: the language model is unavailable"}
	}
	llm := m.factory.LLM()
	switch {
	case llm == nil || providers.IsStub(llm):
		return service.ComposeModel{Why: "no language model is configured"}
	case providers.IsFailed(llm):
		return service.ComposeModel{Why: fmt.Sprintf("the language model is unavailable (%s)", llm.Name())}
	}
	cm := service.ComposeModel{
		LLM:    providers.WithMaxTokens(llm, composeReplyTokens),
		Scheme: llm.Name(),
		Local:  netloc.Local(providers.EndpointOf(llm)),
	}
	if mm, ok := llm.(interface{ Model() string }); ok {
		cm.Model = mm.Model()
	}
	cm.Name = cm.Scheme
	if cm.Model != "" {
		cm.Name += "/" + cm.Model
	}
	return cm
}
