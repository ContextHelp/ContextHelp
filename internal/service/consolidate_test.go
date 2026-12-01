package service

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/retrieval"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

type cspec struct {
	quote, lang string
	entities    []string
}

// consolidateStore seeds objects with claims, entities, labels and links
// straight into a driver.
type consolidateStore struct {
	t   *testing.T
	drv storage.StorageDriver
}

func newConsolidateService(t *testing.T) (*Service, *consolidateStore) {
	drv := storageutil.NewTestDriver(t)
	svc := New(drv, jobs.NewQueue(drv.Jobs()), nil, search.NewEngine(drv), "", nil)
	return svc, &consolidateStore{t: t, drv: drv}
}

func (c *consolidateStore) entity(slug string, labels ...[3]string) { // lang, label, source object
	c.t.Helper()
	ctx := context.Background()
	require.NoError(c.t, c.drv.Entities().Upsert(ctx, &storage.Entity{Slug: slug, Title: labels[0][1], Namespace: strings.SplitN(slug, "/", 2)[0], ContentStatus: storage.ContentStatusFull}))
	for _, l := range labels {
		lab, ok := storage.NewEntityLabel(slug, l[0], l[1], storage.LabelKindPref, l[2], time.Now())
		require.True(c.t, ok)
		_, err := c.drv.Entities().AddLabels(ctx, []storage.EntityLabel{lab})
		require.NoError(c.t, err)
	}
}

func (c *consolidateStore) object(id string, tags []string, classed bool, specs ...cspec) {
	c.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	g := &storage.ObjectGraph{Stamped: true}
	var raw strings.Builder
	var mentions []string
	for i, s := range specs {
		start := len([]rune(raw.String()))
		raw.WriteString(s.quote + "\n")
		nid := storage.NewNodeID(id, storage.NodeTypeClaim, i)
		n := storage.GraphNode{ID: nid, NodeType: storage.NodeTypeClaim, Label: s.quote, Content: s.quote, Order: i, Metadata: map[string]any{
			storage.ClaimMetaQuoteStart: start, storage.ClaimMetaQuoteEnd: start + len([]rune(s.quote)),
			storage.ClaimMetaLang: s.lang, storage.ClaimMetaKind: "fact", storage.ClaimMetaStableKey: fmt.Sprintf("%s-%d", id, i),
		}}
		if classed {
			storage.SetNodeClasses(&n, []string{"personal"})
		}
		g.Nodes = append(g.Nodes, n)
		for _, e := range s.entities {
			g.Edges = append(g.Edges, storage.GraphEdge{ID: nid + "->" + e, FromID: nid, ToID: "ctxt://entity/" + e, EdgeType: storage.EdgeTypeReferences})
			mentions = append(mentions, e)
		}
	}
	o := &storage.KnowledgeObject{ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: raw.String(), TextContent: raw.String(),
		ContentHash: "sha256:" + id, Graph: g, Metadata: map[string]any{"title": "doc " + id}, CreatedAt: now, UpdatedAt: now}
	for _, tg := range tags {
		o.Tags = append(o.Tags, storage.Tag{Label: tg})
	}
	require.NoError(c.t, c.drv.Objects().Create(context.Background(), o))
	for _, m := range mentions {
		_, err := c.drv.Edges().CreateMissing(context.Background(), []*storage.Edge{{
			ID: "m-" + id + "-" + m, FromType: storage.EdgeEndpointObject, FromID: id, ToType: storage.EdgeEndpointEntity,
			ToID: "ctxt://entity/" + m, EdgeType: storage.EdgeTypeMentions, Weight: 1, CreatedAt: now,
		}})
		require.NoError(c.t, err)
	}
}

func (c *consolidateStore) filler(n int) {
	for i := 0; i < n; i++ {
		c.rawObject(fmt.Sprintf("fill%02d", i), fmt.Sprintf("Note %d: when the meaning of the day was a thing, it was about something else.", i))
	}
}

func (c *consolidateStore) link(typ, from, to string) {
	c.t.Helper()
	inv := map[string]string{"contradicts": "contradicted-by"}
	edges := []*storage.Edge{{ID: typ + from + to, FromType: "claim", FromID: from, ToType: "claim", ToID: to, EdgeType: typ, Weight: 1, CreatedAt: time.Now()}}
	if i, ok := inv[typ]; ok {
		edges = append(edges, &storage.Edge{ID: i + to + from, FromType: "claim", FromID: to, ToType: "claim", ToID: from, EdgeType: i, Weight: 1, CreatedAt: time.Now()})
	}
	require.NoError(c.t, c.drv.Edges().CreateAll(context.Background(), edges))
}

func (c *consolidateStore) viewer(caps bool) context.Context {
	c.t.Helper()
	sharingtest.EnsurePrincipal(c.t, c.drv, "prn_reader", storage.PrincipalKindPerson, "reader")
	pol := sharing.Policy{
		Name: fmt.Sprintf("public-only-%v", caps), Data: "tag==public",
		Fields:         map[string][]string{"*": {sharing.FieldAll}},
		ExcludeClasses: []string{"personal"},
		Capabilities:   sharing.Capabilities{Search: sharing.SearchModes, Entities: caps},
	}
	sharingtest.Grant(c.t, c.drv, pol, "prn_reader")
	v, err := sharing.CompileFor(context.Background(), c.drv.Sharing(), "prn_reader", "", time.Now())
	require.NoError(c.t, err)
	return sharing.WithViewer(context.Background(), v)
}

const (
	cdEn = "Zorblax Station was commissioned in 2031 by the orbital council."
	cdFr = "La station Zorblaxe a été mise en service en 2031 par le conseil orbital."
)

// The seed search reads the content words of a question, in the language
// asked; a French question reaches the English document through the label.
func TestConsolidate_FrenchQuestionReachesEnglishClaim(t *testing.T) {
	svc, st := newConsolidateService(t)
	st.entity("org/zorblax", [3]string{"en", "Zorblax Station", ""}, [3]string{"fr", "Station Zorblaxe", ""})
	st.object("en1", []string{"public"}, false, cspec{cdEn, "en", []string{"org/zorblax"}})
	st.object("fr1", []string{"public"}, false, cspec{cdFr, "fr", []string{"org/zorblax"}})
	st.filler(30)

	res, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Quand la station Zorblaxe a-t-elle été mise en service ?"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	var texts []string
	for _, s := range res.Statements {
		texts = append(texts, s.Text)
	}
	assert.Contains(t, texts, cdEn, "the English claim is reached through the entity")
	assert.Contains(t, texts, cdFr)
	assert.Equal(t, "en", res.Language)
	assert.Equal(t, "Zorblax Station", res.Entities[0].Label)
	assert.Equal(t, consolidate.CoverageClaims, res.Coverage.Basis)

	fr, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblaxe", Language: "fr"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.Equal(t, "Station Zorblaxe", fr.Entities[0].Label)

	_, err = svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "x", Language: "xx"}, retrieval.SemanticSource{})
	assert.ErrorIs(t, err, ErrInvalidConsolidate)
	_, err = svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: " "}, retrieval.SemanticSource{})
	assert.ErrorIs(t, err, ErrInvalidConsolidate)
	_, err = svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax", Cursor: "bad"}, retrieval.SemanticSource{})
	assert.ErrorIs(t, err, ErrInvalidConsolidate)
}

func TestConsolidate_TranslateIsReportedNotSilent(t *testing.T) {
	svc, st := newConsolidateService(t)
	st.object("en1", []string{"public"}, false, cspec{cdEn, "en", nil})
	res, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax Station", Translate: true}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.NotNil(t, res.Translation)
	assert.Equal(t, consolidate.TranslationUnavailable, res.Translation.Status)
	assert.NotEmpty(t, res.Translation.Notice)
}

// A restricted viewer sees the statements of the objects it sees, the
// labels carried by objects it sees, and the links whose two ends it
// sees; nothing of the hidden object leaks through the entity, the link
// or the thread.
func TestConsolidate_RestrictedViewerSeesNoHiddenClaimLabelOrLink(t *testing.T) {
	svc, st := newConsolidateService(t)
	hiddenText := "Zorblax Station secretly leaks 9000 units of the ZXQ-HIDDEN reagent."
	st.entity("org/zorblax",
		[3]string{"en", "Zorblax Station", "vis1"},
		[3]string{"fr", "Station Secrete-Cachee", "hid1"})
	st.object("vis1", []string{"public"}, false, cspec{cdEn, "en", []string{"org/zorblax"}})
	st.object("hid1", []string{"private"}, false, cspec{hiddenText, "en", []string{"org/zorblax"}})
	st.object("vis2", []string{"public"}, false, cspec{"Zorblax Station seats 40 crew.", "en", []string{"org/zorblax"}})
	st.link("contradicts", storage.NewNodeID("vis1", storage.NodeTypeClaim, 0), storage.NewNodeID("hid1", storage.NodeTypeClaim, 0))
	st.filler(30)

	owner, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.Len(t, owner.Threads, 1, "the owner sees the conflict")

	ctx := st.viewer(true)
	got, err := svc.Consolidate(ctx, ConsolidateRequest{Query: "Zorblax Station", Language: "fr"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	blob := fmt.Sprintf("%+v", got.KnowledgeSet)
	assert.NotContains(t, blob, "ZXQ-HIDDEN", "the hidden claim")
	assert.NotContains(t, blob, "hid1", "the hidden object")
	assert.NotContains(t, blob, "Secrete-Cachee", "the label only a hidden object carried")
	assert.Empty(t, got.Threads, "a link needs both ends visible")
	assert.NotEmpty(t, got.Statements)
	assert.Equal(t, "Zorblax Station", got.Entities[0].Label, "the visible label is the only one left")
}

func TestConsolidate_ViewerWithoutEntitiesCapabilityIsObjectsOnly(t *testing.T) {
	svc, st := newConsolidateService(t)
	st.entity("org/zorblax", [3]string{"en", "Zorblax Station", "vis1"})
	st.object("vis1", []string{"public"}, false, cspec{cdEn, "en", []string{"org/zorblax"}})
	st.filler(10)
	got, err := svc.Consolidate(st.viewer(false), ConsolidateRequest{Query: "Zorblax Station commissioned"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.Empty(t, got.Entities)
	assert.Equal(t, consolidate.CoverageObjectsOnly, got.Coverage.Basis)
	require.NotEmpty(t, got.Statements)
	for _, s := range got.Statements {
		assert.Empty(t, s.Entities)
		assert.Empty(t, s.Evidence[0].ClaimID)
	}
}

func TestConsolidate_ClassedClaimIsNotReleased(t *testing.T) {
	svc, st := newConsolidateService(t)
	st.entity("org/zorblax", [3]string{"en", "Zorblax Station", "vis1"})
	st.object("vis1", []string{"public"}, false, cspec{cdEn, "en", []string{"org/zorblax"}})
	st.object("vis2", []string{"public"}, true, cspec{"Zorblax Station keeps a PERSONAL-CLASSED diary.", "en", []string{"org/zorblax"}})
	st.filler(20)
	claimed := func(res *ConsolidateResult) bool {
		for _, s := range res.Statements {
			for _, e := range s.Evidence {
				if e.ClaimID != "" && strings.Contains(e.Quote, "PERSONAL-CLASSED") {
					return true
				}
			}
		}
		return false
	}
	got, err := svc.Consolidate(st.viewer(true), ConsolidateRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.False(t, claimed(got), "the classed claim node is not released as a claim")
	owner, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "Zorblax Station"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.True(t, claimed(owner))
}

// The seed's full-text leg reads a question by its content words: the
// question words and function words of its language are not required to
// match (they made the leg return nothing for any question), and any one
// content word may match, ranked by how many and how rare.
func TestConsolidate_QuestionSeedsByContentWords(t *testing.T) {
	svc, st := newConsolidateService(t)
	st.rawObject("audit", "The quarterly audit of the harbor was finished in March by the port authority.")
	st.rawObject("fr", "L'audit trimestriel du port a été terminé en mars par l'autorité portuaire.")
	st.filler(10)

	seeded := func(q string) []string {
		res, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: q}, retrieval.SemanticSource{})
		require.NoError(t, err, q)
		var ids []string
		for _, s := range res.Statements {
			ids = append(ids, s.Evidence[0].ObjectID)
		}
		return ids
	}
	assert.Contains(t, seeded("When was the quarterly audit of the harbor finished?"), "audit",
		"question words and function words are not required to match")
	res, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "When was the quarterly audit of the harbor finished?"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	assert.LessOrEqual(t, res.Coverage.Seed, 2, "function words do not pull every note that holds them into the seed")
	assert.Contains(t, seeded("Quand l'audit trimestriel du port a-t-il été terminé ?"), "fr")
	assert.Contains(t, seeded("harbor audit zzzunknownword"), "audit", "one matching content word is enough")
}

func (c *consolidateStore) rawObject(id, text string) {
	c.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(c.t, c.drv.Objects().Create(context.Background(), &storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: text, TextContent: text,
		ContentHash: "sha256:" + id, Metadata: map[string]any{"title": "doc " + id}, CreatedAt: now, UpdatedAt: now,
	}))
}

// Entity pages are derived from the knowledge: they do not seed a set,
// and the constant the builder skips is the type pages are stored under.
func TestConsolidate_EntityPagesAreNotSeeds(t *testing.T) {
	assert.Equal(t, EntityPageType, consolidate.EntityPageType)
	svc, st := newConsolidateService(t)
	st.rawObject("audit", "The quarterly audit of the harbor was finished in March.")
	now := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 25; i++ {
		text := fmt.Sprintf("Harbor audit entity page %d: the quarterly audit of the harbor.", i)
		require.NoError(t, st.drv.Objects().Create(context.Background(), &storage.KnowledgeObject{
			ID: fmt.Sprintf("page%02d", i), Type: EntityPageType, Status: storage.ObjectStatusActive, RawContent: text, TextContent: text,
			ContentHash: fmt.Sprintf("sha256:page%d", i), CreatedAt: now, UpdatedAt: now,
		}))
	}
	res, err := svc.Consolidate(ownerCtx(), ConsolidateRequest{Query: "quarterly audit of the harbor"}, retrieval.SemanticSource{})
	require.NoError(t, err)
	require.Len(t, res.Statements, 1)
	assert.Equal(t, "audit", res.Statements[0].Evidence[0].ObjectID)
	assert.Equal(t, 1, res.Coverage.Seed)
}
