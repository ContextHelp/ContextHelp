package storagetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// SearchCapabilities declares which search legs a driver claims to support.
// A false flag renders the corresponding assertions as loud skips — the
// parity gap stays visible in every test run instead of silently passing.
type SearchCapabilities struct {
	// FTS: full-text search (FTSSearch / FTSSearchNodeAware) implemented.
	FTS bool
	// Vectors: vector search (EmbeddingStore + VectorSearch) implemented.
	Vectors bool
}

// searchFixtureObject builds an object whose projected FTS body carries the
// given text (graph summary node — the canonical projection path).
func searchFixtureObject(id, typ, text string) *storage.KnowledgeObject {
	return &storage.KnowledgeObject{
		ID:        id,
		Type:      typ,
		Status:    "active",
		CreatedAt: fixtureTime(),
		UpdatedAt: fixtureTime(),
		Graph: &storage.ObjectGraph{
			Nodes: []storage.GraphNode{
				{
					ID:       storage.NewNodeID(id, storage.NodeTypeSummary, 0),
					NodeType: storage.NodeTypeSummary,
					Label:    "Summary",
					Content:  text,
					Order:    0,
				},
			},
		},
	}
}

// ftsRankCorpus is the golden FTS corpus: same query term at strictly
// decreasing frequency in documents of comparable length, so bm25 and
// ts_rank_cd agree on the order. Rank order — never score values — is the
// cross-driver contract; RRF upstream consumes ranks only.
var ftsRankCorpus = []struct {
	ID   string
	Text string
}{
	{"ftsr-heavy", "raft raft raft consensus consensus log"},
	{"ftsr-mid", "raft raft consensus election vote term"},
	{"ftsr-light", "raft consensus snapshot compaction wal"},
	{"ftsr-decoy", "paxos quorum ballot acceptor promise"},
}

var ftsRankOrder = []string{"ftsr-heavy", "ftsr-mid", "ftsr-light"}

// RunSearchConformance runs the cross-driver search assertions against an
// initialized driver on a FRESH database. Subtests run in declaration order
// and share the database; each seeds its own uniquely-prefixed rows. The
// vector subtests index under VectorFixtureModelID.
func RunSearchConformance(t *testing.T, drv storage.StorageDriver, caps SearchCapabilities) {
	t.Helper()
	ctx := context.Background()

	// Vector golden rank first: its assertion counts every object carrying
	// an embedding, so it must precede the filtered-recall corpus.
	t.Run("VectorRankOrder", func(t *testing.T) {
		if !caps.Vectors {
			t.Skip("PARITY GAP: driver declares Vectors=false — vector rank contract unverified")
		}
		RunVectorRankFixture(t, drv)
	})

	t.Run("FTSRankOrder", func(t *testing.T) {
		if !caps.FTS {
			t.Skip("PARITY GAP: driver declares FTS=false — FTS rank contract unverified")
		}
		searchFTSRankOrder(t, drv)
	})

	t.Run("FTSWords", func(t *testing.T) {
		if !caps.FTS {
			t.Skip("driver declares no FTS")
		}
		searchFTSWords(t, drv)
	})
	t.Run("FTSHostileInput", func(t *testing.T) {
		if !caps.FTS {
			t.Skip("PARITY GAP: driver declares FTS=false — sanitizer contract unverified")
		}
		searchFTSHostileInput(t, drv)
	})

	t.Run("FilteredKNNRecall", func(t *testing.T) {
		if !caps.Vectors {
			t.Skip("PARITY GAP: driver declares Vectors=false — filtered recall unverified")
		}
		searchFilteredKNNRecall(t, drv)
	})

	t.Run("FTSProfileScope", func(t *testing.T) {
		if !caps.FTS {
			t.Skip("PARITY GAP: driver declares FTS=false — FTS profile scoping unverified")
		}
		seedProfileScopeCorpus(t, drv, "ftsp", "note", nil)
		assertProfileScope(t, "FTSSearch", func(profileID string) ([]*storage.KnowledgeObject, error) {
			return drv.Objects().FTSSearch(ctx, profileScopeToken,
				storage.ObjectFilter{ProfileID: profileID, Limit: 10})
		}, "ftsp")

		// List is the reference the search legs mirror; it must persist
		// and filter the profile the same way on every driver.
		listed, _, err := drv.Objects().List(ctx, storage.ObjectFilter{ProfileID: "alpha"})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(listed) != 1 || listed[0].ID != "ftsp-alpha" || listed[0].ProfileID != "alpha" {
			t.Errorf("List profile alpha: got %v want [ftsp-alpha]", resultIDs(listed))
		}
	})

	t.Run("VectorProfileScope", func(t *testing.T) {
		if !caps.Vectors {
			t.Skip("PARITY GAP: driver declares Vectors=false — vector profile scoping unverified")
		}
		SeedVectorModel(t, drv)
		seedProfileScopeCorpus(t, drv, "vecp", "vecp-scope", []float32{0, 0, 0, 1})
		assertProfileScope(t, "VectorSearch", func(profileID string) ([]*storage.KnowledgeObject, error) {
			return drv.Objects().VectorSearch(ctx, fixtureQuery([]float32{0, 0, 0, 1}),
				storage.ObjectFilter{Type: "vecp-scope", ProfileID: profileID, Limit: 10})
		}, "vecp")
	})

	t.Run("ListBySQLStatusScope", func(t *testing.T) {
		seedStatusScopeCorpus(t, drv, "sqls", "sqls-scope", nil)
		assertStatusScope(t, "ListBySQL", func(status string) ([]*storage.KnowledgeObject, error) {
			// A predicate every dialect accepts, so the driver's own
			// status predicate is exercised alongside a caller one; the
			// type filter keeps the other corpora out.
			objs, _, err := drv.Objects().ListBySQL(ctx, "1 = 1", nil,
				storage.ObjectFilter{Type: "sqls-scope", Status: status, Limit: 10})
			return objs, err
		}, "sqls")

		// List is the reference the search paths mirror.
		listed, _, err := drv.Objects().List(ctx, storage.ObjectFilter{Type: "sqls-scope"})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(listed) != 1 || listed[0].ID != "sqls-active" {
			t.Errorf("List with no status: got %v want [sqls-active]", resultIDs(listed))
		}
	})

	t.Run("FTSStatusScope", func(t *testing.T) {
		if !caps.FTS {
			t.Skip("PARITY GAP: driver declares FTS=false — FTS status scoping unverified")
		}
		seedStatusScopeCorpus(t, drv, "ftss", "ftss-scope", nil)
		assertStatusScope(t, "FTSSearch", func(status string) ([]*storage.KnowledgeObject, error) {
			return drv.Objects().FTSSearch(ctx, statusScopeToken,
				storage.ObjectFilter{Type: "ftss-scope", Status: status, Limit: 10})
		}, "ftss")
	})

	t.Run("VectorStatusScope", func(t *testing.T) {
		if !caps.Vectors {
			t.Skip("PARITY GAP: driver declares Vectors=false — vector status scoping unverified")
		}
		SeedVectorModel(t, drv)
		seedStatusScopeCorpus(t, drv, "vecs", "vecs-scope", []float32{0, 1, 0, 0})
		assertStatusScope(t, "VectorSearch", func(status string) ([]*storage.KnowledgeObject, error) {
			return drv.Objects().VectorSearch(ctx, fixtureQuery([]float32{0, 1, 0, 0}),
				storage.ObjectFilter{Type: "vecs-scope", Status: status, Limit: 10})
		}, "vecs")
	})

	t.Run("UnindexedModel", func(t *testing.T) {
		if !caps.Vectors {
			t.Skip("PARITY GAP: driver declares Vectors=false — index-missing contract unverified")
		}
		SeedVectorModel(t, drv)
		_, err := drv.Objects().VectorSearch(ctx, storage.VectorQuery{
			ModelID: "fixture-unindexed", Vector: vectorRankQuery,
		}, storage.ObjectFilter{Limit: 10})
		if !errors.Is(err, storage.ErrEmbeddingIndexMissing) {
			t.Fatalf("VectorSearch on an unindexed model: err = %v, want ErrEmbeddingIndexMissing", err)
		}
	})
}

// searchFTSRankOrder checks FTSSearch ranks ftsRankCorpus best-first, each hit carrying a float64 fts_score.
func searchFTSRankOrder(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	for _, d := range ftsRankCorpus {
		if err := drv.Objects().Create(ctx, searchFixtureObject(d.ID, "note", d.Text)); err != nil {
			t.Fatalf("seed %s: %v", d.ID, err)
		}
	}
	results, err := drv.Objects().FTSSearch(ctx, "raft", storage.ObjectFilter{Limit: 10})
	if err != nil {
		t.Fatalf("FTSSearch: %v", err)
	}
	if len(results) != len(ftsRankOrder) {
		t.Fatalf("results: got %d (%v) want %d", len(results), resultIDs(results), len(ftsRankOrder))
	}
	for i, want := range ftsRankOrder {
		if results[i].ID != want {
			t.Errorf("rank %d: got %s want %s (best-first is the cross-driver contract)", i, results[i].ID, want)
		}
		if _, ok := results[i].Metadata["fts_score"].(float64); !ok {
			t.Errorf("rank %d (%s): Metadata[fts_score] missing or not float64: %#v",
				i, results[i].ID, results[i].Metadata["fts_score"])
		}
	}
}

// searchFTSWords checks the word readings: every word or any one of them,
// with the tokens of one word together and in order.
func searchFTSWords(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	for id, text := range map[string]string{
		"ftsa-tower":  "the eiffel tower was finished in 1889",
		"ftsa-museum": "the louvre keeps the mona lisa",
		"ftsa-part":   "pallet wrap NT-ERR-GAP",
		"ftsa-spread": "a gap in the nt stock, see the err log",
		"ftsa-either": "rent or deposit",
		"ftsa-both":   "rent and deposit",
		// A hyphen before digits, which Postgres reads as a minus sign.
		"ftsa-code":   "ticket SUP-7001 closed",
		"ftsa-spaced": "ticket SUP 7002 closed",
	} {
		if err := drv.Objects().Create(ctx, searchFixtureObject(id, "note", text)); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	const (
		all     = storage.FTSAllTokens
		words   = storage.FTSAllWords
		anyWord = storage.FTSAnyWord
		most    = storage.FTSMostWords
	)
	for _, tc := range []struct {
		query string
		match storage.FTSMatch
		want  []string
	}{
		{"eiffel louvre", all, nil},
		{"eiffel louvre", words, nil},
		{"eiffel louvre", anyWord, []string{"ftsa-museum", "ftsa-tower"}},
		// "or" is a word on every driver, never an operator.
		{"eiffel or louvre", all, nil},
		{"rent or deposit", all, []string{"ftsa-either"}},
		{"rent or deposit", words, []string{"ftsa-either"}},
		{"OR", all, []string{"ftsa-either"}},
		{"eiffel or zqxjkv", anyWord, []string{"ftsa-either", "ftsa-tower"}},
		{"NT-ERR-GAP", all, []string{"ftsa-part", "ftsa-spread"}},
		{"NT-ERR-GAP", words, []string{"ftsa-part"}},
		{"NT-ERR-GAP zqxjkv", anyWord, []string{"ftsa-part"}},
		{"NT-ERR-MAP zqxjkv", anyWord, nil},
		{"NT-ERR-GAP wrap", words, []string{"ftsa-part"}},
		{"SUP-7001", anyWord, []string{"ftsa-code"}},
		{"SUP-7002", anyWord, []string{"ftsa-spaced"}},
		// Three words of four; two of four are not most, and under four
		// words every one is needed.
		{"the eiffel zqxjkv 1889", most, []string{"ftsa-tower"}},
		{"the eiffel zqxjkv vbnmqp", most, nil},
		{"eiffel tower zqxjkv", most, nil},
		{"pallet wrap NT-ERR-GAP zqxjkv", most, []string{"ftsa-part"}},
		{"pallet wrap NT-ERR-MAP zqxjkv", most, nil},
	} {
		res, err := drv.Objects().FTSSearch(ctx, tc.query, storage.ObjectFilter{Limit: 10, FTSMatch: tc.match})
		if err != nil {
			t.Fatalf("FTSSearch(%q, match=%v): %v", tc.query, tc.match, err)
		}
		got := resultIDs(res)
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("FTSSearch(%q, match=%v) = %v, want %v", tc.query, tc.match, got, tc.want)
		}
	}
}

// searchFTSHostileInput checks raw user text never errors or leaks FTS operator semantics on any driver.
func searchFTSHostileInput(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	if err := drv.Objects().Create(ctx,
		searchFixtureObject("ftsh-doc", "note", "documents that are credit eligible")); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// The hyphen class: raw user text must match separated words on
	// every driver — no operator semantics, no phrase strictness.
	res, err := drv.Objects().FTSSearch(ctx, "credit-eligible", storage.ObjectFilter{Limit: 10})
	if err != nil {
		t.Fatalf("hyphenated query errored: %v", err)
	}
	if len(res) != 1 || res[0].ID != "ftsh-doc" {
		t.Errorf("hyphenated query: got %v want [ftsh-doc]", resultIDs(res))
	}

	// Hostile corpus: no driver may error or leak operator semantics.
	for _, q := range []string{
		`"credit eligible"`,
		"NEAR(credit, eligible)",
		"credit AND eligible",
		"credit OR zqxjkv",
		"credit:eligible",
		"credit*",
		"-credit",
	} {
		if _, err := drv.Objects().FTSSearch(ctx, q, storage.ObjectFilter{Limit: 10}); err != nil {
			t.Errorf("hostile input %q errored: %v", q, err)
		}
	}

	// No usable tokens: match nothing, do not error.
	res, err = drv.Objects().FTSSearch(ctx, "!!! ???", storage.ObjectFilter{Limit: 10})
	if err != nil {
		t.Errorf("punctuation-only query errored: %v", err)
	}
	if len(res) != 0 {
		t.Errorf("punctuation-only query matched: %v", resultIDs(res))
	}

	// Truly empty input is a caller bug on every driver.
	if _, err := drv.Objects().FTSSearch(ctx, "", storage.ObjectFilter{Limit: 10}); err == nil {
		t.Error("empty query succeeded; want error")
	}
}

// searchFilteredKNNRecall checks a selective filter plus limit returns every qualifying vector neighbor, even when unfiltered neighbors rank above them.
func searchFilteredKNNRecall(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	SeedVectorModel(t, drv)
	// 12 near-query objects of the majority type, 3 far objects of the
	// selective type: a selective filter + limit must return ALL
	// qualifying neighbors even though every unfiltered near neighbor
	// ranks above them.
	for i := 0; i < 12; i++ {
		obj := searchFixtureObject(fkID("fkr-hay", i), "fkr-hay", "haystack filler")
		if err := drv.Objects().Create(ctx, obj); err != nil {
			t.Fatalf("seed hay %d: %v", i, err)
		}
		putFixtureVector(t, drv, obj.ID, []float32{1, float32(i) * 0.001, 0, 0})
	}
	for i := 0; i < 3; i++ {
		obj := searchFixtureObject(fkID("fkr-needle", i), "fkr-needle", "needle fixture")
		if err := drv.Objects().Create(ctx, obj); err != nil {
			t.Fatalf("seed needle %d: %v", i, err)
		}
		putFixtureVector(t, drv, obj.ID, []float32{0, 0, 1, float32(i) * 0.01})
	}

	results, err := drv.Objects().VectorSearch(ctx, fixtureQuery([]float32{1, 0, 0, 0}),
		storage.ObjectFilter{Type: "fkr-needle", Limit: 3})
	if err != nil {
		t.Fatalf("filtered VectorSearch: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("filtered recall: got %d (%v) want all 3 qualifying neighbors",
			len(results), resultIDs(results))
	}
	for _, r := range results {
		if r.Type != "fkr-needle" {
			t.Errorf("non-qualifying hit %s (type %s) leaked through filter", r.ID, r.Type)
		}
	}
}

// profileScopeToken is the FTS term every profile-scope fixture shares, so
// only the profile filter can tell the rows apart.
const profileScopeToken = "zephyrscope"

// profileScopeProfiles are the owners of the profile-scope fixture rows;
// "" is the global scope.
var profileScopeProfiles = []string{"alpha", "beta", ""}

// seedProfileScopeCorpus stores one object per profileScopeProfiles entry,
// all with the same text and, when vec is non-nil, the same vector under
// the fixture model. IDs are "<prefix>-<profile>" ("<prefix>-global" for "").
func seedProfileScopeCorpus(t *testing.T, drv storage.StorageDriver, prefix, typ string, vec []float32) {
	t.Helper()
	for _, p := range profileScopeProfiles {
		obj := searchFixtureObject(profileScopeID(prefix, p), typ, profileScopeToken+" shared fixture text")
		obj.ProfileID = p
		if err := drv.Objects().Create(context.Background(), obj); err != nil {
			t.Fatalf("seed %s: %v", obj.ID, err)
		}
		if vec != nil {
			putFixtureVector(t, drv, obj.ID, vec)
		}
	}
}

func profileScopeID(prefix, profile string) string {
	if profile == "" {
		return prefix + "-global"
	}
	return prefix + "-" + profile
}

// assertProfileScope pins the ObjectFilter.ProfileID contract for a search
// leg, the same one List and the query-language engine honor: a non-empty
// ProfileID returns only that profile's objects (each carrying its
// ProfileID); an empty one does not scope.
func assertProfileScope(t *testing.T, leg string, search func(profileID string) ([]*storage.KnowledgeObject, error), prefix string) {
	t.Helper()
	for _, p := range []string{"alpha", "beta"} {
		res, err := search(p)
		if err != nil {
			t.Fatalf("%s profile %q: %v", leg, p, err)
		}
		want := profileScopeID(prefix, p)
		if len(res) != 1 || res[0].ID != want {
			t.Errorf("%s profile %q: got %v want [%s] (another profile's objects leaked)", leg, p, resultIDs(res), want)
			continue
		}
		if res[0].ProfileID != p {
			t.Errorf("%s profile %q: result %s has ProfileID %q", leg, p, res[0].ID, res[0].ProfileID)
		}
	}
	res, err := search("")
	if err != nil {
		t.Fatalf("%s unscoped: %v", leg, err)
	}
	if len(res) != len(profileScopeProfiles) {
		t.Errorf("%s unscoped: got %v want all %d profiles' objects", leg, resultIDs(res), len(profileScopeProfiles))
	}
}

// statusScopeToken is the FTS term every status-scope fixture shares, so
// only the status filter can tell the rows apart.
const statusScopeToken = "quillstatus"

// statusScopeStatuses are the statuses of the status-scope fixture rows:
// one object each, IDs "<prefix>-<status>".
var statusScopeStatuses = []string{storage.ObjectStatusActive, "inbox", "discarded"}

// seedStatusScopeCorpus stores one object per statusScopeStatuses entry
// under typ, all with the same text and, when vec is non-nil, the same
// vector under the fixture model.
func seedStatusScopeCorpus(t *testing.T, drv storage.StorageDriver, prefix, typ string, vec []float32) {
	t.Helper()
	for _, st := range statusScopeStatuses {
		obj := searchFixtureObject(prefix+"-"+st, typ, statusScopeToken+" shared fixture text")
		obj.Status = st
		if err := drv.Objects().Create(context.Background(), obj); err != nil {
			t.Fatalf("seed %s: %v", obj.ID, err)
		}
		if vec != nil {
			putFixtureVector(t, drv, obj.ID, vec)
		}
	}
}

// assertStatusScope pins the ObjectFilter.Status contract for a read path,
// the one List honors: no status returns only active objects, a named
// status only that status's objects, ObjectStatusAll every object. An
// object that is not active must never be a hit unless asked for.
func assertStatusScope(t *testing.T, leg string, read func(status string) ([]*storage.KnowledgeObject, error), prefix string) {
	t.Helper()
	for _, st := range []string{"", storage.ObjectStatusActive, "inbox", "discarded"} {
		res, err := read(st)
		if err != nil {
			t.Fatalf("%s status %q: %v", leg, st, err)
		}
		wantStatus := st
		if wantStatus == "" {
			wantStatus = storage.ObjectStatusActive
		}
		want := prefix + "-" + wantStatus
		if len(res) != 1 || res[0].ID != want {
			t.Errorf("%s status %q: got %v want [%s] (an object outside status %q leaked)",
				leg, st, resultIDs(res), want, wantStatus)
			continue
		}
		if res[0].Status != wantStatus {
			t.Errorf("%s status %q: result %s has Status %q", leg, st, res[0].ID, res[0].Status)
		}
	}
	res, err := read(storage.ObjectStatusAll)
	if err != nil {
		t.Fatalf("%s status all: %v", leg, err)
	}
	if len(res) != len(statusScopeStatuses) {
		t.Errorf("%s status all: got %v want every status's object (%d)", leg, resultIDs(res), len(statusScopeStatuses))
	}
}

func fkID(prefix string, i int) string {
	return fmt.Sprintf("%s-%02d", prefix, i)
}

func resultIDs(objs []*storage.KnowledgeObject) []string {
	out := make([]string, len(objs))
	for i, o := range objs {
		out[i] = o.ID
	}
	return out
}
