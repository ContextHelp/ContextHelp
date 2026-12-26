package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/testguard"
)

func TestRunHappyPath(t *testing.T) {
	dir := t.TempDir()

	corpusPath := filepath.Join(dir, "corpus.yaml")
	if err := os.WriteFile(corpusPath, []byte(`
objects:
  - id: doc-auth
    text: "Authentication best practices for OAuth and OIDC"
    tags: [security, authn]
  - id: doc-search
    text: "Search recall regression after FTS tokenizer change"
    tags: [search, recall]
  - id: doc-noise
    text: "Lunch order for tomorrow's planning meeting"
    tags: [misc]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	queriesPath := filepath.Join(dir, "queries.yaml")
	if err := os.WriteFile(queriesPath, []byte(`
k: 2
queries:
  - id: q-auth
    query: "oauth authentication"
    expected_ids: [doc-auth]
  - id: q-recall
    query: "search recall"
    expected_ids: [doc-search]
`), 0o600); err != nil {
		t.Fatal(err)
	}

	req := request{
		Action:    "run",
		Candidate: candidate{Name: "current", Adapter: "ctxt-recall"},
		Input: map[string]any{
			"corpus":  corpusPath,
			"queries": queriesPath,
		},
	}
	reqData, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(bytes.NewReader(reqData), &out); err != nil {
		t.Fatalf("run: %v", err)
	}
	var resp response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v\n%s", err, out.String())
	}
	if got := resp.Metrics["queries_total"]; got != 2 {
		t.Errorf("queries_total = %v, want 2", got)
	}
	if got := resp.Metrics["recall_at_k"]; got < 0.99 {
		t.Errorf("recall_at_k = %v, want ~1.0 on the happy-path fixture", got)
	}
	if !strings.Contains(resp.Output, "mean recall@k") {
		t.Errorf("output missing summary line: %q", resp.Output)
	}
}

func TestRunMissingInputs(t *testing.T) {
	cases := []map[string]any{
		nil,
		{"queries": "x"},
		{"corpus": "x"},
	}
	for i, in := range cases {
		req := request{Action: "run", Input: in}
		data, _ := json.Marshal(req)
		var out bytes.Buffer
		err := run(bytes.NewReader(data), &out)
		if err == nil {
			t.Errorf("case %d: expected error, got nil (out=%s)", i, out.String())
		}
	}
}

func TestRunInvalidYAML(t *testing.T) {
	dir := t.TempDir()
	corpusPath := filepath.Join(dir, "corpus.yaml")
	if err := os.WriteFile(corpusPath, []byte("not: [valid"), 0o600); err != nil {
		t.Fatal(err)
	}
	queriesPath := filepath.Join(dir, "queries.yaml")
	if err := os.WriteFile(queriesPath, []byte("queries: []"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := request{Action: "run", Input: map[string]any{
		"corpus": corpusPath, "queries": queriesPath,
	}}
	data, _ := json.Marshal(req)
	var out bytes.Buffer
	if err := run(bytes.NewReader(data), &out); err == nil {
		t.Error("expected error on invalid YAML")
	}
}

func TestMain(m *testing.M) { os.Exit(testguard.Main(m, nil)) }

func writeFixtures(t *testing.T, queries string) map[string]any {
	t.Helper()
	dir := t.TempDir()
	corpus := filepath.Join(dir, "corpus.yaml")
	if err := os.WriteFile(corpus, []byte(`
objects:
  - id: doc-auth
    text: "Authentication best practices for OAuth and OIDC"
  - id: doc-noise
    text: "Lunch order for tomorrow's planning meeting"
  - id: doc-split-a
    text: "Refresh tokens are issued with every login"
  - id: doc-split-b
    text: "Key rotation runs on the first of the month"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	qp := filepath.Join(dir, "queries.yaml")
	if err := os.WriteFile(qp, []byte(queries), 0o600); err != nil {
		t.Fatal(err)
	}
	return map[string]any{"corpus": corpus, "queries": qp}
}

func runWith(t *testing.T, in map[string]any) (response, error) {
	t.Helper()
	data, _ := json.Marshal(request{Action: "run", Input: in})
	var out bytes.Buffer
	if err := run(bytes.NewReader(data), &out); err != nil {
		return response{}, err
	}
	var resp response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return resp, nil
}

// The adapter scores the product's retriever, not a token-overlap stand-in:
// a query whose words occur in no object finds nothing, a query with the
// words finds the object, and a quoted query whose words are split across
// two objects finds neither (quoted text requires every word; token
// overlap would have ranked both).
func TestRunScoresTheRealRetriever(t *testing.T) {
	in := writeFixtures(t, `
queries:
  - id: hit
    query: "oauth oidc"
    expected_ids: [doc-auth]
  - id: miss
    query: "kubernetes"
    expected_ids: [doc-auth]
  - id: split
    query: '"refresh rotation"'
    expected_ids: [doc-split-a, doc-split-b]
`)
	resp, err := runWith(t, in)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Metrics["queries_passing"] != 1 || resp.Metrics["recall_at_k"] != 1.0/3 {
		t.Errorf("metrics = %v, want 1 of 3 passing", resp.Metrics)
	}
}

func TestRunRejectsRemovedModes(t *testing.T) {
	in := writeFixtures(t, "queries:\n  - {id: q, query: oauth, expected_ids: [doc-auth]}\n")
	for _, mode := range []string{"fts_baseline", "vector_baseline", "bogus"} {
		in["mode"] = mode
		if _, err := runWith(t, in); err == nil {
			t.Errorf("mode %q accepted", mode)
		}
	}
}

// Hybrid mode embeds the corpus and queries through the configured endpoint
// (a loopback fake here) and runs both legs: the query's word is in no
// object, so only the vector leg can find one.
func TestRunHybridMode(t *testing.T) {
	srv, embeds := servicetest.FakeOllama(t)
	in := writeFixtures(t, "queries:\n  - {id: q, query: kubernetes, expected_ids: [doc-auth]}\n")
	if resp, err := runWith(t, in); err != nil || resp.Metrics["queries_passing"] != 0 {
		t.Fatalf("full text finds the query: metrics=%v err=%v", resp.Metrics, err)
	}
	in["mode"] = "hybrid"
	in["embedding_endpoint"] = srv.URL
	in["embedding_model"] = "fixture-embed"
	in["embedding_dimension"] = float64(len(servicetest.QueryVector))
	resp, err := runWith(t, in)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Metrics["queries_passing"] != 1 {
		t.Errorf("metrics = %v", resp.Metrics)
	}
	if embeds.Load() < 3 { // two objects and one query
		t.Errorf("embed calls = %d, want the corpus and the query embedded", embeds.Load())
	}
	delete(in, "embedding_endpoint")
	_, err = runWith(t, in)
	if err == nil || !strings.Contains(err.Error(), endpointEnv) {
		t.Errorf("hybrid without an endpoint: err = %v, want a message naming %s", err, endpointEnv)
	}
}

// The candidate's model is the one that embeds, so two candidates of a
// suite score two models; input.embedding_model is the default.
func TestRunEmbedsWithCandidateModel(t *testing.T) {
	srv, _, log := servicetest.FakeOllamaLog(t)
	in := writeFixtures(t, "queries:\n  - {id: q, query: oauth, expected_ids: [doc-auth]}\n")
	in["mode"] = "hybrid"
	in["embedding_endpoint"] = srv.URL
	in["embedding_model"] = "default-embed"
	in["embedding_dimension"] = float64(len(servicetest.QueryVector))
	for _, tc := range []struct{ candidate, want string }{
		{"proposed-embed", "proposed-embed"},
		{"", "default-embed"},
	} {
		before := len(log.Bodies())
		data, _ := json.Marshal(request{Action: "run", Candidate: candidate{Model: tc.candidate}, Input: in})
		if err := run(bytes.NewReader(data), &bytes.Buffer{}); err != nil {
			t.Fatal(err)
		}
		bodies := log.Bodies()[before:]
		if len(bodies) == 0 {
			t.Fatal("no embed calls")
		}
		for _, b := range bodies {
			if !strings.Contains(b, `"`+tc.want+`"`) {
				t.Errorf("candidate %q embedded with %s, want model %s", tc.candidate, b, tc.want)
			}
		}
	}
}
