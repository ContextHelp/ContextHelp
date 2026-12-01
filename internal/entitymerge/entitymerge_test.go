package entitymerge_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

var t0 = time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)

func newStore(t *testing.T) storage.EntityStore {
	t.Helper()
	d, err := sqlite.New(":memory:", storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close(context.Background()) })
	return d.Entities()
}

// put stores an entity of namespace ns created hours after t0.
func put(t *testing.T, es storage.EntityStore, slug, title string, aliases []string, hours int) {
	t.Helper()
	at := t0.Add(time.Duration(hours) * time.Hour)
	ns := slug[:slices.Index([]byte(slug), '/')]
	if err := es.Upsert(context.Background(), &storage.Entity{
		Slug: slug, Title: title, Namespace: ns, Aliases: aliases, CreatedAt: at, UpdatedAt: at,
	}); err != nil {
		t.Fatal(err)
	}
}

func label(t *testing.T, es storage.EntityStore, slug, lang, text, source string) {
	t.Helper()
	l, ok := storage.NewEntityLabel(slug, lang, text, storage.LabelKindAlt, source, t0)
	if !ok {
		t.Fatalf("not a label: %q", text)
	}
	if _, err := es.AddLabels(context.Background(), []storage.EntityLabel{l}); err != nil {
		t.Fatal(err)
	}
}

func pairs(cs []entitymerge.Candidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Loser+">"+c.Winner+":"+string(c.Method))
	}
	slices.Sort(out)
	return out
}

func TestCandidatesExactAndFoldedMatchesAcrossLanguages(t *testing.T) {
	es := newStore(t)
	// The registry entity knows Allemagne as an alias; a French document
	// minted its own placeholder from the surface form.
	put(t, es, "place/germany", "Germany", []string{"Allemagne"}, 0)
	put(t, es, "place/allemagne", "Allemagne", nil, 5)
	// Same text as written, other language label.
	put(t, es, "place/montreal", "Montréal", nil, 1)
	put(t, es, "place/montreal-en", "Montréal", nil, 6)
	// Accents differ: folded match, not exact.
	put(t, es, "place/lyon", "Lyon", nil, 2)
	put(t, es, "place/lyon-fr", "Lyón", nil, 7)
	// Not a match: transliteration variants are stage 1, not this.
	put(t, es, "person/mohamed", "Mohamed", nil, 3)
	put(t, es, "person/muhammad", "Muhammad", nil, 8)

	got, err := entitymerge.Candidates(context.Background(), es, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"place/allemagne>place/germany:exact",
		"place/lyon-fr>place/lyon:fold",
		"place/montreal-en>place/montreal:exact",
	}
	if !slices.Equal(pairs(got), want) {
		t.Errorf("candidates = %v, want %v", pairs(got), want)
	}
}

func TestCandidatesNeverCrossANamespace(t *testing.T) {
	es := newStore(t)
	// The false friend: a company and a fruit named alike.
	put(t, es, "org/orange", "Orange", nil, 0)
	put(t, es, "concept/orange", "Orange", nil, 1)
	label(t, es, "org/orange", "fr", "Orange", "o1")
	label(t, es, "concept/orange", "fr", "orange", "o2")
	for _, ns := range []string{"", "org", "concept"} {
		got, err := entitymerge.Candidates(context.Background(), es, ns)
		if err != nil || len(got) != 0 {
			t.Errorf("Candidates(%q) = %v, %v; want none across namespaces", ns, pairs(got), err)
		}
	}
	// And Apply on a hand-made cross-namespace pair is refused by the store.
	out := entitymerge.Apply(context.Background(), es, []entitymerge.Candidate{{Loser: "concept/orange", Winner: "org/orange", Method: storage.MergeExact}})
	if len(out) != 1 || out[0].Merged || out[0].Refused == "" {
		t.Errorf("Apply = %+v, want a refusal", out)
	}
	if e, _ := es.Get(context.Background(), "concept/orange"); e.MergedInto != "" {
		t.Errorf("a cross-namespace pair merged: %+v", e)
	}
}

func TestCandidatesWinnerIsTheOldestAndClustersClose(t *testing.T) {
	es := newStore(t)
	// a~b share "alpha", b~c share "bravo": one cluster, oldest wins.
	put(t, es, "k/a", "Alpha", nil, 5)
	put(t, es, "k/b", "Alpha", []string{"Bravo"}, 1)
	put(t, es, "k/c", "Bravo", nil, 9)
	got, _ := entitymerge.Candidates(context.Background(), es, "k")
	want := []string{"k/a>k/b:exact", "k/c>k/b:exact"}
	if !slices.Equal(pairs(got), want) {
		t.Errorf("candidates = %v, want %v", pairs(got), want)
	}
	// Equal ages: the smaller slug wins.
	put(t, es, "k/y", "Zulu", nil, 0)
	put(t, es, "k/x", "Zulu", nil, 0)
	got, _ = entitymerge.Candidates(context.Background(), es, "k")
	if !slices.Contains(pairs(got), "k/y>k/x:exact") {
		t.Errorf("candidates = %v, want k/y into k/x on a tie", pairs(got))
	}
}

func TestCandidatesIgnoreFormerLabelsAndSplitPairs(t *testing.T) {
	es := newStore(t)
	put(t, es, "k/old", "Gamma", nil, 0)
	put(t, es, "k/new", "Delta", nil, 1)
	former, _ := storage.NewEntityLabel("k/new", "en", "Gamma", storage.LabelKindFormer, "o1", t0)
	if _, err := es.AddLabels(context.Background(), []storage.EntityLabel{former}); err != nil {
		t.Fatal(err)
	}
	if got, _ := entitymerge.Candidates(context.Background(), es, "k"); len(got) != 0 {
		t.Errorf("a former name drove a merge: %v", pairs(got))
	}

	put(t, es, "k/p", "Sigma", nil, 0)
	put(t, es, "k/q", "Sigma", nil, 1)
	ctx := context.Background()
	if err := es.Merge(ctx, "k/q", "k/p", storage.MergeManual); err != nil {
		t.Fatal(err)
	}
	if err := es.Unmerge(ctx, "k/q"); err != nil {
		t.Fatal(err)
	}
	if got, _ := entitymerge.Candidates(ctx, es, "k"); len(got) != 0 {
		t.Errorf("a pair an operator split came back: %v", pairs(got))
	}
}

func TestApplyMergesAndSkipsWhatIsAlreadyMerged(t *testing.T) {
	es := newStore(t)
	ctx := context.Background()
	put(t, es, "k/a", "Alpha", nil, 0)
	put(t, es, "k/b", "Alpha", nil, 1)
	put(t, es, "k/c", "alpha", nil, 2)
	cands, _ := entitymerge.Candidates(ctx, es, "k")
	out := entitymerge.Apply(ctx, es, cands)
	merged := 0
	for _, o := range out {
		if o.Merged {
			merged++
		}
	}
	if merged != 2 {
		t.Fatalf("merged %d, want 2: %+v", merged, out)
	}
	for _, slug := range []string{"k/b", "k/c"} {
		if e, _ := es.Get(ctx, slug); e.MergedInto != "k/a" {
			t.Errorf("%s merged into %q, want k/a", slug, e.MergedInto)
		}
	}
	// A second pass finds nothing left, and applying the old plan again
	// skips what is merged instead of failing.
	if again, _ := entitymerge.Candidates(ctx, es, "k"); len(again) != 0 {
		t.Errorf("candidates after the merge = %v", pairs(again))
	}
	for _, o := range entitymerge.Apply(ctx, es, cands) {
		if o.Merged || o.Refused != "" || o.Skipped == "" {
			t.Errorf("replayed plan: %+v, want skipped", o)
		}
	}
}

func objectWithMentions(id string, mentions ...[3]string) *storage.KnowledgeObject {
	g := &storage.ObjectGraph{}
	for i, m := range mentions {
		g.Nodes = append(g.Nodes, storage.GraphNode{
			ID: id + "/entity_mention/" + string(rune('0'+i)), NodeType: storage.NodeTypeEntityMention,
			Label:    "ctxt://entity/" + m[0],
			Metadata: map[string]any{storage.MentionMetaLabel: m[1], storage.MentionMetaLabelLang: m[2]},
		})
	}
	return &storage.KnowledgeObject{ID: id, Graph: g}
}

func TestAttachMentionLabelsRecordsAndMerges(t *testing.T) {
	es := newStore(t)
	ctx := context.Background()
	// An English document minted place/germany; its title and the French
	// doc's surface form, once labelled, are the same key.
	put(t, es, "place/germany", "Germany", []string{"Allemagne"}, 0)
	put(t, es, "place/allemagne", "Allemagne", nil, 5) // the placeholder the French mention made
	obj := objectWithMentions("doc-fr", [3]string{"place/allemagne", "Allemagne", "fr"})

	res, err := entitymerge.AttachMentionLabels(ctx, es, obj, t0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Labels != 1 || res.Merged != 1 {
		t.Errorf("result = %+v, want one label recorded and one merge", res)
	}
	if e, _ := es.Get(ctx, "place/allemagne"); e.MergedInto != "place/germany" || e.MergeMethod != string(storage.MergeExact) {
		t.Errorf("placeholder = %+v, want merged into germany by exact label (Allemagne, the alias)", e)
	}
	got, _ := es.Labels(ctx, "place/germany")
	var fr *storage.EntityLabel
	for i, l := range got {
		if l.Lang == "fr" {
			fr = &got[i]
		}
	}
	if fr == nil || fr.SourceObjectID != "doc-fr" || fr.EntitySlug != "place/allemagne" || fr.Canonical != "place/germany" {
		t.Errorf("the French label = %+v, want it owned by the placeholder, from doc-fr, shown on germany", fr)
	}
	// Idempotent: nothing new is recorded or merged.
	if res, err = entitymerge.AttachMentionLabels(ctx, es, obj, t0); err != nil || res.Labels != 0 || res.Merged != 0 {
		t.Errorf("again = %+v, %v; want nothing new", res, err)
	}
}

func TestAttachMentionLabelsDoesNotRejoinASplitPair(t *testing.T) {
	es := newStore(t)
	ctx := context.Background()
	put(t, es, "place/paris", "Paris", nil, 0)
	put(t, es, "place/paris-tx", "Paris", nil, 1)
	if err := es.Merge(ctx, "place/paris-tx", "place/paris", storage.MergeFold); err != nil {
		t.Fatal(err)
	}
	if err := es.Unmerge(ctx, "place/paris-tx"); err != nil {
		t.Fatal(err)
	}
	obj := objectWithMentions("doc-tx", [3]string{"place/paris-tx", "Paris", "en"})
	if res, err := entitymerge.AttachMentionLabels(ctx, es, obj, t0); err != nil || res.Merged != 0 {
		t.Errorf("result = %+v, %v; an operator's split must hold", res, err)
	}
	if e, _ := es.Get(ctx, "place/paris-tx"); e.MergedInto != "" {
		t.Errorf("rejoined: %+v", e)
	}
}

func TestAttachMentionLabelsIgnoresMentionsWithoutASurfaceForm(t *testing.T) {
	es := newStore(t)
	put(t, es, "person/bo", "Bo", nil, 0)
	obj := &storage.KnowledgeObject{ID: "d", Graph: &storage.ObjectGraph{Nodes: []storage.GraphNode{{
		ID: "d/entity_mention/0", NodeType: storage.NodeTypeEntityMention, Label: "ctxt://entity/person/bo",
		Metadata: map[string]any{storage.ProvenanceSourceField: storage.MentionSourceRawContent},
	}}}}
	if res, err := entitymerge.AttachMentionLabels(context.Background(), es, obj, t0); err != nil || res.Labels != 0 {
		t.Errorf("result = %+v, %v; a literal mention has no surface form", res, err)
	}
}

func TestCandidatesHoldBackHomonymsOfOneNamespace(t *testing.T) {
	ctx := context.Background()
	es := newStore(t)
	// Paris in France, and a registry entity for Paris in Tennessee that
	// carries the bare name as an alias: one key, two places.
	put(t, es, "place/paris", "Paris", nil, 0)
	put(t, es, "place/paris-tn", "Paris, Tennessee", []string{"Paris"}, 1)
	// Two qualified entities that share the bare name differ by qualifier.
	put(t, es, "place/mercury-planet", "Mercury (planet)", []string{"Mercury"}, 2)
	put(t, es, "place/mercury-element", "Mercury (element)", []string{"Mercury"}, 3)
	// External identifiers that share nothing.
	put(t, es, "org/acme-a", "Acme", nil, 4)
	put(t, es, "org/acme-b", "Acme", nil, 5)
	for slug, id := range map[string]string{"org/acme-a": "https://id.example/1", "org/acme-b": "https://id.example/2"} {
		e, _ := es.Get(ctx, slug)
		e.Metadata = map[string]any{entitymerge.MetaSameAs: id}
		if err := es.Upsert(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	// Same qualifier on both: one place under two spellings still joins.
	put(t, es, "place/paris-tx-a", "Paris (Texas)", []string{"Paris"}, 6)
	put(t, es, "place/paris-tx-b", "Paris, Texas", []string{"Paris"}, 7)

	got, err := entitymerge.Candidates(ctx, es, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"place/paris-tx-b>place/paris-tx-a:exact"}
	if !slices.Equal(pairs(got), want) {
		t.Errorf("candidates = %v, want only the pair that agrees on its qualifier %v", pairs(got), want)
	}
}

func TestAttachMentionLabelsHoldsBackAHomonym(t *testing.T) {
	ctx := context.Background()
	es := newStore(t)
	put(t, es, "place/paris", "Paris", nil, 0)
	put(t, es, "place/paris-texas", "Paris, Texas", nil, 1)
	obj := objectWithMentions("doc-en", [3]string{"place/paris-texas", "Paris", "en"})
	res, err := entitymerge.AttachMentionLabels(ctx, es, obj, t0)
	if err != nil || res.Labels != 1 || res.Merged != 0 {
		t.Errorf("result = %+v, %v; the bare Paris label must not join France and Texas", res, err)
	}
	if e, _ := es.Get(ctx, "place/paris-texas"); e.MergedInto != "" {
		t.Errorf("Paris, Texas merged into %q", e.MergedInto)
	}
}
