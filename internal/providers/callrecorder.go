package providers

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	kitllm "hop.top/kit/go/ai/llm"

	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
	"github.com/ideacrafterslabs/ctxt/internal/providers/vision"
)

// A CallRecorder collects the failed calls of the LLM and vision
// providers a context's work made. Steps swallow a provider error (an
// outage must not fail an ingest), so the error never reaches the caller
// of the pipeline; a caller that must not act on a silently degraded
// result installs a recorder and asks it afterwards.
type CallRecorder struct {
	mu   sync.Mutex
	errs []error
	// calls counts the completed calls by kind (llm, vision, embedding).
	calls map[string]int
	// fetched are the hosts a fetch completed against.
	fetched map[string]bool
	// usage is the token usage of each completed model call (llm,
	// vision, summarization, embedding), in order.
	usage []CallUsage
}

// CallUsage is the token usage one completed model call reported, with the
// role that made it and the scheme and model that answered it.
type CallUsage struct {
	// Role is the provider role that made the call: vision, embedding or
	// summarization; "" for the llm role (and an LLM a summarizer calls).
	Role   string
	Scheme string
	Model  string
	// Local is set when the call went to a server on this machine or its
	// private network in place of the scheme's hosted API: it is free.
	Local bool
	// Unmetered is set when the reply reported no token usage: off this
	// machine and network, its cost is not known.
	Unmetered bool
	Usage     kitllm.Usage
}

// Name is the call's role, backend and model as a message names them (see
// CallName): "llm openai/gpt-x", "vision gemini/gemini-x".
func (u CallUsage) Name() string {
	role := u.Role
	if role == "" {
		role = roleLLM
	}
	return CallName(role, u.Scheme, u.Model)
}

// CallName is how a message names the calls of a provider role to a
// backend and model, the same up front and mid-run: "role backend/model",
// or "role backend" when no model is named.
func CallName(role, backend, model string) string {
	if model == "" {
		return role + " " + backend
	}
	return role + " " + backend + "/" + model
}

// Cost is the call's cost in USD at the model's catalog price. ok is false
// when no price is known: the catalog has none for the model, the reply
// reported no usage, or the call went to an operator's own server
// (openai-compatible or Ollama) off this machine and network. A local
// backend is free. Every role is priced alike: a vision call's image
// tokens are input tokens at the model's input rate.
func (u CallUsage) Cost(ctx context.Context) (cost float64, ok bool) {
	if u.Local {
		return 0, true
	}
	if u.Unmetered {
		return 0, false
	}
	if u.Scheme == backendOpenAICompatible || u.Scheme == backendOllama {
		// A server of the operator's off this machine and network: the
		// catalog does not know what it charges, whatever the model name
		// (kit prices the ollama scheme at $0 on any host).
		return 0, false
	}
	price, ok := kitllm.PriceOf(ctx, u.Scheme, u.Model)
	if !ok {
		return 0, false
	}
	return u.Usage.Cost(price), true
}

// ReportUsage records on ctx's recorder the usage of a completed model
// call; with no recorder it does nothing.
func ReportUsage(ctx context.Context, u CallUsage) {
	if role, ok := ctx.Value(usageRoleKey{}).(string); ok && u.Role == "" {
		u.Role = role
	}
	if r, ok := ctx.Value(callRecorderKey{}).(*CallRecorder); ok {
		r.mu.Lock()
		r.usage = append(r.usage, u)
		r.mu.Unlock()
	}
}

// Usage is the usage of the completed model calls recorded so far, in call order.
func (r *CallRecorder) Usage() []CallUsage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]CallUsage(nil), r.usage...)
}

// Cost is the cost in USD of the completed model calls recorded so far, at
// catalog prices. unpriced lists the calls no price is known for (see
// CallUsage.Cost): their cost is not in usd.
func (r *CallRecorder) Cost(ctx context.Context) (usd float64, unpriced []CallUsage) {
	for _, u := range r.Usage() {
		c, ok := u.Cost(ctx)
		if !ok {
			unpriced = append(unpriced, u)
			continue
		}
		usd += c
	}
	return usd, unpriced
}

type callRecorderKey struct{}

type usageRoleKey struct{}

// withUsageRole returns ctx under which an LLM call's usage is recorded as
// made by role: a summarizer's calls to a hosted LLM are summarization's.
func withUsageRole(ctx context.Context, role string) context.Context {
	return context.WithValue(ctx, usageRoleKey{}, role)
}

// WithCallRecorder returns ctx carrying a new recorder, and the recorder.
func WithCallRecorder(ctx context.Context) (context.Context, *CallRecorder) {
	r := &CallRecorder{}
	return context.WithValue(ctx, callRecorderKey{}, r), r
}

// ReportCallFailure records err on ctx's recorder; with none it does
// nothing, so a provider call outside a recording context behaves as
// before.
func ReportCallFailure(ctx context.Context, provider string, err error) {
	if err == nil {
		return
	}
	if r, ok := ctx.Value(callRecorderKey{}).(*CallRecorder); ok {
		r.add(&CallError{Provider: provider, Err: err})
	}
}

// ReportCallSuccess records on ctx's recorder that a call of the given kind
// completed without error; with no recorder it does nothing. A reanalysis
// that succeeded and made such a call has shown that provider working.
func ReportCallSuccess(ctx context.Context, kind string) {
	if r, ok := ctx.Value(callRecorderKey{}).(*CallRecorder); ok {
		r.mu.Lock()
		if r.calls == nil {
			r.calls = map[string]int{}
		}
		r.calls[kind]++
		r.mu.Unlock()
	}
}

// ReportFetched records on ctx's recorder that a fetch addressed to host
// completed; with no recorder it does nothing.
func ReportFetched(ctx context.Context, host string) {
	if host == "" {
		return
	}
	if r, ok := ctx.Value(callRecorderKey{}).(*CallRecorder); ok {
		r.mu.Lock()
		if r.fetched == nil {
			r.fetched = map[string]bool{}
		}
		r.fetched[host] = true
		r.mu.Unlock()
	}
}

// Fetched is the hosts recorded fetches completed against, sorted.
func (r *CallRecorder) Fetched() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.fetched))
	for h := range r.fetched {
		out = append(out, h)
	}
	sort.Strings(out)
	return out
}

// Calls is the number of completed calls recorded so far, by kind.
func (r *CallRecorder) Calls() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int, len(r.calls))
	for k, n := range r.calls {
		out[k] = n
	}
	return out
}

// CallError is a failed provider call: which provider (a role such as
// "llm" or "vision") and why. A caller tells a provider outage from a
// per-object problem by finding one in an error chain.
type CallError struct {
	Provider string
	Err      error
}

func (e *CallError) Error() string { return e.Provider + ": " + e.Err.Error() }
func (e *CallError) Unwrap() error { return e.Err }

func (r *CallRecorder) add(err error) {
	r.mu.Lock()
	r.errs = append(r.errs, err)
	r.mu.Unlock()
}

// Err is the failed calls joined, nil when every call succeeded.
func (r *CallRecorder) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return errors.Join(r.errs...)
}

// recordLLM wraps p so a failed Generate is reported to the context's
// recorder. The stub and an unavailable provider make no call and stay as
// they are: capability checks tell them apart by type.
func recordLLM(p LLMProvider) LLMProvider {
	if _, ok := p.(*StubLLMProvider); ok || IsFailed(p) {
		return p
	}
	return recordingLLM{p}
}

type recordingLLM struct{ LLMProvider }

// Unwrap is the provider the recorder wraps.
func (r recordingLLM) Unwrap() LLMProvider { return r.LLMProvider }

// ErrSkippedAfterUnusableReply is what a recorded LLM returns, without
// calling the model, once an unusable reply is on the context's recorder:
// the run fails for that object anyway, so further calls only cost time.
// Like the reply that caused it, it is about the object, not an outage.
var ErrSkippedAfterUnusableReply = errors.New("llm call skipped: an earlier reply was unusable")

// Generate answers prompt with the reply's text; a cut-off reply has none
// (see Reply).
func (r recordingLLM) Generate(ctx context.Context, prompt string) (string, error) {
	out, err := r.Reply(ctx, prompt)
	var unusable *UnusableReplyError
	if errors.As(err, &unusable) {
		return "", err
	}
	return out.Text, err
}

// Reply answers prompt with the whole reply and records the call. A reply
// the model cut off at its output limit (Truncated, whatever the backend
// calls it) is an unusable reply, returned with an UnusableReplyError: the
// provider answered, so it is the object's problem, not a failed call.
func (r recordingLLM) Reply(ctx context.Context, prompt string) (Reply, error) {
	if unusableReported(ctx) {
		return Reply{}, ErrSkippedAfterUnusableReply
	}
	var out Reply
	err := guardLLM(ctx, func() error {
		var callErr error
		out, callErr = GenerateReply(ctx, r.LLMProvider, prompt)
		return callErr
	})
	if err == nil && out.Truncated() {
		err = &UnusableReplyError{
			Step:     "llm " + r.Name(),
			Why:      "reply cut off at the output limit (finish reason " + out.FinishReason + ")",
			Provider: "llm",
		}
	}
	var unusable *UnusableReplyError
	if errors.As(err, &unusable) {
		ReportUnusableReply(ctx, unusable.Step, unusable.Why)
		return out, err
	}
	ReportCallFailure(ctx, "llm "+r.Name(), err)
	if err == nil {
		ReportCallSuccess(ctx, "llm")
	}
	return out, err
}

// Model forwards the wrapped provider's model, which provenance records.
func (r recordingLLM) Model() string { return modelOf(r.LLMProvider) }

// Endpoint forwards the wrapped provider's endpoint (see EndpointOf).
func (r recordingLLM) Endpoint() string { return EndpointOf(r.LLMProvider) }

// recordVision is recordLLM for a vision provider. hosts are the host
// names the operator declares local (providers.local_hosts), for the
// call's locality.
func recordVision(p vision.Provider, hosts netloc.Hosts, timeout time.Duration) vision.Provider {
	if _, ok := p.(*vision.StubProvider); ok {
		return p
	}
	return recordingVision{Provider: p, localHosts: hosts, timeout: timeout}
}

// recordingVision records each call of the provider it wraps and bounds
// it: timeout is providers.vision.timeout (0: llmCallTimeout), and a
// run's WithCallTimeout wins over it.
type recordingVision struct {
	vision.Provider
	localHosts netloc.Hosts
	timeout    time.Duration
}

// Analyze analyzes the image and records the call: a failure, or the
// success and the tokens it used (see visionUsage).
func (r recordingVision) Analyze(ctx context.Context, img []byte, contentType string) (*vision.Result, error) {
	callCtx, cancel, explain := callDeadline(ctx, "vision", callTimeout(ctx, r.timeout))
	out, err := r.Provider.Analyze(callCtx, img, contentType)
	cancel()
	err = explain(err)
	ReportCallFailure(ctx, "vision "+r.Name(), err)
	if err == nil {
		ReportCallSuccess(ctx, "vision")
		ReportUsage(ctx, r.usage(out))
	}
	return out, err
}

// usage is what a completed call of r used: the backend (the provider's
// name), model and locality of r, and the tokens out reports. A reply that
// reports none is Unmetered.
func (r recordingVision) usage(out *vision.Result) CallUsage {
	u := CallUsage{Role: "vision", Scheme: r.Name(), Model: r.Model(), Local: netloc.Local(r.Endpoint(), r.localHosts)}
	if out != nil && out.Usage != nil {
		u.Usage = *out.Usage
	} else {
		u.Unmetered = true
	}
	return u
}

func (r recordingVision) Model() string { return modelOf(r.Provider) }

// Endpoint forwards the wrapped provider's endpoint (see EndpointOf).
func (r recordingVision) Endpoint() string { return EndpointOf(r.Provider) }

// EndpointOf is the URL a provider calls, when it has one to report: the
// local backends do. "" for a hosted backend, which has a fixed API host.
func EndpointOf(p any) string {
	if e, ok := p.(interface{ Endpoint() string }); ok {
		return e.Endpoint()
	}
	return ""
}

func modelOf(p any) string {
	if m, ok := p.(interface{ Model() string }); ok {
		return m.Model()
	}
	return ""
}

// UnusableReplyError is a reply a provider returned that a step could not
// use. The provider answered: it is about this object's content, not an
// outage, and a caller tells the two apart by this type.
type UnusableReplyError struct {
	Step string
	Why  string
	// Provider is the kind of provider that answered (llm).
	Provider string
}

func (e *UnusableReplyError) Error() string { return e.Step + ": unusable reply: " + e.Why }

// ReportUnusableReply records on ctx's recorder that a step could not use
// the reply of an LLM call that succeeded: empty, or not the structure the
// step requires. A well-formed reply that holds nothing is not unusable.
// With no recorder it does nothing.
func ReportUnusableReply(ctx context.Context, step, why string) {
	if r, ok := ctx.Value(callRecorderKey{}).(*CallRecorder); ok {
		r.add(&UnusableReplyError{Step: step, Why: why, Provider: "llm"})
	}
}

// unusableReported reports whether ctx's recorder holds an unusable reply.
func unusableReported(ctx context.Context) bool {
	r, ok := ctx.Value(callRecorderKey{}).(*CallRecorder)
	if !ok {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, err := range r.errs {
		var u *UnusableReplyError
		if errors.As(err, &u) {
			return true
		}
	}
	return false
}
