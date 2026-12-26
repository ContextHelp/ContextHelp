// Command ben-adapter-ctxt-recall is a hop.top/ben binary plugin that
// scores ctxt's recall on a fixed corpus + query list by running the
// product's own retriever: objects are ingested through the sectioner (and,
// in hybrid mode, the embedding step) into a SQLite driver, and each query
// goes through Service.Find.
//
// It implements ben's binary adapter stdio JSON protocol (see
// hop.top/ben/internal/adapter/binary.go): read one request JSON object
// from stdin, write one response JSON object to stdout, all logs to stderr.
//
// Inputs (from spec.input):
//
//	corpus  - path to a YAML file with {objects: [{id, text, tags}]}
//	queries - path to a YAML file with {k, queries: [{id, query, expected_ids, k}]}
//	mode    - "fts" (default): the full-text leg, no network.
//	          "hybrid": full text fused with the vector leg. Needs a
//	          running Ollama: the endpoint comes from input.embedding_endpoint
//	          or the CTXT_RECALL_EMBEDDING_ENDPOINT environment variable
//	          and has no default; the candidate's model names the model
//	          (input.embedding_model when it has none) and
//	          input.embedding_dimension (default 1024) its vector size.
//
// Outputs: recall_at_k (mean recall@k), queries_total, queries_passing
// (any expected id found), queries_failing, and a human-readable summary.
// A non-zero exit signals an infrastructure failure; a low score exits 0.
//
// The per-failure-class scorecard lives in internal/eval/classes.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/projection"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob/local"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
)

// endpointEnv names the environment variable holding the Ollama endpoint
// of hybrid mode. There is no default: a suite never carries a live address.
const endpointEnv = "CTXT_RECALL_EMBEDDING_ENDPOINT"

// Protocol shapes mirror hop.top/ben/internal/adapter.binaryAdapter*, kept
// local so the adapter runs even if ben's internal API drifts.

type request struct {
	Action    string         `json:"action"`
	Candidate candidate      `json:"candidate"`
	Input     map[string]any `json:"input"`
}

type candidate struct {
	Name    string `json:"name"`
	Adapter string `json:"adapter"`
	Cmd     string `json:"cmd"`
	Model   string `json:"model"`
}

type response struct {
	Metrics map[string]float64 `json:"metrics"`
	Output  string             `json:"output"`
}

type corpusObject struct {
	ID   string   `yaml:"id"`
	Text string   `yaml:"text"`
	Tags []string `yaml:"tags,omitempty"`
}

type queryCase struct {
	ID          string   `yaml:"id"`
	Query       string   `yaml:"query"`
	ExpectedIDs []string `yaml:"expected_ids"`
	K           int      `yaml:"k,omitempty"`
}

type corpusFile struct {
	Objects []corpusObject `yaml:"objects"`
}

type queriesFile struct {
	Queries []queryCase `yaml:"queries"`
	K       int         `yaml:"k,omitempty"` // default k if per-query omitted
}

func main() {
	if err := run(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "ben-adapter-ctxt-recall: %v\n", err)
		os.Exit(1)
	}
}

func run(in io.Reader, out io.Writer) error {
	data, err := io.ReadAll(in)
	if err != nil {
		return fmt.Errorf("read stdin: %w", err)
	}
	if len(data) == 0 {
		return fmt.Errorf("empty request on stdin")
	}
	var req request
	if err := json.Unmarshal(data, &req); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}

	corpusPath, _ := req.Input["corpus"].(string)
	queriesPath, _ := req.Input["queries"].(string)
	mode, _ := req.Input["mode"].(string)
	if mode == "" {
		mode = "fts"
	}
	if corpusPath == "" {
		return fmt.Errorf("input.corpus is required")
	}
	if queriesPath == "" {
		return fmt.Errorf("input.queries is required")
	}
	if mode != "fts" && mode != "hybrid" {
		return fmt.Errorf("unsupported mode %q (valid: fts, hybrid)", mode)
	}

	corpus, err := loadCorpus(corpusPath)
	if err != nil {
		return fmt.Errorf("load corpus: %w", err)
	}
	qf, err := loadQueries(queriesPath)
	if err != nil {
		return fmt.Errorf("load queries: %w", err)
	}
	if len(qf.Queries) == 0 {
		return fmt.Errorf("queries file %q is empty", queriesPath)
	}
	defaultK := qf.K
	if defaultK == 0 {
		defaultK = 5
	}

	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	rt, err := newRetriever(ctx, mode, req.Candidate.Model, req.Input, corpus)
	if err != nil {
		return err
	}
	defer rt.close()

	var sumRecall float64
	passing := 0
	lines := make([]string, 0, len(qf.Queries))
	for _, q := range qf.Queries {
		k := q.K
		if k == 0 {
			k = defaultK
		}
		ranked, err := rt.search(ctx, q.Query, k)
		if err != nil {
			return fmt.Errorf("query %s: %w", q.ID, err)
		}
		top := make(map[string]struct{}, len(ranked))
		for _, id := range ranked {
			top[id] = struct{}{}
		}
		hits := 0
		for _, want := range q.ExpectedIDs {
			if _, ok := top[want]; ok {
				hits++
			}
		}
		recall := float64(hits) / float64(len(q.ExpectedIDs))
		sumRecall += recall
		if hits > 0 {
			passing++
		}
		lines = append(lines, fmt.Sprintf("  %-24s  recall@%d=%0.3f  (%d/%d expected found)",
			q.ID, k, recall, hits, len(q.ExpectedIDs)))
	}
	total := len(qf.Queries)
	mean := sumRecall / float64(total)
	resp := response{
		Metrics: map[string]float64{
			"recall_at_k":     mean,
			"queries_total":   float64(total),
			"queries_passing": float64(passing),
			"queries_failing": float64(total - passing),
		},
		Output: fmt.Sprintf("ctxt recall harness - mode=%s corpus=%d objects queries=%d\n"+
			"mean recall@k = %0.3f  passing=%d failing=%d\n%s",
			mode, len(corpus), total, mean, passing, total-passing, strings.Join(lines, "\n")),
	}
	return json.NewEncoder(out).Encode(resp)
}

// retriever is the product's find path over a scratch SQLite driver.
type retriever struct {
	svc   *service.Service
	sem   retrieval.SemanticSource
	mode  string
	drv   *sqlite.Driver
	tmp   string
	embed bool
	pipes pipeline.Registry
}

func (r *retriever) close() {
	_ = r.drv.Close(context.Background())
	_ = os.RemoveAll(r.tmp)
}

// search returns the ids Service.Find ranks for query, best first. Hybrid
// mode never falls back to full text: a fallback would score the FTS leg as
// the fused result.
func (r *retriever) search(ctx context.Context, query string, limit int) ([]string, error) {
	noFallback := false
	res, err := r.svc.Find(ctx, service.FindRequest{
		Query: query, Mode: r.mode, Limit: limit,
		Search: service.FindSearch{FallbackToFTS: &noFallback},
	}, r.sem)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(res.Objects))
	for i, o := range res.Objects {
		ids[i] = o.ID
	}
	return ids, nil
}

func newRetriever(ctx context.Context, mode, model string, in map[string]any, corpus []corpusObject) (*retriever, error) {
	tmp, err := os.MkdirTemp("", "ctxt-recall-*")
	if err != nil {
		return nil, err
	}
	blobs, err := local.New(filepath.Join(tmp, "blobs"))
	if err != nil {
		return nil, err
	}
	drv, err := sqlite.New(filepath.Join(tmp, "recall.db"), blobs)
	if err != nil {
		return nil, err
	}
	if err := drv.Init(ctx); err != nil {
		return nil, err
	}
	pipes, err := builtins.ConfiguredRegistryWithOpts(builtins.BuildOpts{})
	if err != nil {
		return nil, err
	}
	r := &retriever{mode: mode, drv: drv, tmp: tmp, embed: mode == "hybrid", pipes: pipes}
	r.svc = service.New(drv, jobs.NewQueue(drv.Jobs()), pipes,
		search.NewEngine(drv), "", nil, config.Config{Search: config.DefaultSearchConfig()})

	var models *registry.Store
	var pr embeddings.ProviderResolver
	if r.embed {
		endpoint, _ := in["embedding_endpoint"].(string)
		if endpoint == "" {
			endpoint = os.Getenv(endpointEnv)
		}
		if model == "" {
			model, _ = in["embedding_model"].(string)
		}
		if endpoint == "" {
			return nil, fmt.Errorf("hybrid mode needs an Ollama endpoint: set %s (or input.embedding_endpoint)", endpointEnv)
		}
		if model == "" {
			return nil, fmt.Errorf("hybrid mode needs a candidate model or input.embedding_model")
		}
		dim := 1024
		if d, ok := in["embedding_dimension"].(float64); ok {
			dim = int(d)
		}
		if models, err = registry.ForDriver(drv); err != nil {
			return nil, err
		}
		pr = embeddings.NewProviderResolver(&embeddings.Resolver{})
		m := registry.Model{
			ModelID: model + "@recall", Provider: "ollama", Dimension: dim,
			ConfigJSON: fmt.Sprintf(`{"backend":"ollama","model":%q,"endpoint":%q}`, model, endpoint),
		}
		if err := models.Register(ctx, m, true); err != nil {
			return nil, err
		}
		if err := drv.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)); err != nil {
			return nil, err
		}
		r.sem = retrieval.SemanticSource{Models: models, Resolver: pr}
	}

	for _, o := range corpus {
		if err := r.ingest(ctx, o, models, pr); err != nil {
			return nil, fmt.Errorf("ingest %s: %w", o.ID, err)
		}
	}
	return r, nil
}

// ingest runs the real sectioner (and embedding step in hybrid mode) over o
// and stores the object, its tags and its vectors.
func (r *retriever) ingest(ctx context.Context, o corpusObject, models *registry.Store, pr embeddings.ProviderResolver) error {
	now := time.Now().Truncate(time.Second)
	ko := &storage.KnowledgeObject{ID: o.ID, Type: "text", RawContent: o.Text, CreatedAt: now, UpdatedAt: now}
	// The product picks the pipeline from the content: short unstructured
	// text goes to text.short, which has no sectioner.
	var stepList []pipeline.PipelineStep
	if r.pipes.SelectPipeline("", o.Text) == pipeline.TextLong {
		stepList = append(stepList, steps.NewSectioner())
	}
	if r.embed {
		stepList = append(stepList, steps.NewEmbeddingGenerator(models, pr))
	}
	var err error
	for _, s := range stepList {
		if ko, err = s.Run(ctx, ko); err != nil {
			return fmt.Errorf("step %s: %w", s.Name(), err)
		}
	}
	if ko.Graph == nil && len(o.Tags) > 0 {
		ko.Graph = &storage.ObjectGraph{}
	}
	for i, tag := range o.Tags {
		ko.Graph.Nodes = append(ko.Graph.Nodes, storage.GraphNode{
			ID: storage.NewNodeID(o.ID, storage.NodeTypeTag, i), NodeType: storage.NodeTypeTag,
			Label: tag, Content: tag, Order: i,
		})
	}
	ko.Sections = projection.ProjectDocument(ko).Sections
	ko.Tags = projection.ProjectIndex(ko).Tags
	if err := r.drv.Objects().Create(ctx, ko); err != nil {
		return err
	}
	if r.embed {
		if len(ko.Vectors) == 0 {
			return fmt.Errorf("no vector produced; is the embedding endpoint up?")
		}
		return r.drv.Embeddings().Put(ctx, o.ID, ko.Vectors)
	}
	return nil
}

func loadCorpus(path string) ([]corpusObject, error) {
	data, err := os.ReadFile(path) //nolint:gosec // fixture path from suite YAML
	if err != nil {
		return nil, err
	}
	var f corpusFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	if len(f.Objects) == 0 {
		return nil, fmt.Errorf("%s: no objects", path)
	}
	for i, o := range f.Objects {
		if o.ID == "" {
			return nil, fmt.Errorf("%s: object[%d] missing id", path, i)
		}
		if o.Text == "" {
			return nil, fmt.Errorf("%s: object %q missing text", path, o.ID)
		}
	}
	return f.Objects, nil
}

func loadQueries(path string) (*queriesFile, error) {
	data, err := os.ReadFile(path) //nolint:gosec // fixture path from suite YAML
	if err != nil {
		return nil, err
	}
	var f queriesFile
	if err := yaml.Unmarshal(data, &f); err != nil {
		return nil, err
	}
	for i, q := range f.Queries {
		if q.ID == "" {
			return nil, fmt.Errorf("%s: query[%d] missing id", path, i)
		}
		if q.Query == "" {
			return nil, fmt.Errorf("%s: query %q missing query text", path, q.ID)
		}
		if len(q.ExpectedIDs) == 0 {
			return nil, fmt.Errorf("%s: query %q missing expected_ids", path, q.ID)
		}
	}
	return &f, nil
}
