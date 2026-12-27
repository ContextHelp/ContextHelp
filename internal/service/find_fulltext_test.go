package service_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	uri "hop.top/cite/scheme"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// Partial matches join the fused ranking only when no vector leg answers.
func TestFindHybridPartialMatches(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	now := time.Now().Truncate(time.Second)
	// "vec" is the only object with a vector, "partial" shares one word of
	// the question and has none.
	for id, text := range map[string]string{
		"vec":     "Tenants may keep two cats.",
		"partial": "Lunch is at noon on Friday.",
	} {
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: text, TextContent: text, CreatedAt: now, UpdatedAt: now,
		}))
	}
	find := func(t *testing.T, semantic bool) []string {
		t.Helper()
		fx := servicetest.NewHybridFixture(t, drv, semantic)
		if semantic {
			require.NoError(t, drv.Embeddings().Put(ctx, "vec", []storage.ObjectVector{{ModelID: servicetest.ModelID, Vector: servicetest.QueryVector}}))
		}
		res, err := fx.Svc.Find(ctx, service.FindRequest{Query: "Is there a furry friend allowed for lunch?"}, fx.Sem)
		require.NoError(t, err)
		ids := []string{}
		for _, o := range res.Objects {
			ids = append(ids, o.ID)
		}
		return ids
	}
	t.Run("no vector leg", func(t *testing.T) {
		assert.Equal(t, []string{"partial"}, find(t, false))
	})
	t.Run("vector leg answers", func(t *testing.T) {
		assert.Equal(t, []string{"vec"}, find(t, true))
	})
}

// Full-text find ranks the objects holding every word first, then those
// holding every content word, then those holding any of them.
func TestFindFullTextQuestions(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	now := time.Now().Truncate(time.Second)
	for id, text := range map[string]string{
		"deposit":  "The deposit is refunded within 30 days.",
		"rent":     "Monthly rent is 1850, due on the first.",
		"both":     "Monthly rent is 1850. The deposit comes back after a month.",
		"sku":      "Part QX-7731-A, pallet wrap.",
		"delai":    "Le délai de paiement est de trente jours.",
		"verbatim": "When is the deposit refunded? Ask the office when it is.",
		"noise":    "Lunch order for the planning meeting.",
	} {
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: text, TextContent: text, CreatedAt: now, UpdatedAt: now,
		}))
	}
	svc := servicetest.NewHybridFixture(t, drv, false).Svc
	find := func(t *testing.T, q string) []string {
		t.Helper()
		res, err := svc.Find(ctx, service.FindRequest{Query: q, Mode: service.FindModeFTS}, servicetest.NewHybridFixture(t, drv, false).Sem)
		require.NoError(t, err)
		ids := []string{}
		for _, o := range res.Objects {
			ids = append(ids, o.ID)
		}
		return ids
	}

	t.Run("a question finds documents", func(t *testing.T) {
		got := find(t, "How much is the monthly rent for this place?")
		require.GreaterOrEqual(t, len(got), 2)
		assert.ElementsMatch(t, []string{"rent", "both"}, got[:2], "the objects about the rent come first")
	})
	t.Run("all words, then all content words, then any", func(t *testing.T) {
		got := find(t, "When is the deposit refunded?")
		require.GreaterOrEqual(t, len(got), 3)
		assert.Equal(t, []string{"verbatim", "deposit", "both"}, got[:3])
	})
	t.Run("French", func(t *testing.T) {
		assert.Equal(t, []string{"delai"}, find(t, "Quel est le délai pour le paiement ?"))
	})
	t.Run("an identifier is not split into alternatives", func(t *testing.T) {
		assert.Empty(t, find(t, "QX-7731-C"))
		assert.Equal(t, []string{"sku"}, find(t, "QX-7731-C or wrap"))
	})
	t.Run("a quoted query requires every word", func(t *testing.T) {
		assert.Empty(t, find(t, `"deposit lunch"`))
		assert.Empty(t, find(t, `« loyer lunch »`))
	})
	t.Run("keywords no object holds together", func(t *testing.T) {
		assert.ElementsMatch(t, []string{"sku", "noise"}, find(t, "pallet lunch"))
	})
}

// No word the user typed is lost from the search, whatever the query's
// words look like in another language.
func TestFindFullTextKeepsTypedWords(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	seedTexts(t, drv, map[string]string{
		"ai":     "Our AI rules for staff.",
		"leave":  "Leave policy for employees.",
		"travel": "Travel policy for employees.",
		"mit":    "The MIT terms.",
		"apache": "Apache license terms and conditions, license text.",
		"it":     "Hand the laptop back to it.",
		"budget": "Budget for next year.",
	})
	fx := servicetest.NewHybridFixture(t, drv, false)
	find := func(t *testing.T, q string) []string {
		t.Helper()
		return findIDs(t, fx, service.FindRequest{Query: q, Mode: service.FindModeFTS})
	}
	for _, q := range []string{"AI policy", "ai policy"} {
		assert.Contains(t, find(t, q), "ai", q)
	}
	got := find(t, "MIT license terms")
	assert.Less(t, slices.Index(got, "mit"), slices.Index(got, "apache"))
}

// Partial matches never push the full-text leg past its limit, and the full
// match stays on top.
func TestFindFullTextLimit(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	seedTexts(t, drv, map[string]string{
		// Holds every word, and ranks below the short partial matches.
		"full": "Pallet wrap stock is counted by the shift lead at the end of every week and written in the log.",
		"p1":   "Pallet pallet.",
		"p2":   "Wrap wrap.",
		"p3":   "Stock stock.",
	})
	// Hybrid without a vector leg: the leg's pool is its limit, and the
	// candidate count shows how far it was filled.
	pool := 2
	fx := servicetest.NewHybridFixture(t, drv, false)
	res, err := fx.Svc.Find(ctx, service.FindRequest{
		Query: "pallet wrap stock", Search: service.FindSearch{FTSPool: &pool},
	}, fx.Sem)
	require.NoError(t, err)
	assert.Equal(t, 2, res.Diagnostics.CandidateCount)
	require.Len(t, res.Objects, 2)
	assert.Equal(t, "full", res.Objects[0].ID)
}

// Beside a vector leg, full text still finds an object holding every
// content word of a question.
func TestFindHybridContentWords(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	seedTexts(t, drv, map[string]string{
		"vec":  "Tenants may keep two cats.",
		"text": "Monthly rent: 1850.",
	})
	fx := servicetest.NewHybridFixture(t, drv, true)
	require.NoError(t, drv.Embeddings().Put(ctx, "vec", []storage.ObjectVector{{ModelID: servicetest.ModelID, Vector: servicetest.QueryVector}}))
	got := findIDs(t, fx, service.FindRequest{Query: "What is the monthly rent?"})
	assert.ElementsMatch(t, []string{"vec", "text"}, got)
}

// ftsCalls records the full-text reads of a driver.
type ftsCalls struct {
	storage.StorageDriver
	mu    sync.Mutex
	calls []string
}

func (d *ftsCalls) Objects() storage.ObjectStore {
	return ftsCallsObjects{ObjectStore: d.StorageDriver.Objects(), d: d}
}

type ftsCallsObjects struct {
	storage.ObjectStore
	d *ftsCalls
}

func (o ftsCallsObjects) FTSSearch(ctx context.Context, q string, f storage.ObjectFilter) ([]*storage.KnowledgeObject, error) {
	o.d.mu.Lock()
	o.d.calls = append(o.d.calls, fmt.Sprintf("%q match=%d", q, f.FTSMatch))
	o.d.mu.Unlock()
	return o.ObjectStore.FTSSearch(ctx, q, f)
}

// A hybrid search whose vector leg cannot run reads full text once per
// reading of the query.
func TestFindHybridReadsFullTextOnce(t *testing.T) {
	base := storageutil.NewTestDriver(t)
	drv := &ftsCalls{StorageDriver: base}
	seedTexts(t, base, map[string]string{"rent": "Monthly rent is due."})
	fx := servicetest.NewHybridFixture(t, base, false)
	fx.Svc = service.New(drv, jobs.NewQueue(base.Jobs()), pipeline.DefaultRegistry(),
		search.NewEngine(base), "", nil, config.Config{Search: config.DefaultSearchConfig()})
	findIDs(t, fx, service.FindRequest{Query: "What is the monthly rent?"})
	assert.Equal(t, []string{
		`"What is the monthly rent?" match=0`,
		`"monthly rent?" match=1`,
		`"monthly rent?" match=3`,
	}, drv.calls)
}

func seedTexts(t *testing.T, drv storage.StorageDriver, texts map[string]string) {
	t.Helper()
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	now := time.Now().Truncate(time.Second)
	for id, text := range texts {
		require.NoError(t, drv.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "text", RawContent: text, TextContent: text, CreatedAt: now, UpdatedAt: now,
		}))
	}
}

func findIDs(t *testing.T, fx *servicetest.HybridFixture, req service.FindRequest) []string {
	t.Helper()
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	res, err := fx.Svc.Find(ctx, req, fx.Sem)
	require.NoError(t, err)
	ids := []string{}
	for _, o := range res.Objects {
		ids = append(ids, o.ID)
	}
	return ids
}

// An object is never returned for sharing only grammar words with the query,
// and a code matches no other code.
func TestFindFullTextGrammarWordsAloneMatchNothing(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	seedTexts(t, drv, map[string]string{
		"menu":   "This is the lunch menu of the day.",
		"plan":   "What is the plan for where we go?",
		"part-a": "Where is part QX-7731-A? It is in the bay.",
		"spread": "Where the QX line is: section C holds 7731 units.",
		"lyon":   "Entrepôt de Lyon.",
		"loose":  "Section C of the QX line holds 7731 units.",
		"it":     "It is what it is.",
	})
	fx := servicetest.NewHybridFixture(t, drv, false)
	for _, mode := range []string{service.FindModeFTS, service.FindModeHybrid} {
		for _, q := range []string{
			"where is the QX-7731-Z",
			"what is the torque of the zzz999 flange",
			"zzz999 de Dupont",
		} {
			assert.Empty(t, findIDs(t, fx, service.FindRequest{Query: q, Mode: mode}), "%s %q", mode, q)
		}
		assert.NotContains(t, findIDs(t, fx, service.FindRequest{Query: "where is the QX-7731-C", Mode: mode}), "loose", mode)
		// The parts of a code are not matched apart from each other.
		assert.Empty(t, findIDs(t, fx, service.FindRequest{Query: "find the QX-7731-C", Mode: mode}), mode)
	}
	// A query of grammar words only needs them all.
	assert.Equal(t, []string{"it"}, findIDs(t, fx, service.FindRequest{Query: "what is it", Mode: service.FindModeFTS}))
}

// A partial match neither displaces nor outranks a fuller one, whatever the
// tags, the limit or the reranker's boosts say.
func TestFindFullTextFullerMatchFirst(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	now := time.Now().Truncate(time.Second)
	for _, o := range []struct {
		id, text string
		tags     []string
		mentions int
	}{
		{"full", "Torque of the Halvorsen gasket: what is it? 42 Nm.", []string{"a"}, 0},
		{"p1", "Halvorsen catalog.", []string{"a", "b"}, 3},
		{"p2", "Gasket catalog.", []string{"a", "b"}, 3},
		{"p3", "Torque wrench catalog.", []string{"a", "b"}, 3},
	} {
		ko := &storage.KnowledgeObject{ID: o.id, Type: "text", RawContent: o.text, TextContent: o.text, CreatedAt: now, UpdatedAt: now}
		for _, tg := range o.tags {
			ko.Tags = append(ko.Tags, storage.Tag{Label: tg})
		}
		for i := range o.mentions {
			ko.Mentions = append(ko.Mentions, uri.URI{Scheme: "ctxt", Namespace: "org", ID: fmt.Sprint("m", i)})
		}
		require.NoError(t, drv.Objects().Create(ctx, ko))
	}
	fx := servicetest.NewHybridFixture(t, drv, false)
	for _, mode := range []string{service.FindModeFTS, service.FindModeHybrid, service.FindModeVector} {
		for _, explain := range []bool{false, true} {
			got := findIDs(t, fx, service.FindRequest{
				Query: "what is the torque of the Halvorsen gasket", Mode: mode, Limit: 3, Explain: explain,
				Filter: service.FindFilter{Tagged: "a,b"},
			})
			require.Len(t, got, 3, "%s explain=%v", mode, explain)
			assert.Equal(t, "full", got[0], "%s explain=%v tagged", mode, explain)
		}
		got := findIDs(t, fx, service.FindRequest{Query: "what is the torque of the Halvorsen gasket", Mode: mode})
		require.NotEmpty(t, got)
		assert.Equal(t, "full", got[0], "%s untagged", mode)
	}
}

// Short queries in other languages set their grammar words aside.
func TestFindFullTextShortNonEnglish(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	seedTexts(t, drv, map[string]string{
		"facture":  "Facture 42, Dupont SA.",
		"bail":     "Contrat signé : bail commercial.",
		"location": "Prix mensuel, location du local.",
		"wohnung":  "Kündigung zum Monatsende, Wohnung 3.",
		"delai":    "Délai : trois jours. Entrepôt nord.",
		"lyon":     "Entrepôt de Lyon.",
		"noise":    "Le menu de la semaine et des jours. Die Karte.",
	})
	fx := servicetest.NewHybridFixture(t, drv, false)
	for q, want := range map[string]string{
		"facture de Dupont":     "facture",
		"contrat de bail":       "bail",
		"prix de la location":   "location",
		"Kündigung der Wohnung": "wohnung",
		"die Kündigung":         "wohnung",
		"délai d'entrepôt":      "delai",
		"prix pour la location": "location",
	} {
		got := findIDs(t, fx, service.FindRequest{Query: q, Mode: service.FindModeFTS})
		require.NotEmpty(t, got, q)
		assert.Equal(t, want, got[0], q)
		assert.NotContains(t, got, "noise", q)
	}
	// An elided article goes, and the word after it stays.
	assert.Contains(t, findIDs(t, fx, service.FindRequest{Query: "horaires d'entrepôt", Mode: service.FindModeFTS}), "lyon")
}

// A lower-case word read as grammar still ranks the object holding both words
// first.
func TestFindFullTextAmbiguousLowerCaseWords(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	seedTexts(t, drv, map[string]string{
		"it":     "IT policy: it applies to every laptop.",
		"who":    "WHO guidelines, for who handles food.",
		"may":    "The May report may be late.",
		"policy": "Leave policy. Policy policy.",
		"guide":  "Guidelines, guidelines.",
		"report": "Report report.",
	})
	fx := servicetest.NewHybridFixture(t, drv, false)
	for q, want := range map[string]string{"it policy": "it", "who guidelines": "who", "may report": "may"} {
		got := findIDs(t, fx, service.FindRequest{Query: q, Mode: service.FindModeFTS})
		require.NotEmpty(t, got, q)
		assert.Equal(t, want, got[0], q)
	}
}

// English conjunctions and pronouns are grammar words.
func TestFindFullTextPronounsAloneMatchNothing(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	seedTexts(t, drv, map[string]string{
		"tea":     "Tea or coffee.",
		"canteen": "Our canteen is where he and she keep his and her cups.",
	})
	fx := servicetest.NewHybridFixture(t, drv, false)
	for _, q := range []string{"rent or zzz999", "where is our zzz999 report", "he zzz999 she", "his zzz999 her"} {
		assert.Empty(t, findIDs(t, fx, service.FindRequest{Query: q, Mode: service.FindModeFTS}), q)
	}
}

// min_score never drops a full match and keeps a partial one.
func TestFindMinScoreKeepsNoPartialOverACutFullMatch(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	ctx := sharing.WithViewer(t.Context(), sharing.Unrestricted)
	now := time.Now().Truncate(time.Second)
	for _, o := range []struct {
		id, text string
		mentions int
	}{
		{"full", "Torque of the Halvorsen gasket: what is it? 42 Nm.", 0},
		{"partial", "Gasket catalog.", 3},
	} {
		ko := &storage.KnowledgeObject{ID: o.id, Type: "text", RawContent: o.text, TextContent: o.text, CreatedAt: now, UpdatedAt: now}
		for i := range o.mentions {
			ko.Mentions = append(ko.Mentions, uri.URI{Scheme: "ctxt", Namespace: "org", ID: fmt.Sprint("m", i)})
		}
		require.NoError(t, drv.Objects().Create(ctx, ko))
	}
	fx := servicetest.NewHybridFixture(t, drv, false)
	minScore := 0.05
	req := service.FindRequest{
		Query:  "what is the torque of the Halvorsen gasket",
		Search: service.FindSearch{MinScore: &minScore}, Trace: true,
	}
	res, err := fx.Svc.Find(ctx, req, fx.Sem)
	require.NoError(t, err)
	assert.Empty(t, res.Objects)
	assert.Equal(t, 2, res.Diagnostics.BelowThresholdCount)
	assert.Less(t, res.Diagnostics.TopBelowThresholdScore, minScore)
	require.NotNil(t, res.Trace)
	assert.Equal(t, 2, res.Trace.Counts.CutThreshold)
	assert.Zero(t, res.Trace.Counts.Returned)

	// With the full match above the threshold, the partial one stays.
	low := 0.001
	req.Search.MinScore, req.Trace = &low, false
	assert.Equal(t, []string{"full", "partial"}, findIDs(t, fx, req))
}
