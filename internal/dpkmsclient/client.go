// Package dpkmsclient is ctxt's HTTP client for dpkms: the one way a ctxt
// command reaches an instance (ADR-077 §1).
//
// A Client talks to exactly one Endpoint. Picking that endpoint is the
// resolver's job; the client never walks to another instance. Every
// request carries the endpoint's bearer token and speaks JSON, and every
// failure comes back as a kit *output.Error whose exit code follows
// ADR-077 §2:
//
//	nothing answered (dial, DNS, TLS)   PREREQUISITE  70
//	401, 403                            UNAUTHORIZED   5
//	404                                 NOT_FOUND      3
//	409 (a policy veto included)        CONFLICT       4
//	400, 422                            USAGE          2
//	429                                 RATE_LIMITED  64
//	5xx, failure after connecting       TRANSIENT      6
//	any other status                    GENERIC        1
//
// Each request is sent once. A 401 or 403 in particular ends it: it is
// never retried, here or against another instance.
package dpkmsclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"hop.top/kit/go/console/output"
	"hop.top/kit/go/core/breaker"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// DefaultTimeout bounds a whole request, connection through response body,
// unless WithTimeout says otherwise.
const DefaultTimeout = 30 * time.Second

// Endpoint is one dpkms instance: a base URL and the bearer token sent
// with every request to it ("" sends none).
type Endpoint struct {
	URL   string
	Token string
}

// Client sends requests to one dpkms endpoint.
type Client struct {
	base string
	// shown is base with any credential it embeds (a userinfo password,
	// a token= query parameter) masked: what output and errors print.
	shown string
	token string
	hc    *http.Client
	// header is sent on every request (WithHeader).
	header http.Header
	// breaker stops the command after ServerFailures failures in a row.
	breaker breaker.Breaker
	// retry is how requests are resent; nil sends each once.
	retry *RetryPolicy
}

type options struct {
	timeout   time.Duration
	transport http.RoundTripper
	header    http.Header
	retry     *RetryPolicy
}

// Option configures a Client.
type Option func(*options)

// WithTimeout bounds each request; 0 means no bound.
func WithTimeout(d time.Duration) Option {
	return func(o *options) { o.timeout = d }
}

// WithTransport replaces http.DefaultTransport as the round tripper.
func WithTransport(rt http.RoundTripper) Option {
	return func(o *options) { o.transport = rt }
}

// WithHeader sends key: value on every request (ctxt --as sets
// X-Ctxt-View-As). It cannot replace Authorization, Content-Type or
// Accept.
func WithHeader(key, value string) Option {
	return func(o *options) {
		if o.header == nil {
			o.header = http.Header{}
		}
		o.header.Set(key, value)
	}
}

// New returns a Client for ep. A URL without an http or https scheme and
// a host is a USAGE error: it came from --server or from config.
func New(ep Endpoint, opts ...Option) (*Client, error) {
	u, err := url.Parse(ep.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		e := output.UsageError(fmt.Sprintf("invalid dpkms server URL %q: want http(s)://host[:port]", config.RedactDSN(ep.URL)))
		e.SuggestedFix = "check --server and server.urls in the ctxt config"
		return nil, e
	}
	o := options{timeout: DefaultTimeout}
	for _, opt := range opts {
		opt(&o)
	}
	base := strings.TrimRight(ep.URL, "/")
	return &Client{
		base:    base,
		shown:   config.RedactDSN(base),
		token:   ep.Token,
		header:  o.header,
		breaker: newServerBreaker(config.RedactDSN(base)),
		retry:   o.retry,
		// A nil Transport resolves http.DefaultTransport per request, so
		// wrappers installed on it later (test guards, kit's offline
		// policy) still apply.
		hc: &http.Client{Timeout: o.timeout, Transport: o.transport},
	}, nil
}

// URL returns the endpoint's base URL for display, without a trailing
// slash: it never carries the token, and a credential the configured URL
// embeds (user:password@, ?token=) is masked, so it is safe to print.
func (c *Client) URL() string { return c.shown }

// BaseURL returns the endpoint's base URL as configured, without a
// trailing slash, credentials included. Use it to build a link the user
// follows; print URL instead.
func (c *Client) BaseURL() string { return c.base }

// Request is one call to the dpkms API.
type Request struct {
	// Method is the HTTP method.
	Method string
	// Path is the absolute path under the base URL, e.g. "/api/v1/search".
	Path string
	// Query is encoded onto the URL when non-empty.
	Query url.Values
	// Body is sent as JSON when non-nil.
	Body any
	// Header adds request headers, e.g. X-Ctxt-Note. It cannot replace
	// Authorization, Content-Type or Accept.
	Header http.Header
	// Resend, when set, makes the request one the client may resend on
	// its own (WithRetry), with Resend as the body: the same submission
	// under the same idempotency key, marked no_replay. nil: sent once.
	Resend any
	// ResendOnlyWhenAsked limits resends to a 429 or 503 with
	// Retry-After, which ran nothing: for a request without an
	// idempotency key, a network failure or 5xx is not resent.
	ResendOnlyWhenAsked bool
}

// Get issues GET path?query and decodes a 2xx JSON body into out.
func (c *Client) Get(ctx context.Context, path string, query url.Values, out any) error {
	return c.Do(ctx, Request{Method: http.MethodGet, Path: path, Query: query}, out)
}

// Post issues POST path with body as JSON and decodes a 2xx JSON body into
// out.
func (c *Client) Post(ctx context.Context, path string, body, out any) error {
	return c.Do(ctx, Request{Method: http.MethodPost, Path: path, Body: body}, out)
}

// Do sends r once. On a 2xx it decodes the JSON body into out, when out
// is non-nil and the body is non-empty. Every failure is a kit
// *output.Error (see the package doc); a non-2xx answer also retains a
// *RemoteError for errors.As. A canceled ctx returns the transport error
// unclassified, so errors.Is(err, context.Canceled) holds.
func (c *Client) Do(ctx context.Context, r Request, out any) error {
	_, body, err := c.send(ctx, r)
	if err != nil {
		return err
	}
	return c.decode(r, body, out)
}

// DoAccepted is Do for a call the server may answer 202 Accepted: the
// change was not made, a request for it was filed and waits for
// someone. A 202 body is decoded into accepted and reported true; any
// other 2xx body goes into out, as Do decodes it.
func (c *Client) DoAccepted(ctx context.Context, r Request, out, accepted any) (bool, error) {
	status, body, err := c.send(ctx, r)
	if err != nil {
		return false, err
	}
	if status == http.StatusAccepted {
		return true, c.decode(r, body, accepted)
	}
	return false, c.decode(r, body, out)
}

// send sends r and returns the status and body of a 2xx answer. A
// request with Resend is resent as the retry policy says. Every try
// counts on the server breaker: once it opens the command stops with
// exit 6, and later requests are not sent.
func (c *Client) send(ctx context.Context, r Request) (int, []byte, error) {
	for attempt := 0; ; attempt++ {
		if err := c.breaker.Allow(); err != nil {
			return 0, nil, c.unreachable(nil)
		}
		status, body, err := c.sendOnce(ctx, r)
		failed := serverFailed(ctx, err)
		if ctx.Err() == nil {
			c.breaker.Record(!failed, 1)
		}
		if failed && c.breaker.State() == breaker.Open {
			return 0, nil, c.unreachable(err)
		}
		if err == nil {
			return status, body, nil
		}
		wait, again := c.resendAfter(ctx, r, err, attempt)
		if !again {
			return 0, nil, err
		}
		if serr := c.sleep(ctx, wait); serr != nil {
			return 0, nil, err
		}
		r.Body = r.Resend
	}
}

// sendOnce sends r once and returns the status and body of a 2xx answer.
func (c *Client) sendOnce(ctx context.Context, r Request) (int, []byte, error) {
	req, err := c.newRequest(ctx, r)
	if err != nil {
		return 0, nil, err
	}
	var connected atomic.Bool
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { connected.Store(true) },
	}))

	resp, err := c.hc.Do(req) // #nosec G107,G704 -- operator-configured dpkms endpoint
	if err != nil {
		return 0, nil, c.transportError(ctx, err, connected.Load())
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return 0, nil, c.statusError(resp.StatusCode, resp.Header, body)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, c.transportError(ctx, err, true)
	}
	return resp.StatusCode, body, nil
}

// decode reads body into out, when out is non-nil and body is not empty.
func (c *Client) decode(r Request, body []byte, out any) error {
	if out == nil || len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return output.WrapError(
			fmt.Errorf("decode %s %s response from dpkms at %s: %w", r.Method, r.Path, c.shown, err),
			output.CodeGeneric, output.ExitGeneric)
	}
	return nil
}

func (c *Client) newRequest(ctx context.Context, r Request) (*http.Request, error) {
	target := c.base + r.Path
	if len(r.Query) > 0 {
		// Encode writes a space as "+" and a literal "+" as %2B. Servers read
		// the tag grammar's "+" (required) raw, so a space goes as %20.
		target += "?" + strings.ReplaceAll(r.Query.Encode(), "+", "%20")
	}
	var body io.Reader
	if r.Body != nil {
		raw, err := json.Marshal(r.Body)
		if err != nil {
			return nil, fmt.Errorf("encode %s %s request: %w", r.Method, r.Path, err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, target, body)
	if err != nil {
		return nil, fmt.Errorf("build %s %s request: %w", r.Method, r.Path, config.RedactURLError(err))
	}
	for k, vs := range c.header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	for k, vs := range r.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Del("Authorization")
	req.Header.Set("Accept", "application/json")
	if r.Body != nil {
		req.Header.Set("Content-Type", "application/json")
	} else {
		req.Header.Del("Content-Type")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	return req, nil
}
