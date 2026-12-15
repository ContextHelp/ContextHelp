// Package cassette gives lateral tests an *http.Client backed by an xrr
// cassette. Replay is the default and never touches the network; set
// XRR_MODE=record to fetch the real page once and write it to disk.
//
// A recorded response keeps only its status, Content-Type and the first
// MaxBody bytes of the body, with <script> (except JSON-LD) and <style>
// blocks stripped: pages embed API keys and tokens in inline scripts,
// which xrr's redaction answers by blanking the whole body, and none of
// the author signals the extractors read live there. Request headers are
// never recorded, so cookies and credentials cannot leak into a cassette.
package cassette

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"hop.top/xrr"
	xrrhttp "hop.top/xrr/adapters/http"
)

// MaxBody is the most response-body bytes a recording keeps.
const MaxBody = 400 << 10

// Client returns a client replaying (or, with XRR_MODE=record, recording)
// the cassette directory dir.
func Client(t testing.TB, dir string) *http.Client {
	t.Helper()
	mode := xrr.Mode(os.Getenv("XRR_MODE"))
	if mode == "" {
		mode = xrr.ModeReplay
	}
	if mode == xrr.ModeRecord {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("cassette: mkdir %s: %v", dir, err)
		}
	}
	return &http.Client{Transport: &transport{
		session: xrr.NewSession(mode, xrr.NewFileCassette(dir)),
		adapter: xrrhttp.NewAdapter(),
		base:    http.DefaultTransport,
	}}
}

// Dir is the conventional cassette directory for name next to the
// calling test package.
func Dir(name string) string { return filepath.Join("testdata", "cassettes", name) }

type transport struct {
	session *xrr.FileSession
	adapter *xrrhttp.Adapter
	base    http.RoundTripper
}

func (t *transport) RoundTrip(req *http.Request) (*http.Response, error) {
	xreq := &xrrhttp.Request{Method: req.Method, URL: req.URL.String()}
	resp, err := t.session.Record(req.Context(), t.adapter, xreq, func() (xrr.Response, error) {
		r, err := t.base.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		defer r.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
		if err != nil {
			return nil, err
		}
		b := strip(raw)
		if len(b) > MaxBody {
			b = b[:MaxBody]
		}
		h := map[string]string{}
		if ct := r.Header.Get("Content-Type"); ct != "" {
			h["Content-Type"] = ct
		}
		return &xrrhttp.Response{Status: r.StatusCode, Headers: h, Body: string(b)}, nil
	})
	if err != nil {
		return nil, fmt.Errorf("cassette: %w", err)
	}
	switch v := resp.(type) {
	case *xrrhttp.Response:
		return build(req, v.Status, v.Headers, v.Body), nil
	case *xrr.RawResponse:
		return fromRaw(req, v), nil
	}
	return nil, errors.New("cassette: unexpected response type")
}

var (
	scriptRe = regexp.MustCompile(`(?is)<script\b([^>]*)>.*?</script>`)
	styleRe  = regexp.MustCompile(`(?is)<style\b[^>]*>.*?</style>`)
)

// strip removes inline scripts (JSON-LD excepted) and styles.
func strip(b []byte) []byte {
	b = scriptRe.ReplaceAllFunc(b, func(m []byte) []byte {
		if bytes.Contains(bytes.ToLower(m[:min(len(m), 200)]), []byte("application/ld+json")) {
			return m
		}
		return nil
	})
	return styleRe.ReplaceAll(b, nil)
}

func fromRaw(req *http.Request, v *xrr.RawResponse) *http.Response {
	status, body := http.StatusOK, ""
	headers := map[string]string{}
	if v != nil && v.Payload != nil {
		switch n := v.Payload["status"].(type) {
		case int:
			status = n
		case float64:
			status = int(n)
		}
		if s, ok := v.Payload["body"].(string); ok {
			body = s
		}
		if hs, ok := v.Payload["headers"].(map[string]any); ok {
			for k, raw := range hs {
				if s, ok := raw.(string); ok {
					headers[k] = s
				}
			}
		}
	}
	return build(req, status, headers, body)
}

func build(req *http.Request, status int, headers map[string]string, body string) *http.Response {
	h := make(http.Header)
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Request:    req,
		Status:     strings.TrimSpace(fmt.Sprintf("%d %s", status, http.StatusText(status))),
		Header:     h,
		Body:       io.NopCloser(bytes.NewReader([]byte(body))),
	}
}
