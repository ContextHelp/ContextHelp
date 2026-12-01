package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// claimStep adds one claim node to the draft, as the claim extractor does.
type claimStep struct {
	pipeline.BaseContract
	add bool
}

func (s *claimStep) Name() string { return "claim-step" }
func (s *claimStep) Run(_ context.Context, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if !s.add {
		return d, nil
	}
	if d.Graph == nil {
		d.Graph = &storage.ObjectGraph{}
	}
	d.Graph.Nodes = append(d.Graph.Nodes, storage.GraphNode{
		ID: storage.NewNodeID(d.ID, storage.NodeTypeClaim, 0), NodeType: storage.NodeTypeClaim,
		Label: "a claim", Content: "a claim", Metadata: map[string]any{storage.ClaimMetaStableKey: "k"},
	})
	return d, nil
}

func claimJobs(t *testing.T, q *Queue) []*storage.Job {
	t.Helper()
	jobs, _, err := q.List(context.Background(), storage.JobFilter{Type: ClaimLinkJobType})
	if err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestIngestQueuesAClaimLinkJobForAnObjectWithClaims(t *testing.T) {
	for _, c := range []struct {
		name     string
		claims   bool
		handler  bool
		wantJobs int
	}{
		{"claims and a handler", true, true, 1},
		{"no claims", false, true, 0},
		{"no handler on this pool", true, false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newSubmissionEnv(t, &claimStep{add: c.claims})
			if c.handler {
				e.pool.Handle(ClaimLinkJobType, func(context.Context, *storage.Job) (string, error) { return "", nil })
			}
			job := makeJob("job-claims-" + strings.ReplaceAll(c.name, " ", "-"))
			job.Pipeline = "test.seen"
			got := e.run(t, job)
			jobs := claimJobs(t, e.q)
			if len(jobs) != c.wantJobs {
				t.Fatalf("%d claim-link jobs, want %d", len(jobs), c.wantJobs)
			}
			if c.wantJobs == 1 {
				var p ClaimLinkPayload
				if err := json.Unmarshal([]byte(jobs[0].Payload), &p); err != nil || p.ObjectID != got.ResultID {
					t.Errorf("payload %q, want object %s", jobs[0].Payload, got.ResultID)
				}
			}
		})
	}
}

type fakeModels struct {
	emb   claimlink.Embedder
	llm   claimlink.Generator
	notes []string
}

func (m fakeModels) ClaimLinkModels(context.Context) (claimlink.Embedder, claimlink.Generator, string, []string) {
	return m.emb, m.llm, "fake", m.notes
}

type oneEmbedder struct{}

func (oneEmbedder) Model(context.Context) (string, error)            { return "m", nil }
func (oneEmbedder) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0}, nil }

type complementsLLM struct{ calls int }

func (l *complementsLLM) Generate(_ context.Context, p string) (string, error) {
	l.calls++
	var items []string
	for i := 1; i <= strings.Count(p, "\nPair "); i++ {
		items = append(items, fmt.Sprintf(`{"pair": %d, "relation": "complements", "confidence": 0.7, "reason": "r"}`, i))
	}
	return "[" + strings.Join(items, ",") + "]", nil
}

// directObjects is the ClaimLinkObjects over a driver, as the system.
type directObjects struct{ drv storage.StorageDriver }

func (o directObjects) GetObject(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	return o.drv.Objects().Get(ctx, id)
}
func (o directObjects) UpdateObject(ctx context.Context, obj *storage.KnowledgeObject) error {
	return o.drv.Objects().Update(ctx, obj)
}

func claimObject(id, prop string, n int) *storage.KnowledgeObject {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	g := &storage.ObjectGraph{Stamped: true}
	raw := ""
	for i := 0; i < n; i++ {
		nid := storage.NewNodeID(id, storage.NodeTypeClaim, i)
		q := fmt.Sprintf("%s statement number %d.", prop, i)
		start := len([]rune(raw))
		raw += q + "\n"
		g.Nodes = append(g.Nodes, storage.GraphNode{ID: nid, NodeType: storage.NodeTypeClaim, Label: q, Content: q, Order: i,
			Metadata: map[string]any{storage.ClaimMetaQuoteStart: start, storage.ClaimMetaQuoteEnd: start + len([]rune(q)),
				storage.ClaimMetaLang: "en", storage.ClaimMetaStableKey: fmt.Sprintf("%s-%d", id, i)}})
		g.Edges = append(g.Edges, storage.GraphEdge{ID: nid + "->e", FromID: nid, ToID: "ctxt://entity/place/x", EdgeType: storage.EdgeTypeReferences})
	}
	return &storage.KnowledgeObject{ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: raw,
		ContentHash: "sha256:" + id, Graph: g, CreatedAt: now, UpdatedAt: now}
}

func newLinker(t *testing.T, models ClaimLinkModels, cfg config.ClaimLinkConfig) (*ClaimLinker, storage.StorageDriver) {
	t.Helper()
	drv := storageutil.NewTestDriver(t)
	if err := drv.Entities().Upsert(context.Background(), &storage.Entity{Slug: "place/x", Title: "x", Namespace: "place", CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	return &ClaimLinker{Objects: directObjects{drv}, Driver: drv, Models: models, Config: func() config.ClaimLinkConfig { return cfg }}, drv
}

func linkJob(id string) *storage.Job {
	return &storage.Job{ID: "j-" + id, Type: ClaimLinkJobType, Payload: `{"object_id":"` + id + `"}`}
}

func TestClaimLinkJobLinksAndRecordsTruncation(t *testing.T) {
	ctx := context.Background()
	llm := &complementsLLM{}
	l, drv := newLinker(t, fakeModels{emb: oneEmbedder{}, llm: llm}, config.ClaimLinkConfig{MaxCalls: 1, Batch: 2})
	for _, o := range []*storage.KnowledgeObject{claimObject("old", "Old", 3), claimObject("new", "New", 1)} {
		if err := drv.Objects().Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	res, err := l.Handle(ctx, linkJob("new"))
	if err != nil {
		t.Fatalf("Handle: %v", err)
	}
	if !strings.Contains(res, "2 complements") || !strings.Contains(res, "link_truncated: 1 pairs left") {
		t.Errorf("result %q", res)
	}
	obj, _ := drv.Objects().Get(ctx, "new")
	if obj.Metadata[storage.MetaLinkTruncated] != true || obj.Metadata[storage.MetaLinkPairsLeft] != float64(1) {
		t.Errorf("link_truncated not recorded: %v", obj.Metadata)
	}
	if _, linked := obj.Metadata[storage.MetaClaimsLinked]; linked {
		t.Errorf("a cut run must not mark the object claims_linked: %v", obj.Metadata)
	}
	// The next run resumes: the third pair is judged, the cut is cleared.
	l.Config = func() config.ClaimLinkConfig { return config.ClaimLinkConfig{} }
	res, err = l.Handle(ctx, linkJob("new"))
	if err != nil || !strings.Contains(res, "1 complements") || strings.Contains(res, "link_truncated") {
		t.Fatalf("resume: %q, %v", res, err)
	}
	obj, _ = drv.Objects().Get(ctx, "new")
	if _, still := obj.Metadata[storage.MetaLinkTruncated]; still {
		t.Errorf("link_truncated must clear once the object is fully linked: %v", obj.Metadata)
	}
	if obj.Metadata[storage.MetaClaimsLinked] != true {
		t.Errorf("a whole run must mark the object claims_linked: %v", obj.Metadata)
	}
	if llm.calls != 2 {
		t.Errorf("%d model calls over two runs, want 2", llm.calls)
	}
}

func TestClaimLinkJobWithoutModelsOrObjectDoesNothing(t *testing.T) {
	ctx := context.Background()
	l, drv := newLinker(t, fakeModels{notes: []string{"no model"}}, config.ClaimLinkConfig{})
	if err := drv.Objects().Create(ctx, claimObject("a", "A", 1)); err != nil {
		t.Fatal(err)
	}
	if res, err := l.Handle(ctx, linkJob("a")); err != nil || !strings.HasPrefix(res, "no models") {
		t.Errorf("without models: %q, %v", res, err)
	}
	if res, err := l.Handle(ctx, linkJob("ghost")); err != nil || res != "object gone" {
		t.Errorf("a deleted object: %q, %v", res, err)
	}
	if _, err := l.Handle(ctx, &storage.Job{Payload: "{"}); !pipeline.IsPermanent(err) {
		t.Errorf("a bad payload must fail for good, got %v", err)
	}
}
