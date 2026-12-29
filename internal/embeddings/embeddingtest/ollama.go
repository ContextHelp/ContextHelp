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

	mu     sync.Mutex
	answer func(input string) string
	inputs []string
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
	var req struct {
		Input string `json:"input"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	s.mu.Lock()
	s.inputs = append(s.inputs, req.Input)
	kind := AnswerVector
	if s.answer != nil {
		kind = s.answer(req.Input)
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
