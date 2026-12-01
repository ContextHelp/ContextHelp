package rederive

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/claimlink"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// scriptedModel answers the prompts of the knowledge steps the way a
// local model would: the entities of a text in the namespace nsFor says,
// and one claim per window, quoting the first sentence.
func scriptedModel(nsFor *atomic.Value) func(string) (string, bool) {
	return func(prompt string) (string, bool) {
		switch {
		case strings.HasPrefix(prompt, "Identify named entities"):
			ns, _ := nsFor.Load().(string)
			// The type decides the namespace in v4 (a city is a place): the old
			// release's reply is one that calls the city a company.
			typ := "city"
			if ns == "org" {
				typ = "company"
			}
			return fmt.Sprintf(`[{"ns": %q, "name": "Paris", "type": %q}]`, ns, typ), true
		case strings.HasPrefix(prompt, "Extract the factual claims"):
			text := prompt[strings.LastIndex(prompt, "Passage:\n")+len("Passage:\n"):]
			first, _, _ := strings.Cut(text, ". ")
			b, _ := json.Marshal([]map[string]any{{"proposition": first, "quote": first, "kind": "fact", "entities": []string{"Paris"}}})
			return string(b), true
		}
		return "", false
	}
}

type oneVec struct{}

func (oneVec) Model(context.Context) (string, error)            { return "m", nil }
func (oneVec) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0}, nil }

type judgeLLM struct{ calls atomic.Int32 }

func (l *judgeLLM) Generate(_ context.Context, p string) (string, error) {
	l.calls.Add(1)
	var items []string
	for i := 1; i <= strings.Count(p, "\nPair "); i++ {
		items = append(items, fmt.Sprintf(`{"pair": %d, "relation": "complements", "confidence": 0.7, "reason": "r"}`, i))
	}
	return "[" + strings.Join(items, ",") + "]", nil
}

type models struct {
	llm *judgeLLM
}

func (m models) ClaimLinkModels(context.Context) (claimlink.Embedder, claimlink.Generator, string, []string) {
	return oneVec{}, m.llm, "fake", nil
}

type sysObjects struct{ s storage.ObjectStore }

func (o sysObjects) GetObject(ctx context.Context, id string) (*storage.KnowledgeObject, error) {
	return o.s.Get(ctx, id)
}
func (o sysObjects) UpdateObject(ctx context.Context, obj *storage.KnowledgeObject) error {
	return o.s.Update(ctx, obj)
}

// knowledgeEnv is a real service with a scripted model, a claim linker
// over the same store and the entity merge pass without models.
func knowledgeEnv(t *testing.T) (*realEnv, *atomic.Value, *judgeLLM, *Job) {
	t.Helper()
	e := newRealEnv(t)
	nsFor := &atomic.Value{}
	nsFor.Store("org")
	e.llm.custom.Store(scriptedModel(nsFor))
	judge := &judgeLLM{}
	linker := &jobs.ClaimLinker{
		Objects: sysObjects{e.driver.Objects()}, Driver: e.driver, Models: models{judge},
		Config: func() config.ClaimLinkConfig { return config.ClaimLinkConfig{} },
	}
	j := e.job()
	j.Text = func(ctx context.Context, id string) (string, error) { return e.get(id).RawContent, nil }
	j.Knowledge = &Knowledge{
		Objects: e.driver.Objects(), Entities: e.driver.Entities(),
		Link: func(ctx context.Context, id string) (bool, []string, error) {
			_, ok, notes, err := linker.LinkObject(ctx, id)
			return ok, notes, err
		},
		Merge: func(ctx context.Context, dry bool) (entitymerge.Report, error) {
			es := e.driver.Entities()
			return entitymerge.Run(ctx, entitymerge.Deps{
				Store:    es,
				Evidence: entitymerge.StoreEvidence{Entities: es, Edges: e.driver.Edges(), Objects: e.driver.Objects()},
			}, entitymerge.DefaultConfig(), entitymerge.Options{DryRun: dry})
		},
	}
	return e, nsFor, judge, j
}

// withoutClaims takes the claim nodes (and the edges that name them) out
// of o's graph: a document stored before claims existed.
func withoutClaims(o *storage.KnowledgeObject) {
	g := o.Graph
	isClaim := map[string]bool{}
	var nodes []storage.GraphNode
	for _, n := range g.Nodes {
		if n.NodeType == storage.NodeTypeClaim {
			isClaim[n.ID] = true
			continue
		}
		nodes = append(nodes, n)
	}
	var edges []storage.GraphEdge
	for _, e := range g.Edges {
		if !isClaim[e.FromID] && !isClaim[e.ToID] {
			edges = append(edges, e)
		}
	}
	g.Nodes, g.Edges = nodes, edges
}

const (
	parisFR = "Paris est la capitale de la France depuis des siècles. La ville compte plus de deux millions d'habitants dans ses murs."
	parisEN = "Paris is the capital of France since many centuries. The city counts more than two million inhabitants within its walls."
)

// Documents stored by the previous release gain claims and links, the
// merge pass runs once, the originals stay byte for byte, and the entity
// the old namespace holds is reported, not merged.
func TestEndToEnd_KnowledgeFollowsTheReDerive(t *testing.T) {
	e, nsFor, judge, job := knowledgeEnv(t)
	fr := e.ingest("text.short", "", parisFR)
	en := e.ingest("text.short", "", parisEN)
	e.record()
	rawFR, rawEN := e.get(fr.ID).RawContent, e.get(en.ID).RawContent
	// The documents the previous release stored: no claims, entities in
	// the namespace it chose.
	for _, o := range []*storage.KnowledgeObject{fr, en} {
		stored := e.get(o.ID)
		require.NotEmpty(t, stored.Claims(), "fixture: the ingest ran claim_extractor")
		withoutClaims(stored)
		require.NoError(t, e.driver.Objects().Update(ctxSystem(), stored))
		require.Contains(t, mentionSlugs(stored), "org/paris", "fixture: the old release named Paris an org")
	}
	// A release that re-versions entity_extractor: the old entity stays.
	e.bump("text.short", "entity_extractor")
	nsFor.Store("place")
	now := fr.CreatedAt
	require.NoError(t, e.driver.Entities().Upsert(ctxSystem(), &storage.Entity{Slug: "org/paris", Title: "Paris", Namespace: "org", CreatedAt: now, UpdatedAt: now}))

	callsBefore := e.llm.calls.Load()
	plan, err := job.Plan(context.Background())
	require.NoError(t, err)
	require.Equal(t, 2, plan.Stale)
	require.Equal(t, 2, plan.Links.ObjectsWithoutClaims)
	require.Equal(t, 1, plan.Links.Entities)
	require.Equal(t, callsBefore, e.llm.calls.Load(), "a plan calls no model")
	require.Zero(t, judge.calls.Load())
	require.Equal(t, 2, staleObjects(t, e.store(), e.reg), "a plan writes nothing")

	res, err := job.Run(context.Background(), "job-1")
	require.NoError(t, err)
	require.Equal(t, plan.Selected, res.Processed, "the dry run counted what the run did")
	kr := res.Knowledge
	require.Equal(t, plan.Links.ObjectsWithoutClaims, kr.WithClaims)
	require.Equal(t, 2, kr.Linked)
	require.Zero(t, kr.Failed)
	require.NotNil(t, kr.Merge, "the merge pass ran once for the batch")
	for _, id := range []string{fr.ID, en.ID} {
		o := e.get(id)
		require.NotEmpty(t, o.Claims(), id)
		done, _ := o.Metadata[storage.MetaClaimsLinked].(bool)
		require.True(t, done, "%s is marked linked", id)
		require.Contains(t, mentionSlugs(o), "place/paris", id)
	}
	require.Equal(t, rawFR, e.get(fr.ID).RawContent, "originals are untouched")
	require.Equal(t, rawEN, e.get(en.ID).RawContent, "originals are untouched")
	require.Equal(t, 1, kr.StaleEntities, "%+v", kr.Stale)
	require.Equal(t, "org/paris", kr.Stale[0].Slug)
	got, err := e.driver.Entities().Get(context.Background(), "org/paris")
	require.NoError(t, err)
	require.Empty(t, got.MergedInto, "the old namespace's entity is reported, never merged across")

	// The claim link job ran for real: the two claims about Paris were
	// judged against each other, once.
	require.Positive(t, judge.calls.Load(), "the linker asked the model")
	before := judge.calls.Load()
	again, err := job.Run(context.Background(), "job-2")
	require.NoError(t, err)
	require.Zero(t, again.Total)
	require.Equal(t, before, judge.calls.Load(), "a rerun judges nothing twice")
}

// The run is cut off after the first object: the rerun completes the
// rest, and every object ends re-derived and linked exactly once.
func TestEndToEnd_InterruptedKnowledgeRunResumes(t *testing.T) {
	e, nsFor, judge, job := knowledgeEnv(t)
	var ids []string
	for i := 0; i < 4; i++ {
		o := e.ingest("text.short", "", fmt.Sprintf("Paris is the capital of France, see note %d. The city counts more than two million inhabitants.", i))
		ids = append(ids, o.ID)
	}
	e.record()
	e.bump("text.short", "entity_extractor")
	nsFor.Store("place")

	ctx, cancel := context.WithCancel(context.Background())
	calls := int32(0)
	prev, _ := e.llm.custom.Load().(func(string) (string, bool))
	e.llm.custom.Store(func(p string) (string, bool) {
		if strings.HasPrefix(p, "Extract the factual claims") {
			if atomic.AddInt32(&calls, 1) == 2 {
				cancel() // stopped while the second object is re-derived
			}
		}
		return prev(p)
	})
	res, err := job.Run(ctx, "job-1")
	require.Error(t, err)
	require.True(t, res.Interrupted)
	require.Nil(t, res.Knowledge.Merge, "no merge pass for a batch that is not finished")
	require.Less(t, res.Processed, 4)

	e.llm.custom.Store(prev)
	res, err = job.Run(context.Background(), "job-2")
	require.NoError(t, err)
	require.Zero(t, staleObjects(t, e.store(), e.reg))
	require.NotNil(t, res.Knowledge.Merge)
	for _, id := range ids {
		done, _ := e.get(id).Metadata[storage.MetaClaimsLinked].(bool)
		require.True(t, done, "%s is linked after the rerun", id)
	}
	require.Positive(t, judge.calls.Load())
}

// A hosted group stays deferred without a budget, and nothing about it
// is linked or merged.
func TestEndToEnd_HostedGroupIsDeferredAndListed(t *testing.T) {
	e, _, judge, job := knowledgeEnv(t)
	e.ingest("text.short", "", parisEN)
	e.record()
	e.bump("text.short", "entity_extractor")
	e.useLLM(config.ProviderBackendConfig{Backend: "openai", Model: "gpt"})
	j := e.job()
	j.Knowledge, j.Text = job.Knowledge, job.Text
	res, err := j.Run(context.Background(), "job-1")
	require.NoError(t, err)
	require.Zero(t, res.Processed)
	require.Len(t, res.Deferred, 1, "%+v", res)
	require.Equal(t, "text.short", res.Deferred[0].Pipeline)
	require.Zero(t, res.Knowledge.WithClaims)
	require.Nil(t, res.Knowledge.Merge)
	require.Zero(t, judge.calls.Load())
	plan, err := j.Plan(context.Background())
	require.NoError(t, err)
	require.Len(t, plan.Deferred, 1)
	require.Zero(t, plan.Links.ObjectsWithoutClaims, "a deferred group is not previewed as work")
}
