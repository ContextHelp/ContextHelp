package providers

import (
	"bytes"
	"context"
	"encoding/json"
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
)

const (
	// llmCallTimeout bounds one completion: a local model may take minutes
	// to answer, a hung server must not hold a job forever.
	llmCallTimeout = 10 * time.Minute
	// llmDialTimeout bounds connecting to the backend.
	llmDialTimeout = 10 * time.Second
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

// uri is the kit provider URI for the caller's scheme, model, key and base URL.
func (k kitCaller) uri() string {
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
	return u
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

	rt := &noRetryTransport{base: k.baseTransport(), ollama: k.scheme == backendOllama}
	p, err := kitllm.Resolve(k.uri(), kitllm.Hermetic(), kitllm.WithTransport(rt))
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
	finish := resp.FinishReason
	if k.scheme == backendOllama {
		// kit's Ollama adapter reports every reply as "stop"; the
		// server's done_reason says whether it hit the token limit.
		finish = rt.ollamaDoneReason()
	}
	ReportUsage(ctx, CallUsage{Scheme: k.scheme, Model: k.model, Local: k.localEndpoint(), Usage: resp.Usage})
	return Reply{Text: resp.Content, FinishReason: finish, Usage: resp.Usage}, nil
}

// localEndpoint reports whether the caller was pointed at a server on
// this machine or its private network, which charges nothing per token.
func (k kitCaller) localEndpoint() bool {
	if k.baseURL == "" {
		return false
	}
	loc, err := kitllm.EndpointLocality(k.baseURL)
	return err == nil && (loc == kitllm.LocalityLoopback || loc == kitllm.LocalityPrivate)
}

func (k kitCaller) baseTransport() http.RoundTripper {
	if k.client != nil && k.client.Transport != nil {
		return k.client.Transport
	}
	return defaultLLMTransport()
}

var (
	llmTransportOnce sync.Once
	llmTransport     *http.Transport
)

// defaultLLMTransport is the shared transport of calls with no injected
// client: a bounded dial, and a response-header wait as long as the call.
func defaultLLMTransport() http.RoundTripper {
	llmTransportOnce.Do(func() {
		t, ok := http.DefaultTransport.(*http.Transport)
		if ok {
			llmTransport = t.Clone()
		} else {
			llmTransport = &http.Transport{}
		}
		llmTransport.DialContext = (&net.Dialer{Timeout: llmDialTimeout}).DialContext
		llmTransport.ResponseHeaderTimeout = llmCallTimeout
	})
	return llmTransport
}

// noRetryTransport turns off the SDKs' built-in retries: a job counts its
// own attempts. The SDKs retry a response unless it says x-should-retry:
// false, and retry a transport error unless the request cannot be
// replayed; after the first transport error this one fails every further
// attempt at once, without touching the network.
type noRetryTransport struct {
	base http.RoundTripper
	// ollama reads each 2xx answer as Ollama's: one that carries an
	// "error" field is a failed call (kit's adapter would read it as an
	// empty reply), and its done_reason is kept (kit's adapter drops it).
	ollama bool

	mu     sync.Mutex
	failed error
	// excerpt is the start of the first non-2xx answer's body.
	excerpt string
	// doneReason is the done_reason of the last 2xx Ollama answer.
	doneReason string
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
	} else if t.ollama {
		if err := t.readOllamaReply(res); err != nil {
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

// readOllamaReply fails a 2xx answer whose JSON has a non-empty "error"
// field; otherwise it keeps the answer's done_reason and puts the body
// back.
func (t *noRetryTransport) readOllamaReply(res *http.Response) error {
	body, err := io.ReadAll(io.LimitReader(res.Body, maxReplyBytes))
	_ = res.Body.Close()
	if err != nil {
		return err
	}
	res.Body = io.NopCloser(bytes.NewReader(body))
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
