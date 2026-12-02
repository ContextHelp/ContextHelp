package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	kitllm "hop.top/kit/go/ai/llm"
	// The adapters register their schemes with kit's registry.
	_ "hop.top/kit/go/ai/llm/anthropic"
	_ "hop.top/kit/go/ai/llm/ollama"
	_ "hop.top/kit/go/ai/llm/openai"

	"github.com/ideacrafterslabs/ctxt/internal/providers/errtext"
	"github.com/ideacrafterslabs/ctxt/internal/providers/netloc"
)

// maxErrText bounds a whole provider error message: the call's prefix
// plus the cause, itself bounded by errtext.
const maxErrText = 300

// kitCaller completes one prompt through a kit ai/llm adapter. The three
// LLM providers embed it; each call resolves the adapter afresh, so a
// provider holds no connection state and copies freely.
type kitCaller struct {
	scheme  string
	model   string
	baseURL string
	apiKey  string
	// maxTokens, when positive, caps the reply.
	maxTokens int
	// timeout bounds one call (providers.<role>.timeout); 0 means llmCallTimeout. A run's
	// WithCallTimeout wins over it.
	timeout time.Duration
	client  *http.Client
	// localHosts are the host names the operator declares local
	// (providers.local_hosts).
	localHosts netloc.Hosts
	// role is the providers.<role> section the caller is configured in,
	// named when a call times out; "" is llm.
	role string
}

// roleName is the providers.<role> section of the caller.
func (k kitCaller) roleName() string {
	if k.role == "" {
		return roleLLM
	}
	return k.role
}

// spec is the kit provider for the caller's scheme, model, key and base
// URL. kit escapes each part when it renders the URI, so a model holding
// "?" or "&" stays a model name and cannot add a base_url.
func (k kitCaller) spec() kitllm.Spec {
	return kitllm.Spec{Scheme: k.scheme, Model: k.model, BaseURL: k.baseURL, APIKey: k.apiKey}
}

// Reply is one completed LLM call: the text, why the model stopped, and
// the tokens it used.
type Reply struct {
	Text string
	// FinishReason is why the model stopped, as the backend says it:
	// Ollama's done_reason, OpenAI's finish_reason, Anthropic's
	// stop_reason. "" when the backend did not say.
	FinishReason string
	Usage        kitllm.Usage
}

// Truncated reports whether the model stopped at its token limit, so the
// text is cut short: Ollama and OpenAI say "length", Anthropic
// "max_tokens".
func (r Reply) Truncated() bool {
	return r.FinishReason == "length" || r.FinishReason == "max_tokens"
}

// complete sends prompt as one user message and returns the reply. A
// completed call's usage goes to the context's recorder.
func (k kitCaller) complete(ctx context.Context, prompt string) (Reply, error) {
	timeout := callTimeout(ctx, k.timeout)
	if k.client != nil && k.client.Timeout > 0 && k.client.Timeout < timeout {
		timeout = k.client.Timeout
	}
	ctx, cancel, explain := callDeadline(ctx, k.roleName(), timeout)
	defer cancel()

	rt := &noRetryTransport{base: k.baseTransport(), scheme: k.scheme}
	p, err := kitllm.ResolveSpec(k.spec(), kitllm.Hermetic(), kitllm.WithTransport(rt))
	if err != nil {
		return Reply{}, &callFailure{msg: fmt.Sprintf("%s llm: %v", k.scheme, err), err: err}
	}
	defer func() { _ = p.Close() }()
	c, ok := p.(kitllm.Completer)
	if !ok {
		return Reply{}, fmt.Errorf("%s llm: adapter cannot complete", k.scheme)
	}
	resp, err := c.Complete(ctx, kitllm.Request{
		Messages:  []kitllm.Message{{Role: "user", Content: prompt}},
		MaxTokens: k.maxTokens,
	})
	if err != nil {
		err = explain(err)
		return Reply{}, &callFailure{msg: fmt.Sprintf("%s request: %v", k.scheme, err), err: err}
	}
	if err := rt.replyError(); err != nil {
		// kit reads a 2xx with no reply, or with an error object, as an
		// empty reply; the backend said it has none.
		return Reply{}, &callFailure{msg: fmt.Sprintf("%s request: %v", k.scheme, err), err: err}
	}
	u := CallUsage{Scheme: k.backend(), Model: k.model, Local: k.localEndpoint(), Usage: resp.Usage}
	// kit's Usage is a value: a reply without usage reads as zero tokens.
	// Off this machine and network that is a cost not known, not $0.
	u.Unmetered = !u.Local && resp.Usage == (kitllm.Usage{})
	ReportUsage(ctx, u)
	return Reply{Text: resp.Content, FinishReason: resp.FinishReason, Usage: resp.Usage}, nil
}

// localEndpoint reports whether the caller was pointed at a server on
// this machine or its private network, which charges nothing per token;
// it agrees with pipeline gating (netloc.Local): a declared local host
// counts, and a private or declared server reached through a proxy is not
// local.
func (k kitCaller) localEndpoint() bool {
	return netloc.Local(k.baseURL, k.localHosts)
}

// backend is the backend name usage is recorded under: openai-compatible
// for the OpenAI scheme pointed at a server of the operator's, so its
// calls are never priced as OpenAI's.
func (k kitCaller) backend() string {
	if k.scheme == backendOpenAI && k.baseURL != "" {
		return backendOpenAICompatible
	}
	return k.scheme
}

func (k kitCaller) baseTransport() http.RoundTripper {
	if k.client != nil && k.client.Transport != nil {
		return k.client.Transport
	}
	return processTransport{}
}

// processTransport sends through the process's transport as it is at
// request time: http.DefaultClient's, else http.DefaultTransport. The
// binaries wrap http.DefaultTransport (proxy settings, the --offline
// guard), so a call with no injected client goes through those wrappers.
// It sets no dial or header bound of its own: owning one would mean
// replacing that transport; the call's context deadline bounds a hung
// backend instead.
type processTransport struct{}

func (processTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if rt := http.DefaultClient.Transport; rt != nil {
		return rt.RoundTrip(r)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// noRetryTransport turns off the SDKs' built-in retries: a job counts its
// own attempts. The SDKs retry a response unless it says x-should-retry:
// false, and retry a transport error unless the request cannot be
// replayed; after the first transport error this one fails every further
// attempt at once, without touching the network.
type noRetryTransport struct {
	base http.RoundTripper
	// scheme is the kit scheme whose 2xx answers are read. Ollama's: one
	// that carries an "error" field is a failed call (kit's adapter would
	// read it as an empty reply). OpenAI's and Anthropic's: one with an
	// error object, or with no choices / no content, is kept as replyErr.
	scheme string

	mu     sync.Mutex
	failed error
	// replyErr is why the last 2xx OpenAI or Anthropic answer holds no
	// reply; nil when it holds one.
	replyErr error
}

// replyError is why the last 2xx hosted answer held no reply; nil when it
// held one.
func (t *noRetryTransport) replyError() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.replyErr
}

func (t *noRetryTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	t.mu.Lock()
	failed := t.failed
	t.mu.Unlock()
	if failed != nil {
		return nil, failed
	}
	res, err := t.base.RoundTrip(r)
	if err != nil {
		t.mu.Lock()
		t.failed = err
		t.mu.Unlock()
		return nil, err
	}
	if res.StatusCode >= 200 && res.StatusCode <= 299 {
		if err := t.readReply(res); err != nil {
			t.mu.Lock()
			t.failed = err
			t.mu.Unlock()
			return nil, err
		}
	}
	if res.Header == nil {
		res.Header = http.Header{}
	}
	res.Header.Set("X-Should-Retry", "false")
	return res, nil
}

// maxReplyBytes bounds the reply read to look for an error field.
const maxReplyBytes = 64 << 20

// readReply reads a 2xx answer and puts the body back. An Ollama answer
// whose JSON has a non-empty "error" field fails the call. An OpenAI or
// Anthropic answer with an error object, or with no choices (OpenAI) or no
// content blocks (Anthropic), is kept as replyErr. A body that is not JSON
// is left to the adapter.
func (t *noRetryTransport) readReply(res *http.Response) error {
	if t.scheme != backendOllama && t.scheme != backendOpenAI && t.scheme != backendAnthropic {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxReplyBytes))
	_ = res.Body.Close()
	if err != nil {
		return err
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
	if t.scheme == backendOllama {
		var probe struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &probe) == nil && probe.Error != "" {
			return fmt.Errorf("ollama error: %s", errtext.Text(probe.Error))
		}
		return nil
	}
	var probe struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Choices []json.RawMessage `json:"choices"`
		Content []json.RawMessage `json:"content"`
	}
	if !json.Valid(body) {
		return nil // not JSON: left to the adapter
	}
	_ = json.Unmarshal(body, &probe) // a field of another shape reads as absent
	var why error
	switch {
	case probe.Error != nil:
		why = fmt.Errorf("%s error: %s", t.scheme, errtext.Text(probe.Error.Message))
	case t.scheme == backendOpenAI && len(probe.Choices) == 0:
		why = errors.New("no choices returned")
	case t.scheme == backendAnthropic && len(probe.Content) == 0:
		why = errors.New("no content returned")
	}
	t.mu.Lock()
	t.replyErr = why
	t.mu.Unlock()
	return nil
}

// callFailure is a failed call's error with its text bounded; the cause
// stays reachable through Unwrap.
type callFailure struct {
	msg string
	err error
}

func (e *callFailure) Error() string {
	m := e.msg
	if len(m) > maxErrText {
		m = m[:maxErrText]
	}
	return strings.Join(strings.Fields(strings.Map(dropControl, strings.ToValidUTF8(m, ""))), " ")
}

func (e *callFailure) Unwrap() error { return e.err }

// dropControl turns a control character (escape sequence, NUL) into a space.
func dropControl(r rune) rune {
	if unicode.IsControl(r) {
		return ' '
	}
	return r
}
