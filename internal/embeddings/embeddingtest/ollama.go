package embeddingtest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
)

// Answers of an OllamaStub.
const (
	AnswerVector = "vector" // a usable vector
	AnswerZero   = "zero"   // HTTP 200 with an all-zero vector
	AnswerError  = "error"  // HTTP 500
)

// StubDimension is the dimension of an OllamaStub's vectors.
const StubDimension = 4

// OllamaStub serves Ollama's embedding API with faults on demand: answers
// no recording can be made of on request.
type OllamaStub struct {
	URL string

	mu      sync.Mutex
	answer  func(input string) string
	inputs  []string
	trigger func(input string) bool
	spoiled bool
	unload  func() bool
	unloads []string

	model   string // the model in memory, "" when none
	held    int    // requests in flight on it
	expired bool   // unload once the held requests end
	psFails bool
	psCalls int
}

// NewOllamaStub starts a stub that answers every input with a vector.
func NewOllamaStub(t testing.TB) *OllamaStub {
	t.Helper()
	s := &OllamaStub{}
	srv := httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Answer makes every input answer with kind.
func (s *OllamaStub) Answer(kind string) { s.AnswerBy(func(string) string { return kind }) }

// AnswerBy picks the answer per input.
func (s *OllamaStub) AnswerBy(fn func(input string) string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer = fn
}

// SpoilBy models a fault seen on some hardware: a text trigger matches
// answers all zero, and every text after it does too, until the model is
// unloaded.
func (s *OllamaStub) SpoilBy(trigger func(input string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trigger = trigger
}

// Spoil puts the model into the state a trigger text leaves it in.
func (s *OllamaStub) Spoil() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.spoiled = true
}

// Spoiled reports whether the model answers all zero until unloaded.
func (s *OllamaStub) Spoiled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.spoiled
}

// Hold models a request in flight on the model: until release is called, an
// unload is answered at once but only marks the model, which stays in
// memory, spoiled if it was, and takes new requests.
func (s *OllamaStub) Hold() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held++
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.held--; s.held == 0 && s.expired {
			s.drop()
		}
	})
}

// drop takes the model out of memory. s.mu is held.
func (s *OllamaStub) drop() { s.model, s.spoiled, s.expired = "", false, false }

// FailPS makes /api/ps answer HTTP 500.
func (s *OllamaStub) FailPS() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.psFails = true
}

// PSCalls is how often /api/ps was asked.
func (s *OllamaStub) PSCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.psCalls
}

// servePS lists the model in memory, under the other of its two names when
// it has two: with ":latest" and without. Letter case and the default
// registry are left out.
func (s *OllamaStub) servePS(w http.ResponseWriter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.psCalls++
	if s.psFails {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	models := []map[string]string{}
	if s.model != "" {
		name := strings.TrimPrefix(strings.ToLower(s.model), "registry.ollama.ai/library/")
		name, tagged := strings.CutSuffix(name, ":latest")
		if !tagged {
			name += ":latest"
		}
		models = append(models, map[string]string{"name": name, "model": name})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"models": models})
}

// OnUnload runs fn before each unload is answered; false answers HTTP 500.
// The model is fresh afterwards either way, unless a request is held.
func (s *OllamaStub) OnUnload(fn func() bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unload = fn
}

// Unloads are the models unloaded so far, in call order.
func (s *OllamaStub) Unloads() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.unloads...)
}

// Inputs are the texts embedded so far, in call order.
func (s *OllamaStub) Inputs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.inputs...)
}

// Model is a registry entry served by the stub.
func (s *OllamaStub) Model(id string, isDefault bool) registry.Model {
	return registry.Model{
		ModelID: id, Provider: "ollama", Dimension: StubDimension, IsDefault: isDefault,
		ConfigJSON: fmt.Sprintf(`{"backend":"ollama","model":"stub-embed","endpoint":%q}`, s.URL),
	}
}

func (s *OllamaStub) serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/api/show") {
		_, _ = w.Write([]byte(`{"model_info":{"general.architecture":"stub","stub.context_length":8192}}`))
		return
	}
	if strings.HasSuffix(r.URL.Path, "/api/ps") {
		s.servePS(w)
		return
	}
	if strings.HasSuffix(r.URL.Path, "/api/generate") {
		s.serveUnload(w, r)
		return
	}
	var req struct {
		Model string `json:"model"`
		Input string `json:"input"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	s.inputs = append(s.inputs, req.Input)
	s.model = req.Model
	kind := AnswerVector
	if s.answer != nil {
		kind = s.answer(req.Input)
	}
	if s.trigger != nil && s.trigger(req.Input) {
		s.spoiled = true
	}
	if s.spoiled {
		kind = AnswerZero
	}
	s.mu.Unlock()
	switch kind {
	case AnswerError:
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"Compute error"}`))
	case AnswerZero:
		_, _ = w.Write([]byte(`{"embeddings":[[0,0,0,0]],"prompt_eval_count":1}`))
	default:
		_, _ = w.Write([]byte(`{"embeddings":[[1,0.5,0,0]],"prompt_eval_count":1}`))
	}
}

// serveUnload takes the one /api/generate request an embedding client may
// send: {"model": M, "keep_alive": 0}, which unloads M. Anything else,
// a request that would load or run a model, is refused.
func (s *OllamaStub) serveUnload(w http.ResponseWriter, r *http.Request) {
	var req map[string]any
	_ = json.NewDecoder(r.Body).Decode(&req)
	model, _ := req["model"].(string)
	if len(req) != 2 || req["keep_alive"] != float64(0) || model == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.unloads = append(s.unloads, model)
	fn := s.unload
	s.mu.Unlock()
	ok := fn == nil || fn()
	s.mu.Lock()
	if s.held > 0 {
		s.expired = true
	} else {
		s.drop()
	}
	s.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	_, _ = w.Write([]byte(`{"done":true,"done_reason":"unload"}`))
}
