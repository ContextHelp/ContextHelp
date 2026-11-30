package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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

const (
	// llmCallTimeout bounds one completion: a local model may take minutes
	// to answer, a hung server must not hold a job forever.
	llmCallTimeout = 10 * time.Minute
	// maxErrText bounds a whole provider error message: the call's
	// prefix plus the cause, itself bounded by errtext.
	maxErrText = 300
)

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
	client    *http.Client
}

// uri is the kit provider URI for the caller's scheme, model, key and base
// URL. kit splits the URI on its first "?" and on each "&" and decodes
// nothing, so a value that would change that split is refused (see
// URIValueError): a model must not smuggle in a base_url.
func (k kitCaller) uri() (string, error) {
	if err := URIValueError("model", k.model, true); err != nil {
		return "", err
	}
	if err := URIValueError("base URL", k.baseURL, false); err != nil {
		return "", err
	}
	if err := URIValueError("API key", k.apiKey, false); err != nil {
		return "", err
	}
	var parts []string
	if k.apiKey != "" {
		parts = append(parts, "api_key="+k.apiKey)
	}
	if k.baseURL != "" {
		parts = append(parts, "base_url="+k.baseURL)
	}
	u := k.scheme + "://" + k.model
	if len(parts) > 0 {
		u += "?" + strings.Join(parts, "&")
	}
	return u, nil
}

// uriBreakers are the characters that end a value inside a kit provider
// URI: the query start, the parameter separator, a fragment.
const uriBreakers = "?&#"

// URIValueError reports why value, the named part of an LLM provider URI,
// cannot go into one: it holds "?", "&" or "#", or, for a model, its first
// path segment reads as host:port (kit would take it for the server). It
// never quotes value, which may be a key. nil when value is safe.
func URIValueError(what, value string, model bool) error {
	if i := strings.IndexAny(value, uriBreakers); i >= 0 {
		return fmt.Errorf("%s holds %q, which would change the provider URI kit parses", what, value[i])
	}
	if model {
		if seg, _, ok := strings.Cut(value, "/"); ok && seg != "" {
			if _, port, err := net.SplitHostPort(seg); err == nil && port != "" {
				return fmt.Errorf("%s starts with host:port %q, which the provider URI would read as the server", what, seg)
			}
		}
	}
	return nil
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
	timeout := llmCallTimeout
	if k.client != nil && k.client.Timeout > 0 && k.client.Timeout < timeout {
		timeout = k.client.Timeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	uri, err := k.uri()
	if err != nil {
		return Reply{}, fmt.Errorf("%s llm: %w", k.scheme, err)
	}
	rt := &noRetryTransport{base: k.baseTransport(), scheme: k.scheme}
	p, err := kitllm.Resolve(uri, kitllm.Hermetic(), kitllm.WithTransport(rt))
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
		msg := fmt.Sprintf("%s request: %v", k.scheme, err)
		if ex := rt.errorExcerpt(); ex != "" && k.scheme == backendOllama {
			// kit's Ollama adapter names the status but drops the body.
			msg += ": " + ex
		}
		return Reply{}, &callFailure{msg: msg, err: err}
	}
	if err := rt.replyError(); err != nil {
		// kit reads a 2xx with no reply, or with an error object, as an
		// empty reply; the backend said it has none.
		return Reply{}, &callFailure{msg: fmt.Sprintf("%s request: %v", k.scheme, err), err: err}
	}
	finish := resp.FinishReason
	if k.scheme == backendOllama {
		// kit's Ollama adapter reports every reply as "stop"; the
		// server's done_reason says whether it hit the token limit.
		finish = rt.ollamaDoneReason()
	}
	u := CallUsage{Scheme: k.backend(), Model: k.model, Local: k.localEndpoint(), Usage: resp.Usage}
	// kit's Usage is a value: a reply without usage reads as zero tokens.
	// Off this machine and network that is a cost not known, not $0.
	u.Unmetered = !u.Local && resp.Usage == (kitllm.Usage{})
	ReportUsage(ctx, u)
	return Reply{Text: resp.Content, FinishReason: finish, Usage: resp.Usage}, nil
}

// localEndpoint reports whether the caller was pointed at a server on
// this machine or its private network, which charges nothing per token;
// it agrees with pipeline gating (netloc.Local): a private server reached
// through a proxy is not local.
func (k kitCaller) localEndpoint() bool {
	return netloc.Local(k.baseURL)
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
	// read it as an empty reply), and its done_reason is kept (kit's
	// adapter drops it). OpenAI's and Anthropic's: one with an error
	// object, or with no choices / no content, is kept as replyErr.
	scheme string

	mu     sync.Mutex
	failed error
	// excerpt is the start of the first non-2xx answer's body.
	excerpt string
	// doneReason is the done_reason of the last 2xx Ollama answer.
	doneReason string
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

// ollamaDoneReason is the done_reason of the last 2xx Ollama answer; ""
// when it had none.
func (t *noRetryTransport) ollamaDoneReason() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.doneReason
}

// errorExcerpt is the start of the first non-2xx answer's body, on one
// line; "" when every answer was 2xx.
func (t *noRetryTransport) errorExcerpt() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.excerpt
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
	if res.StatusCode < 200 || res.StatusCode > 299 {
		t.keepExcerpt(res)
	} else {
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

// keepExcerpt reads the start of res's body into the transport and puts it
// back, so the adapter still reads the whole body.
func (t *noRetryTransport) keepExcerpt(res *http.Response) {
	head, _ := io.ReadAll(io.LimitReader(res.Body, errtext.Max))
	res.Body = &replayBody{Reader: io.MultiReader(bytes.NewReader(head), res.Body), Closer: res.Body}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.excerpt == "" {
		t.excerpt = errtext.Text(string(head))
	}
}

// maxReplyBytes bounds the reply read to look for an error field.
const maxReplyBytes = 64 << 20

// readReply reads a 2xx answer and puts the body back. An Ollama answer
// whose JSON has a non-empty "error" field fails the call; otherwise its
// done_reason is kept. An OpenAI or Anthropic answer with an error object,
// or with no choices (OpenAI) or no content blocks (Anthropic), is kept as
// replyErr. A body that is not JSON is left to the adapter.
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
			Error      string `json:"error"`
			DoneReason string `json:"done_reason"`
		}
		if json.Unmarshal(body, &probe) == nil && probe.Error != "" {
			return fmt.Errorf("ollama error: %s", errtext.Text(probe.Error))
		}
		t.mu.Lock()
		t.doneReason = probe.DoneReason
		t.mu.Unlock()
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

type replayBody struct {
	io.Reader
	io.Closer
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
