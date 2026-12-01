package entitymerge_test

import (
	"context"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/entitymerge"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func newDriver(t *testing.T) storage.StorageDriver {
	t.Helper()
	d, err := sqlite.New(":memory:", storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close(context.Background()) })
	return d
}

func mention(t *testing.T, d storage.StorageDriver, obj, slug string) {
	t.Helper()
	e := &storage.Edge{
		ID: obj + ">" + slug, FromType: storage.EdgeEndpointObject, FromID: obj,
		ToType: storage.EdgeEndpointEntity, ToID: "ctxt://entity/" + slug,
		EdgeType: storage.EdgeTypeMentions, Weight: 1, CreatedAt: t0,
	}
	if err := d.Edges().Create(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

func TestStoreEvidenceReadsPassagesCoMentionsFiguresAndThreads(t *testing.T) {
	ctx := context.Background()
	d := newDriver(t)
	es := d.Entities()
	put(t, es, "place/germany", "Germany", nil, 0)
	put(t, es, "place/berlin", "Berlin", nil, 0)
	put(t, es, "place/munich", "Munich", nil, 0)
	put(t, es, "place/munchen", "München", nil, 0)
	if err := es.Merge(ctx, "place/munchen", "place/munich", storage.MergeManual); err != nil {
		t.Fatal(err)
	}
	for _, o := range []*storage.KnowledgeObject{
		{ID: "o1", Type: "note", RawContent: "Intro. Germany has 83200000 inhabitants and reunified in 1990. More.",
			Metadata: map[string]any{entitymerge.MetaDocLanguage: "en"}, SessionID: "s1", CreatedAt: t0, UpdatedAt: t0},
		{ID: "o2", Type: "note", RawContent: "secret", Encrypted: true, Metadata: map[string]any{"thread_id": "t9"}, CreatedAt: t0, UpdatedAt: t0},
	} {
		if err := d.Objects().Create(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	label(t, es, "place/germany", "en", "Germany", "o1")
	mention(t, d, "o1", "place/germany")
	mention(t, d, "o1", "place/berlin")
	mention(t, d, "o1", "place/munchen") // a merged name: it counts as its winner
	mention(t, d, "o2", "place/germany")

	ev := entitymerge.StoreEvidence{Entities: es, Edges: d.Edges(), Objects: d.Objects()}
	e, _ := es.Get(ctx, "place/germany")
	labels, _ := es.Labels(ctx, "place/germany")
	p, err := ev.Profile(ctx, e, labels)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.CoMentioned, []string{"place/berlin", "place/munich"}) {
		t.Errorf("co-mentioned = %v, want berlin and munich (the winner of the merged name)", p.CoMentioned)
	}
	if !slices.Equal(p.Figures, []string{"1990", "83200000"}) {
		t.Errorf("figures = %v", p.Figures)
	}
	if !slices.Equal(p.Threads, []string{"session:s1", "thread:t9"}) || !slices.Equal(p.Langs, []string{"en"}) {
		t.Errorf("threads = %v langs = %v", p.Threads, p.Langs)
	}
	if len(p.Contexts) == 0 || p.Contexts[0].Norm != "germany" || p.Contexts[0].Lang != "en" {
		t.Errorf("contexts = %+v, want the sentence that holds the name", p.Contexts)
	}
	for _, c := range p.Contexts {
		if c.Sentence == "secret" {
			t.Error("an encrypted object gave a passage")
		}
	}
}
