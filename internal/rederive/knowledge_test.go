package rederive

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// kn is what the fake knowledge steps recorded.
type kn struct {
	mu    sync.Mutex
	links []string // ids linked, in order
	// sigAtLink is each object's signature when it was linked.
	sigAtLink map[string]string
	merges    []bool // dryRun of each merge call
	order     []string
	// linkErr, when set, decides the error of linking an object.
	linkErr func(id string) error
	// noModel makes Link answer "no local model".
	noModel bool
	report  entitymerge.Report
}

// knowledgeFixture gives the fixture a Knowledge over its own store whose
// re-derive of an object (the fake service) leaves claims and mentions as
// told: claimsOf says how many claims an object gets, mentionsOf which
// entities it names after the re-derive.
func (f *fixture) knowledge(claimsOf func(id string) int, mentionsOf func(id string) []string) *kn {
	f.t.Helper()
	k := &kn{sigAtLink: map[string]string{}}
	f.svc.plans["alpha"] = localPlan("a", "b", stepEntityExtractor, stepClaimExtractor)
	f.svc.onCall = func(id string) {
		ctx := context.Background()
		o, err := f.drv.Objects().Get(ctx, id)
		if err != nil {
			f.t.Fatal(err)
		}
		if mentionsOf != nil {
			o.Mentions = mentions.ParseSlice(prefixed(mentionsOf(id)))
		}
		if claimsOf != nil {
			withClaims(o, claimsOf(id))
		}
		if err := f.drv.Objects().Update(ctx, o); err != nil {
			f.t.Fatal(err)
		}
	}
	f.job.Knowledge = &Knowledge{
		Objects: f.drv.Objects(), Entities: f.drv.Entities(),
		Link: func(ctx context.Context, id string) (bool, []string, error) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.order = append(k.order, "link:"+id)
			if k.noModel {
				k.links = append(k.links, id)
				return false, []string{"no local language model"}, nil
			}
			if k.linkErr != nil {
				if err := k.linkErr(id); err != nil {
					return false, nil, err
				}
			}
			k.sigAtLink[id] = f.sigOf(id)
			k.links = append(k.links, id)
			// What the real linker records on a whole run.
			o, err := f.drv.Objects().Get(ctx, id)
			if err != nil {
				return false, nil, err
			}
			if o.Metadata == nil {
				o.Metadata = map[string]any{}
			}
			o.Metadata[storage.MetaClaimsLinked] = true
			return true, nil, f.drv.Objects().Update(ctx, o)
		},
		Merge: func(_ context.Context, dryRun bool) (entitymerge.Report, error) {
			k.mu.Lock()
			defer k.mu.Unlock()
			k.merges = append(k.merges, dryRun)
			k.order = append(k.order, fmt.Sprintf("merge:dry=%v", dryRun))
			return k.report, nil
		},
		LinkConfig: config.ClaimLinkConfig{MaxPairs: 10, MaxCalls: 2},
	}
	return k
}

func prefixed(slugs []string) []string {
	out := make([]string, len(slugs))
	for i, s := range slugs {
		out[i] = "ctxt://entity/" + s
	}
	return out
}

// withClaims gives o n claim nodes.
func withClaims(o *storage.KnowledgeObject, n int) {
	if n == 0 {
		o.Graph = nil
		return
	}
	g := &storage.ObjectGraph{Stamped: true}
	for i := 0; i < n; i++ {
		nid := storage.NewNodeID(o.ID, storage.NodeTypeClaim, i)
		q := fmt.Sprintf("statement %d of %s", i, o.ID)
		g.Nodes = append(g.Nodes, storage.GraphNode{ID: nid, NodeType: storage.NodeTypeClaim, Label: q, Content: q, Order: i,
			Metadata: map[string]any{storage.ClaimMetaQuoteStart: 0, storage.ClaimMetaQuoteEnd: len([]rune(q)), storage.ClaimMetaLang: "en"}})
	}
	o.Graph = g
}

func (f *fixture) entity(slug, title string) {
	f.t.Helper()
	ns, _, _ := cutSlug(slug)
	now := time.Now()
	if err := f.drv.Entities().Upsert(context.Background(), &storage.Entity{Slug: slug, Title: title, Namespace: ns, CreatedAt: now, UpdatedAt: now}); err != nil {
		f.t.Fatal(err)
	}
}

func cutSlug(s string) (ns, name string, ok bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == '/' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}

func (f *fixture) named(slug, lang, label, object string) {
	f.t.Helper()
	l, ok := storage.NewEntityLabel(slug, lang, label, storage.LabelKindPref, object, time.Now())
	if !ok {
		f.t.Fatal("label")
	}
	if _, err := f.drv.Entities().AddLabels(context.Background(), []storage.EntityLabel{l}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) setMentions(id string, slugs ...string) {
	f.t.Helper()
	ctx := context.Background()
	o, err := f.drv.Objects().Get(ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	var us []uri.URI
	for _, s := range slugs {
		u, _ := mentions.Parse("ctxt://entity/" + s)
		us = append(us, u)
	}
	o.Mentions = us
	if err := f.drv.Objects().Update(ctx, o); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) object(id string) *storage.KnowledgeObject {
	f.t.Helper()
	o, err := f.drv.Objects().Get(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return o
}

func always(n int) func(string) int { return func(string) int { return n } }

func TestPlanLinks_PreviewsTheKnowledgeSteps(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	k := f.knowledge(nil, nil)
	k.report = entitymerge.Report{Plan: entitymerge.Plan{Entities: 3, Pairs: 4, Embeddings: 5, ModelCalls: 2}}
	// An object that holds claims no linker run completed.
	f.add("old", "alpha@v1", alphaNew)
	f.withTexts(map[string]string{"fr1": frText, "fr2": frText, "en1": enText, "xx1": xxText, "cur": frText, "old": frText})
	o := f.object("old")
	withClaims(o, 2)
	if err := f.drv.Objects().Update(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	f.entity("org/paris", "Paris")
	f.entity("place/paris", "Paris")
	f.named("place/paris", "fr", "Paris", "fr1")
	if _, err := f.drv.Entities().BackfillLabels(context.Background()); err != nil {
		t.Fatal(err)
	}

	plan, err := f.job.Plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	lp := plan.Links
	if lp == nil {
		t.Fatal("no Links in the plan")
	}
	if lp.ObjectsWithoutClaims != 4 || lp.Backlog != 1 {
		t.Errorf("without claims %d, backlog %d; want 4 and 1: %+v", lp.ObjectsWithoutClaims, lp.Backlog, lp)
	}
	// Per object: the windows claim_extractor reads, plus one entity call.
	want := 4 + claimWindows(frText)*2 + claimWindows(enText) + claimWindows(xxText)
	if lp.ExtractionCalls != want {
		t.Errorf("extraction calls = %d, want %d", lp.ExtractionCalls, want)
	}
	if lp.ClaimPairs != 5*10 || lp.ClaimLinkCalls != 5*2 {
		t.Errorf("claim bounds = %d pairs, %d calls; want 50 and 10", lp.ClaimPairs, lp.ClaimLinkCalls)
	}
	if lp.EntityPairs != 4 || lp.EntityEmbeddings != 5 || lp.EntityModelCalls != 2 {
		t.Errorf("merge plan = %+v", lp)
	}
	if lp.Entities != 2 || lp.EntitiesWithoutNames != 1 {
		t.Errorf("entities %d, without names %d; want 2 and 1 (org/paris has only its title)", lp.Entities, lp.EntitiesWithoutNames)
	}
	if !slices.Equal(k.merges, []bool{true}) {
		t.Errorf("the preview must plan the merge, not run it: %v", k.merges)
	}
	if len(k.links) != 0 || f.stale() != 4 || len(f.svc.called()) != 0 {
		t.Errorf("a preview wrote: links %v stale %d calls %v", k.links, f.stale(), f.svc.called())
	}
}

func TestPlanLinks_FollowsTheLanguageFilter(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.knowledge(nil, nil)
	f.job.Languages = []string{"fr"}
	plan, err := f.job.Plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if plan.Links.ObjectsWithoutClaims != 2 {
		t.Errorf("objects without claims = %d, want the 2 French ones", plan.Links.ObjectsWithoutClaims)
	}
}

// The preview's object counts are the run's: dry-run counts equal a real
// run on the same instance.
func TestPlanLinks_CountsEqualARealRun(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	f.knowledge(always(2), nil)
	plan, err := f.job.Plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if res.Processed != plan.Selected || res.Knowledge.WithClaims != plan.Links.ObjectsWithoutClaims {
		t.Errorf("run re-derived %d, %d with claims; plan said %d and %d", res.Processed, res.Knowledge.WithClaims, plan.Selected, plan.Links.ObjectsWithoutClaims)
	}
	if got := res.Knowledge.Linked; got != plan.Links.ObjectsWithoutClaims+plan.Links.Backlog {
		t.Errorf("linked %d, plan %d + %d", got, plan.Links.ObjectsWithoutClaims, plan.Links.Backlog)
	}
}

func TestRun_LinksEachReDerivedObjectAfterItIsCurrent(t *testing.T) {
	f := newFixture(t)
	f.add("o1", "alpha@v1", alphaOld)
	f.add("o2", "alpha@v1", alphaOld)
	f.add("o3", "alpha@v1", alphaOld) // gets no claims: nothing to link
	k := f.knowledge(func(id string) int {
		if id == "o3" {
			return 0
		}
		return 2
	}, nil)
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(k.links, []string{"o1", "o2"}) {
		t.Fatalf("linked %v, want o1 and o2", k.links)
	}
	for id, sig := range k.sigAtLink {
		if sig != alphaNew {
			t.Errorf("%s linked while its signature was %q: it must be current first", id, sig)
		}
	}
	if kr := res.Knowledge; kr.WithClaims != 2 || kr.Linked != 2 || kr.Queued != 0 || kr.Failed != 0 {
		t.Errorf("knowledge result = %+v", kr)
	}
}

func TestRun_WithoutLinkerTheWorkersLinkAndTheRunCounts(t *testing.T) {
	f := newFixture(t)
	f.add("o1", "alpha@v1", alphaOld)
	f.add("o2", "alpha@v1", alphaOld)
	k := f.knowledge(always(1), nil)
	f.job.Knowledge.Link = nil
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if kr := res.Knowledge; kr.Queued != 2 || kr.Linked != 0 {
		t.Errorf("knowledge result = %+v, want 2 queued for the workers", kr)
	}
	if len(k.links) != 0 {
		t.Errorf("the run linked %v itself", k.links)
	}
}

func TestRun_MergePassRunsOnceAfterTheBatch(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"o1", "o2", "o3"} {
		f.add(id, "alpha@v1", alphaOld)
	}
	k := f.knowledge(always(1), nil)
	k.report = entitymerge.Report{Plan: entitymerge.Plan{ModelCalls: 3}, Merged: 2, Pending: 5, Distinct: 1}
	p := &fakeProgress{}
	f.job.Progress = p
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(k.merges, []bool{false}) {
		t.Fatalf("merge calls (dry run flags) = %v, want exactly one real pass", k.merges)
	}
	if last := k.order[len(k.order)-1]; last != "merge:dry=false" {
		t.Errorf("the merge pass must follow every link: %v", k.order)
	}
	m := res.Knowledge.Merge
	if m == nil || m.Merged != 2 || m.Pending != 5 || m.Distinct != 1 || m.ModelCalls != 3 {
		t.Errorf("merge result = %+v", m)
	}
	if p.knowledge == nil || p.knowledge.Merge == nil || p.knowledge.Merge.Merged != 2 || p.knowledge.Links.Linked != 3 {
		t.Errorf("status knowledge = %+v: the steps must show in the upgrade status", p.knowledge)
	}
}

func TestRun_NoMergePassWhenNothingWasReDerived(t *testing.T) {
	f := newFixture(t)
	f.add("cur", "alpha@v1", alphaNew)
	k := f.knowledge(always(1), nil)
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if len(k.merges) != 0 {
		t.Errorf("merge ran %v with nothing re-derived", k.merges)
	}
}

func TestRun_NoMergePassWhenTheRunStopsEarly(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"o1", "o2", "o3"} {
		f.add(id, "alpha@v1", alphaOld)
	}
	k := f.knowledge(always(1), nil)
	f.svc.cost = 1
	f.job.Budget = 1.5 // the second object crosses it
	res, err := f.run()
	if err == nil || !res.Interrupted {
		t.Fatalf("want a budget stop, got %v %+v", err, res)
	}
	if len(k.merges) != 0 {
		t.Errorf("merge ran on a run that did not finish the batch: %v", k.merges)
	}
	// What was re-derived before the stop was linked at once.
	if !slices.Equal(k.links, []string{"o1", "o2"}) {
		t.Errorf("linked %v, want o1 and o2", k.links)
	}
}

func TestRun_InterruptedRunResumesLinkingWhereItStopped(t *testing.T) {
	f := newFixture(t)
	ids := []string{"o1", "o2", "o3", "o4"}
	for _, id := range ids {
		f.add(id, "alpha@v1", alphaOld)
	}
	k := f.knowledge(always(1), nil)
	ctx, cancel := context.WithCancel(context.Background())
	inner := f.svc.onCall
	f.svc.onCall = func(id string) {
		inner(id)
		if id == "o2" {
			cancel() // the process is stopped while o2 is being re-derived
		}
	}
	res, err := f.job.Run(ctx, "job-1")
	if err == nil || !res.Interrupted {
		t.Fatalf("want an interrupted run, got %v %+v", err, res)
	}
	if len(k.merges) != 0 {
		t.Errorf("merge ran in an interrupted run: %v", k.merges)
	}
	first := slices.Clone(k.links)

	// The rerun finishes: the objects not yet re-derived, and the object
	// cut off between its stamp and its link.
	f.svc.onCall = inner
	res, err = f.run()
	if err != nil {
		t.Fatal(err)
	}
	if f.stale() != 0 {
		t.Errorf("stale = %d after the rerun", f.stale())
	}
	all := append(slices.Clone(first), k.links[len(first):]...)
	slices.Sort(all)
	if !slices.Equal(all, ids) {
		t.Errorf("objects linked over both runs = %v, each exactly once, want %v", all, ids)
	}
	for _, id := range ids {
		if linkedMark, _ := f.object(id).Metadata[storage.MetaClaimsLinked].(bool); !linkedMark {
			t.Errorf("%s is not marked linked", id)
		}
	}
	if len(k.merges) != 1 {
		t.Errorf("merge passes over both runs = %v, want exactly the one that finished the batch", k.merges)
	}
}

func TestRun_LinkFailureLeavesTheObjectUnlinkedForTheNextRun(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"o1", "o2", "o3"} {
		f.add(id, "alpha@v1", alphaOld)
	}
	k := f.knowledge(always(1), nil)
	k.linkErr = func(id string) error {
		if id == "o2" {
			return errors.New("model went away")
		}
		return nil
	}
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if kr := res.Knowledge; kr.Failed != 1 || kr.Linked != 2 {
		t.Fatalf("knowledge result = %+v, want 1 failed and 2 linked", kr)
	}
	if res.Processed != 3 || f.stale() != 0 {
		t.Errorf("a failed link must not undo the re-derive: %+v stale %d", res, f.stale())
	}
	if len(k.merges) != 1 {
		t.Errorf("the merge pass still runs: %v", k.merges)
	}
	// Next run: nothing stale, the sweep finds o2 and links it.
	k.linkErr = nil
	res, err = f.run()
	if err != nil {
		t.Fatal(err)
	}
	if kr := res.Knowledge; kr.Linked != 1 || kr.Backlog != 1 {
		t.Errorf("rerun knowledge = %+v, want the one unlinked object swept", kr)
	}
	if linkedMark, _ := f.object("o2").Metadata[storage.MetaClaimsLinked].(bool); !linkedMark {
		t.Error("o2 is not linked after the rerun")
	}
}

func TestRun_NoLocalModelStopsLinkingAndSaysWhy(t *testing.T) {
	f := newFixture(t)
	for _, id := range []string{"o1", "o2", "o3"} {
		f.add(id, "alpha@v1", alphaOld)
	}
	k := f.knowledge(always(1), nil)
	k.noModel = true
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if len(k.links) != 1 {
		t.Errorf("linker asked %d times, want once: the others would say the same", len(k.links))
	}
	kr := res.Knowledge
	if kr.Linked != 0 || len(kr.Notes) == 0 {
		t.Errorf("knowledge result = %+v, want no link and the reason", kr)
	}
	if res.Processed != 3 {
		t.Errorf("processed = %d: a missing linker model must not stop the re-derive", res.Processed)
	}
}

func TestRun_LanguageFilterLimitsTheSweep(t *testing.T) {
	f := newFixture(t)
	f.corpus()
	k := f.knowledge(nil, nil)
	// Two objects hold unlinked claims from an earlier run, one per language.
	for _, id := range []string{"fr1", "en1"} {
		o := f.object(id)
		withClaims(o, 1)
		if err := f.drv.Objects().Update(context.Background(), o); err != nil {
			t.Fatal(err)
		}
	}
	f.job.Languages = []string{"fr"}
	if _, err := f.run(); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(k.links, "en1") {
		t.Errorf("linked %v: en1 is outside --language fr", k.links)
	}
	if !slices.Contains(k.links, "fr1") {
		t.Errorf("linked %v: fr1 is selected", k.links)
	}
}

func TestRun_StaleEntitiesAreReportedNeverMerged(t *testing.T) {
	f := newFixture(t)
	f.add("o1", "alpha@v1", alphaOld)
	f.add("o2", "alpha@v1", alphaOld)
	f.add("keeper", "alpha@v1", alphaNew)
	for _, slug := range []string{"org/paris", "place/paris", "org/seine", "place/seine", "org/orange"} {
		f.entity(slug, slug[len("org/"):])
	}
	f.named("org/paris", "und", "Paris", "o1")
	f.named("place/paris", "fr", "Paris", "o1")
	// o1 and o2 named v3's org/paris, org/seine; o1 also org/orange which
	// "keeper" (not re-derived) still names.
	f.setMentions("o1", "org/paris", "org/seine", "org/orange")
	f.setMentions("o2", "org/paris")
	f.setMentions("keeper", "org/orange")
	k := f.knowledge(nil, func(id string) []string {
		if id == "o1" {
			return []string{"place/paris", "place/seine"}
		}
		return []string{"place/paris"}
	})
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	kr := res.Knowledge
	got := map[string][]string{}
	for _, s := range kr.Stale {
		got[s.Slug] = s.ReplacedBy
	}
	if kr.StaleEntities != 2 || len(got) != 2 {
		t.Fatalf("stale = %+v, want org/paris and org/seine", kr.Stale)
	}
	if !slices.Equal(got["org/paris"], []string{"place/paris"}) {
		t.Errorf("org/paris replaced by %v, want place/paris", got["org/paris"])
	}
	if _, ok := got["org/orange"]; ok {
		t.Error("org/orange is still mentioned by an object the run did not touch: it is not stale")
	}
	// Reported, not merged: the entities are as they were.
	e, err := f.drv.Entities().Get(context.Background(), "org/paris")
	if err != nil || e.MergedInto != "" {
		t.Errorf("org/paris = %+v, %v: a re-derive must not merge across namespaces", e, err)
	}
	if len(k.merges) != 1 || k.merges[0] {
		t.Errorf("only the semantic pass may run: %v", k.merges)
	}
}

func TestRun_WithoutKnowledgeNothingChanges(t *testing.T) {
	f := newFixture(t)
	f.add("o1", "alpha@v1", alphaOld)
	res, err := f.run()
	if err != nil {
		t.Fatal(err)
	}
	if res.Knowledge != nil {
		t.Errorf("knowledge = %+v without a Knowledge", res.Knowledge)
	}
	plan, err := func() (Plan, error) {
		f.withTexts(map[string]string{"o1": enText})
		return f.job.Plan(context.Background())
	}()
	if err != nil || plan.Links != nil {
		t.Errorf("plan links = %+v, %v", plan.Links, err)
	}
}
