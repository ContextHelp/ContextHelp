package consolidate_test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	eiffel = "place/eiffel-tower"
	enDone = "The Eiffel Tower was completed in 1889."
	frDone = "La tour Eiffel a été achevée en 1889."
	frTall = "La tour Eiffel mesure 330 mètres de hauteur."
	enTall = "The Eiffel Tower is 324 meters tall."
)

// eiffelWorld: the tower in two languages, the same completion fact
// stated twice, the height stated differently.
func eiffelWorld(t *testing.T) (*world, *storage.KnowledgeObject) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower", "fr": "Tour Eiffel"})
	a := w.object("oa", nil, claimSpec{enDone, "en", "1889", []string{eiffel}}, claimSpec{enTall, "en", "2020", []string{eiffel}})
	w.object("ob", nil, claimSpec{frDone, "fr", "1889", []string{eiffel}}, claimSpec{frTall, "fr", "2019", []string{eiffel}})
	w.link("duplicates", claimID("oa", 0), claimID("ob", 0))
	w.link("contradicts", claimID("oa", 1), claimID("ob", 1))
	return w, a
}

func (w *world) deps() consolidate.Deps {
	return consolidate.Deps{Objects: w.drv.Objects(), Entities: w.drv.Entities(), Edges: w.drv.Edges(), Entitled: true}
}

func TestLinkQuery_AnyLanguage(t *testing.T) {
	w, _ := eiffelWorld(t)
	for _, q := range []string{"How tall is the Eiffel Tower?", "Quelle est la hauteur de la tour Eiffel ?", "tour eiffel"} {
		got, err := consolidate.LinkQuery(w.ctx, w.drv.Entities(), q, 5)
		require.NoError(t, err, q)
		require.Len(t, got, 1, q)
		assert.Equal(t, eiffel, got[0].Slug, q)
		var langs []string
		for _, l := range got[0].Labels {
			langs = append(langs, l.Lang)
		}
		sort.Strings(langs)
		assert.Equal(t, []string{"en", "fr"}, langs, "every language's label comes with the entity: %s", q)
	}
	none, err := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "what is the weather", 5)
	require.NoError(t, err)
	assert.Empty(t, none)
}

func TestLinkQuery_LongestNameWinsAndMaxHolds(t *testing.T) {
	w := newWorld(t)
	w.entity("place/notre-dame", "place", map[string]string{"en": "Notre Dame", "fr": "Notre-Dame"})
	w.entity("place/dame", "place", map[string]string{"en": "Dame"})
	w.entity("place/paris", "place", map[string]string{"en": "Paris", "fr": "Paris"})
	got, err := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "history of Notre Dame in Paris", 5)
	require.NoError(t, err)
	var slugs []string
	for _, g := range got {
		slugs = append(slugs, g.Slug)
	}
	assert.ElementsMatch(t, []string{"place/notre-dame", "place/paris"}, slugs, "Dame inside Notre Dame is not a second name")
	capped, err := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "history of Notre Dame in Paris", 1)
	require.NoError(t, err)
	assert.Len(t, capped, 1)
}

func TestBuild_ConsolidatesAcrossLanguages(t *testing.T) {
	w, a := eiffelWorld(t)
	linked, err := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "When was the Eiffel Tower completed?", 5)
	require.NoError(t, err)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{
		Query: "When was the Eiffel Tower completed?", Language: "en", Linked: linked,
		Seed: []consolidate.SeedObject{{Object: a, Score: 1}},
	})
	require.NoError(t, err)

	// The completion fact is stated twice, in two languages: one
	// statement, two evidence entries, each quoting its own language.
	var done *consolidate.Statement
	for i := range set.Statements {
		if set.Statements[i].Text == enDone || set.Statements[i].Text == frDone {
			done = &set.Statements[i]
		}
	}
	require.NotNil(t, done, "%+v", set.Statements)
	require.Len(t, done.Evidence, 2)
	byLang := map[string]string{}
	for _, e := range done.Evidence {
		byLang[e.Lang] = e.Quote
	}
	assert.Equal(t, enDone, byLang["en"])
	assert.Equal(t, frDone, byLang["fr"])
	assert.Equal(t, enDone, done.Text, "the representative is the source in the output language")

	// The height conflict is one thread of two statements.
	require.Len(t, set.Threads, 1)
	th := set.Threads[0]
	assert.Equal(t, consolidate.ThreadConflict, th.Kind)
	assert.Len(t, th.Statements, 2)
	assert.Len(t, set.Statements, 3)

	assert.Equal(t, consolidate.CoverageClaims, set.Coverage.Basis)
	assert.Equal(t, consolidate.LinkCoveragePartial, set.Coverage.LinkCoverage, "links exist, the linker has not marked the objects")
	assert.Equal(t, map[string]int{"en": 2, "fr": 2}, set.Coverage.Languages)
	assert.False(t, set.Coverage.Truncated)
	require.NotEmpty(t, set.Entities)
	assert.Equal(t, "Eiffel Tower", set.Entities[0].Label, "entity labels follow the output language")
	assert.True(t, set.Entities[0].Linked)
}

func TestBuild_OutputLanguageSelectsLabelAndRepresentative(t *testing.T) {
	w, a := eiffelWorld(t)
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "tour eiffel", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{
		Query: "tour eiffel", Language: "fr", Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}},
	})
	require.NoError(t, err)
	assert.Equal(t, "Tour Eiffel", set.Entities[0].Label)
	var texts []string
	for _, s := range set.Statements {
		texts = append(texts, s.Text)
	}
	assert.Contains(t, texts, frDone)
	assert.NotContains(t, texts, enDone)
}

func TestBuild_NoLinksReportsNone(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	a := w.object("oa", nil, claimSpec{enDone, "en", "1889", []string{eiffel}})
	w.object("ob", nil, claimSpec{frDone, "fr", "1889", []string{eiffel}})
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}}})
	require.NoError(t, err)
	assert.Equal(t, consolidate.LinkCoverageNone, set.Coverage.LinkCoverage)
	assert.Len(t, set.Statements, 2, "without links the two sources stay two statements")
}

func TestBuild_LinksMarkedOnEveryObjectIsFull(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	marked := map[string]any{consolidate.MetaClaimsLinked: true}
	a := w.object("oa", marked, claimSpec{enDone, "en", "1889", []string{eiffel}})
	w.object("ob", marked, claimSpec{frDone, "fr", "1889", []string{eiffel}})
	w.link("duplicates", claimID("oa", 0), claimID("ob", 0))
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}}})
	require.NoError(t, err)
	assert.Equal(t, consolidate.LinkCoverageFull, set.Coverage.LinkCoverage)
}

func TestBuild_NoEntitiesCapabilityIsObjectsOnly(t *testing.T) {
	w, a := eiffelWorld(t)
	d := w.deps()
	d.Entitled = false
	set, err := consolidate.Build(w.ctx, d, consolidate.Input{
		Query: "Eiffel Tower completed", Language: "en", Seed: []consolidate.SeedObject{{Object: a, Score: 1}},
	})
	require.NoError(t, err)
	assert.Empty(t, set.Entities, "no entity is read")
	assert.Equal(t, consolidate.CoverageObjectsOnly, set.Coverage.Basis)
	require.NotEmpty(t, set.Statements)
	for _, s := range set.Statements {
		assert.Equal(t, consolidate.CoverageObjectsOnly, s.Basis)
		assert.Empty(t, s.Entities)
		assert.Equal(t, "oa", s.Evidence[0].ObjectID, "only the seed object speaks")
	}
}

func TestBuild_ObjectsWithoutClaimsSupplyPassages(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	a := w.object("oa", nil, claimSpec{enDone, "en", "1889", []string{eiffel}})
	old := w.plain("old", "Intro line.\nThe Eiffel Tower hosts a restaurant on the second level. Unrelated closing words.", eiffel)
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower restaurant", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{
		Query: "Eiffel Tower restaurant", Language: "en", Linked: linked,
		Seed: []consolidate.SeedObject{{Object: a, Score: 1}, {Object: old, Score: 0.5}},
	})
	require.NoError(t, err)
	assert.Equal(t, consolidate.CoverageMixed, set.Coverage.Basis)
	assert.Equal(t, 1, set.Coverage.ObjectsOnly)
	var passage *consolidate.Statement
	for i := range set.Statements {
		if set.Statements[i].Basis == consolidate.CoverageObjectsOnly {
			passage = &set.Statements[i]
		}
	}
	require.NotNil(t, passage)
	ev := passage.Evidence[0]
	assert.Equal(t, "old", ev.ObjectID)
	assert.Empty(t, ev.ClaimID)
	text, ok := storage.QuoteAt("Intro line.\nThe Eiffel Tower hosts a restaurant on the second level. Unrelated closing words.", ev.QuoteStart, ev.QuoteEnd)
	require.True(t, ok)
	assert.Equal(t, text, ev.Quote, "a passage is the text at its offsets")
	assert.Contains(t, ev.Quote, "restaurant")
}

func TestBuild_HubEntityIsNotExpanded(t *testing.T) {
	w := newWorld(t)
	w.entity("place/france", "place", map[string]string{"en": "France"})
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	seed := w.object("o0", nil, claimSpec{"France built the Eiffel Tower.", "en", "", []string{"place/france", eiffel}})
	for i := 1; i < 12; i++ {
		w.object("o"+string(rune('a'+i)), nil, claimSpec{"France is a country number " + string(rune('a'+i)) + ".", "en", "", []string{"place/france"}})
	}
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "France Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{
		Query: "France Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: seed, Score: 1}},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"place/france"}, set.Coverage.HubSkipped)
	for _, s := range set.Statements {
		assert.NotContains(t, s.Text, "is a country", "a hub's other claims are not pulled in")
	}
}

func TestBuild_CandidateCapReportedAndConflictPartnerKept(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	w.fill(40)
	var seed *storage.KnowledgeObject
	for i := 0; i < 6; i++ {
		id := "o" + string(rune('a'+i))
		o := w.object(id, nil, claimSpec{"Eiffel fact number " + string(rune('a'+i)) + " about the tower.", "en", "", []string{eiffel}})
		if i == 0 {
			seed = o
		}
	}
	w.object("zz", nil, claimSpec{"Eiffel claims the opposite of fact a.", "en", "", nil})
	w.link("contradicts", claimID("oa", 0), claimID("zz", 0))
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{
		Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: seed, Score: 1}},
		Limits: consolidate.Limits{Candidates: 3},
	})
	require.NoError(t, err)
	assert.True(t, set.Coverage.Truncated)
	assert.Contains(t, set.Coverage.TruncatedBy, consolidate.TruncCandidates)
	require.Len(t, set.Threads, 1, "the conflict partner joins over the cap")
	assert.Len(t, set.Threads[0].Statements, 2)
}

func TestBuild_StatementBoundPagesAndThreadStaysWhole(t *testing.T) {
	w, a := eiffelWorld(t)
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	in := consolidate.Input{
		Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}},
		Limits: consolidate.Limits{Statements: 1},
	}
	seen := map[string]int{}
	pages := 0
	for {
		set, err := consolidate.Build(w.ctx, w.deps(), in)
		require.NoError(t, err)
		pages++
		require.LessOrEqual(t, pages, 5)
		inThread := 0
		for _, s := range set.Statements {
			seen[s.ID]++
			if s.Thread != "" {
				inThread++
			}
		}
		if inThread > 0 {
			require.Len(t, set.Threads, 1)
			assert.Equal(t, len(set.Threads[0].Statements), inThread, "a thread is on one page, whole, whatever the bound")
			assert.Positive(t, set.Coverage.ThreadOverflow+boolInt(len(set.Statements) <= 1))
		}
		assert.True(t, set.Coverage.Truncated == (set.Next != ""))
		if set.Next == "" {
			break
		}
		in.Cursor = set.Next
	}
	assert.Len(t, seen, 3, "every statement is on exactly one page")
	for id, n := range seen {
		assert.Equal(t, 1, n, id)
	}
	_, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "x", Cursor: "garbage"})
	assert.ErrorIs(t, err, consolidate.ErrInvalidCursor)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func TestBuild_PerObjectBound(t *testing.T) {
	w := newWorld(t)
	w.fill(10)
	var cs []claimSpec
	for i := 0; i < 7; i++ {
		// The query names no entity: the object is on topic only through
		// the words it shares, so the per-object bound applies.
		cs = append(cs, claimSpec{"Remarkable statement " + string(rune('a'+i)) + " is here.", "en", "", nil})
	}
	a := w.object("oa", nil, cs...)
	in := consolidate.Input{Query: "remarkable statement", Language: "en", Seed: []consolidate.SeedObject{{Object: a, Score: 1}}}
	set, err := consolidate.Build(w.ctx, w.deps(), in)
	require.NoError(t, err)
	assert.Len(t, set.Statements, 5, "five per object on a page")
	assert.NotEmpty(t, set.Next)
	assert.Contains(t, set.Coverage.TruncatedBy, consolidate.TruncPerObject)
	in.Cursor = set.Next
	next, err := consolidate.Build(w.ctx, w.deps(), in)
	require.NoError(t, err)
	assert.Len(t, next.Statements, 2)
	assert.Empty(t, next.Next)
}

// An object the query is about (it mentions the entity the query names)
// is not cut to the per-object bound: the request is about it.
func TestBuild_OnTopicObjectIsNotCutByPerObjectBound(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	w.fill(10)
	var cs []claimSpec
	for i := 0; i < 7; i++ {
		cs = append(cs, claimSpec{"Eiffel Tower statement " + string(rune('a'+i)) + " is here.", "en", "", []string{eiffel}})
	}
	a := w.object("oa", nil, cs...)
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}}})
	require.NoError(t, err)
	assert.Len(t, set.Statements, 7)
	assert.Empty(t, set.Next)
}

func TestBuild_EvidenceBoundCountsTheRest(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	w.fill(40)
	var seed *storage.KnowledgeObject
	for i := 0; i < 5; i++ {
		o := w.object("o"+string(rune('a'+i)), nil, claimSpec{enDone, "en", "1889", []string{eiffel}})
		if i == 0 {
			seed = o
		}
	}
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: seed, Score: 1}}})
	require.NoError(t, err)
	require.Len(t, set.Statements, 1, "the same quote in five objects is one statement")
	assert.Len(t, set.Statements[0].Evidence, 3)
	assert.Equal(t, 2, set.Statements[0].MoreEvidence)
	assert.Contains(t, set.Coverage.TruncatedBy, consolidate.TruncEvidence)
}

func TestBuild_UpdateThreadHeadFirst(t *testing.T) {
	w := newWorld(t)
	w.entity("proj/bridge", "proj", map[string]string{"en": "Footbridge"})
	a := w.object("oa", nil, claimSpec{"The footbridge opens in June 2023.", "en", "2022", []string{"proj/bridge"}})
	w.object("ob", nil, claimSpec{"La passerelle ouvrira en septembre 2023.", "fr", "2023", []string{"proj/bridge"}})
	w.link("supersedes", claimID("ob", 0), claimID("oa", 0))
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "footbridge", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "footbridge", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}}})
	require.NoError(t, err)
	require.Len(t, set.Threads, 1)
	th := set.Threads[0]
	assert.Equal(t, consolidate.ThreadUpdate, th.Kind)
	require.Len(t, set.Statements, 2)
	byID := map[string]consolidate.Statement{}
	for _, s := range set.Statements {
		byID[s.ID] = s
	}
	head := byID[th.Statements[0]]
	assert.Equal(t, consolidate.RoleCurrent, head.Role)
	assert.Equal(t, "2023", head.AsOf)
	assert.Equal(t, consolidate.RoleSuperseded, byID[th.Statements[1]].Role)
	assert.Equal(t, []string{"2023", "2022"}, th.Dates)
}

// A restricted viewer gets no claim of an object carrying content
// classes, nor a claim on a classed node; the owner gets both.
func TestBuild_RestrictedViewerSkipsClassedObjectsAndClaims(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	w.fill(40)
	seed := w.object("oa", nil, claimSpec{enDone, "en", "1889", []string{eiffel}})
	classedObj := w.object("ob", nil, claimSpec{"The Eiffel Tower hides a CLASSED-OBJECT secret.", "en", "", []string{eiffel}})
	classedObj.Classes = []string{"personal"}
	require.NoError(t, w.drv.Objects().Update(w.ctx, classedObj))
	node := w.object("oc", nil, claimSpec{"The Eiffel Tower hides a CLASSED-NODE secret.", "en", "", []string{eiffel}})
	storage.SetNodeClasses(&node.Graph.Nodes[0], []string{"personal"})
	require.NoError(t, w.drv.Objects().Update(w.ctx, node))
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	run := func(restricted bool) string {
		d := w.deps()
		d.Restricted = restricted
		set, err := consolidate.Build(w.ctx, d, consolidate.Input{Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: seed, Score: 1}}})
		require.NoError(t, err)
		return consolidate.Render(set)
	}
	owner := run(false)
	assert.Contains(t, owner, "CLASSED-OBJECT")
	assert.Contains(t, owner, "CLASSED-NODE")
	restricted := run(true)
	assert.NotContains(t, restricted, "CLASSED-OBJECT")
	assert.NotContains(t, restricted, "CLASSED-NODE")
	assert.Contains(t, restricted, enDone)
}

// Entity pages are derived objects: they do not count toward the corpus
// that decides what a hub is, and they never speak.
func TestBuild_EntityPagesDoNotDiluteHubs(t *testing.T) {
	w := newWorld(t)
	w.entity("place/france", "place", map[string]string{"en": "France"})
	seed := w.object("o0", nil, claimSpec{"France is a country.", "en", "", []string{"place/france"}})
	for i := 1; i < 8; i++ {
		w.object("o"+string(rune('a'+i)), nil, claimSpec{"France fact number " + string(rune('a'+i)) + ".", "en", "", []string{"place/france"}})
	}
	for i := 0; i < 200; i++ {
		p := w.plain(fmt.Sprintf("page%03d", i), "France entity page.", "place/france")
		p.Type = consolidate.EntityPageType
		require.NoError(t, w.drv.Objects().Update(w.ctx, p))
	}
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "France", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "France", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: seed, Score: 1}}})
	require.NoError(t, err)
	assert.Equal(t, []string{"place/france"}, set.Coverage.HubSkipped, "8 of 8 documents mention it: a hub, whatever the pages")
	for _, s := range set.Statements {
		assert.NotContains(t, s.Evidence[0].ObjectID, "page")
	}
}

// A judged marker edge (an "unrelated" verdict record) is not a link.
func TestBuild_JudgedMarkerIsNotALink(t *testing.T) {
	w, a := eiffelWorld(t)
	w.link("judged", claimID("oa", 0), claimID("ob", 1))
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}}})
	require.NoError(t, err)
	assert.Len(t, set.Threads, 1, "only the contradiction forms a thread")
	assert.Len(t, set.Statements, 3)
}

// Only a verdict marker, no link: the linker ran and found nothing, so
// coverage is partial, not none.
func TestBuild_JudgedMarkerAloneIsPartialCoverage(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	a := w.object("oa", nil, claimSpec{enDone, "en", "1889", []string{eiffel}})
	w.object("ob", nil, claimSpec{frTall, "fr", "1889", []string{eiffel}})
	w.link("judged", claimID("oa", 0), claimID("ob", 0))
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: a, Score: 1}}})
	require.NoError(t, err)
	assert.Equal(t, consolidate.LinkCoveragePartial, set.Coverage.LinkCoverage)
	assert.Len(t, set.Statements, 2)
}

// A claim that quotes a clause of a sentence does not stand for the
// sentence: its other figures are still said by a passage.
func TestBuild_PartialClaimDoesNotHideTheSentence(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	w.fill(10)
	full := "The Eiffel Tower began in 1887 under Gustave Eiffel and was completed in 1889 after two years."
	o := w.plain("oa", full+"\nIt stands in Paris.", eiffel)
	// A claim on the first clause only.
	clause := "The Eiffel Tower began in 1887 under Gustave Eiffel"
	o.Graph = &storage.ObjectGraph{Stamped: true, Nodes: []storage.GraphNode{{
		ID: storage.NewNodeID("oa", storage.NodeTypeClaim, 0), NodeType: storage.NodeTypeClaim, Label: clause, Content: clause,
		Metadata: map[string]any{storage.ClaimMetaQuoteStart: 0, storage.ClaimMetaQuoteEnd: len([]rune(clause)), storage.ClaimMetaLang: "en", storage.ClaimMetaStableKey: "k"},
	}}}
	require.NoError(t, w.drv.Objects().Update(w.ctx, o))
	o, err := w.drv.Objects().Get(w.ctx, "oa")
	require.NoError(t, err)
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "Eiffel Tower", Language: "en", Linked: linked, Seed: []consolidate.SeedObject{{Object: o, Score: 1}}})
	require.NoError(t, err)
	var quotes []string
	for _, s := range set.Statements {
		quotes = append(quotes, s.Evidence[0].Quote)
	}
	assert.Contains(t, quotes, full, "the whole sentence is quoted, with both dates")
}

// A two-line note that names an entity once is about it; a long text that
// names it once is not.
func TestBuild_ShortNoteNamingTheEntityIsOnTopic(t *testing.T) {
	w := newWorld(t)
	w.entity(eiffel, "place", map[string]string{"en": "Eiffel Tower"})
	w.fill(10)
	short := w.plain("note", "Site memo. Eiffel Tower repainting finished on 3 May 2021 at last.")
	long := w.plain("essay", "Paris holds many landmarks. "+strings.Repeat("The city has museums, bridges and gardens along the river. ", 40)+"Once, the Eiffel Tower was repainted in 1999 for the millennium.")
	linked, _ := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Eiffel Tower repainting", 5)
	set, err := consolidate.Build(w.ctx, w.deps(), consolidate.Input{Query: "Eiffel Tower repainting", Language: "en", Linked: linked,
		Seed: []consolidate.SeedObject{{Object: short, Score: 1}, {Object: long, Score: 0.9}}})
	require.NoError(t, err)
	byObject := map[string]int{}
	for _, s := range set.Statements {
		byObject[s.Evidence[0].ObjectID]++
	}
	assert.Positive(t, byObject["note"])
	assert.Positive(t, byObject["essay"], "the sentence that holds the query's words still enters")
}
