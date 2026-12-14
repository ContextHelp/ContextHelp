package dpkmstest

import (
	"bytes"
	"io"
	"net/http"
	"sync"
)

// Exchange is one request the instance received, as sent: method, path,
// raw query and body.
type Exchange struct {
	Method, Path, Query string
	Body                []byte
}

// Transcript records every request an instance receives, in arrival
// order. Pass it with WithTranscript.
type Transcript struct {
	mu   sync.Mutex
	list []Exchange
}

// Exchanges returns the requests received so far.
func (tr *Transcript) Exchanges() []Exchange {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return append([]Exchange(nil), tr.list...)
}

// Reset forgets the requests received so far.
func (tr *Transcript) Reset() {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.list = nil
}

// WithTranscript records every request the instance receives in tr, so
// a test can assert what a client sent and in which order.
func WithTranscript(tr *Transcript) Option {
	return func(o *options) { o.transcript = tr }
}

// transcribe wraps h: it records each request in tr, its body read and
// handed on unchanged.
func transcribe(tr *Transcript, h http.Handler) http.Handler {
	if tr == nil {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body []byte
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
			_ = r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		tr.mu.Lock()
		tr.list = append(tr.list, Exchange{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Body: body})
		tr.mu.Unlock()
		h.ServeHTTP(w, r)
	})
}
