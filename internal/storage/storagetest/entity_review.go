package storagetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// EntityReviewConformance pins the contract of the semantic merge's
// review queue and its label vector cache (ADR-087 section 2): a
// candidate is stored once per pair and refreshed while pending, a
// decision closes it, a merge and an unmerge close it too, and vectors
// are kept per model.
func EntityReviewConformance(t *testing.T, drv storage.StorageDriver) {
	t.Helper()
	t.Run("candidates are one per pair and refresh while pending", func(t *testing.T) { candidatesRefresh(t, drv) })
	t.Run("distinct closes a candidate and is remembered", func(t *testing.T) { candidatesDistinct(t, drv) })
	t.Run("merge and unmerge close a candidate", func(t *testing.T) { candidatesFollowMerge(t, drv) })
	t.Run("label vectors are kept per model", func(t *testing.T) { labelVectors(t, drv) })
}

func reviewPair(t *testing.T, drv storage.StorageDriver, loser, winner string) {
	t.Helper()
	at := fixtureTime()
	labelEntity(t, drv, winner, "Germany", "rv", nil, at, "")
	labelEntity(t, drv, loser, "Allemagne", "rv", nil, at.Add(time.Hour), "")
}

func candidate(loser, winner string) storage.MergeCandidate {
	return storage.MergeCandidate{
		Namespace: "rv", Loser: loser, Winner: winner, LoserLabel: "Allemagne", WinnerLabel: "Germany",
		Method: "vector", Cosine: 0.86, Signals: []string{"co_mentioned"}, Verdict: "unsure",
		Status: storage.CandidatePending, Reason: "verdict unsure",
	}
}

func candidatesRefresh(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	reviewPair(t, drv, "rv/allemagne", "rv/germany")
	c := candidate("rv/allemagne", "rv/germany")
	if err := es.UpsertMergeCandidates(ctx, []storage.MergeCandidate{c}); err != nil {
		t.Fatal(err)
	}
	c.Cosine, c.Verdict, c.Reason = 0.91, "same", "needs a second signal"
	if err := es.UpsertMergeCandidates(ctx, []storage.MergeCandidate{c}); err != nil {
		t.Fatal(err)
	}
	got, err := es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Namespace: "rv", Status: storage.CandidatePending})
	if err != nil || len(got) != 1 {
		t.Fatalf("ListMergeCandidates = %v, %v; want the one pair", got, err)
	}
	g := got[0]
	if g.ID != storage.PairID("rv/germany", "rv/allemagne") || g.Cosine != 0.91 || g.Verdict != "same" ||
		g.Reason != "needs a second signal" || !slices.Equal(g.Signals, []string{"co_mentioned"}) || g.CreatedAt.IsZero() {
		t.Errorf("candidate = %+v, want the refreshed pair", g)
	}
	if other, _ := es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Namespace: "zz"}); len(other) != 0 {
		t.Errorf("another namespace lists %v", other)
	}
}

func candidatesDistinct(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	reviewPair(t, drv, "rv/paris-tx", "rv/paris")
	if err := es.UpsertMergeCandidates(ctx, []storage.MergeCandidate{candidate("rv/paris-tx", "rv/paris")}); err != nil {
		t.Fatal(err)
	}
	if err := es.Distinct(ctx, "rv/paris-tx", "rv/paris"); err != nil {
		t.Fatalf("Distinct: %v", err)
	}
	for _, slug := range []string{"rv/paris-tx", "rv/paris"} {
		e, _ := es.Get(ctx, slug)
		other := "rv/paris"
		if slug == other {
			other = "rv/paris-tx"
		}
		if !slices.Contains(storage.DistinctFrom(e), other) {
			t.Errorf("%s distinct_from = %v, want %s", slug, storage.DistinctFrom(e), other)
		}
	}
	got, _ := es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Status: storage.CandidateDistinct})
	if !hasPair(got, "rv/paris-tx", "rv/paris") {
		t.Errorf("distinct candidates = %v, want the pair", got)
	}
	// A decided pair is not reopened by a later proposal.
	if err := es.UpsertMergeCandidates(ctx, []storage.MergeCandidate{candidate("rv/paris-tx", "rv/paris")}); err != nil {
		t.Fatal(err)
	}
	if pend, _ := es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Status: storage.CandidatePending}); hasPair(pend, "rv/paris-tx", "rv/paris") {
		t.Errorf("a distinct pair came back pending: %v", pend)
	}
	if err := es.Distinct(ctx, "rv/paris", "rv/nowhere"); !errors.Is(err, storage.ErrNotFound) {
		t.Errorf("Distinct with an unknown entity = %v, want ErrNotFound", err)
	}
}

func candidatesFollowMerge(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	reviewPair(t, drv, "rv/london-fr", "rv/london")
	if err := es.UpsertMergeCandidates(ctx, []storage.MergeCandidate{candidate("rv/london-fr", "rv/london")}); err != nil {
		t.Fatal(err)
	}
	if err := es.Merge(ctx, "rv/london-fr", "rv/london", storage.MergeSemantic); err != nil {
		t.Fatal(err)
	}
	if got, _ := es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Status: storage.CandidateMerged}); !hasPair(got, "rv/london-fr", "rv/london") {
		t.Errorf("merged candidates = %v, want the pair", got)
	}
	if e, _ := es.Get(ctx, "rv/london-fr"); e.MergeMethod != string(storage.MergeSemantic) {
		t.Errorf("merge method = %q, want semantic", e.MergeMethod)
	}
	if err := es.Unmerge(ctx, "rv/london-fr"); err != nil {
		t.Fatal(err)
	}
	if got, _ := es.ListMergeCandidates(ctx, storage.MergeCandidateFilter{Status: storage.CandidateDistinct}); !hasPair(got, "rv/london-fr", "rv/london") {
		t.Errorf("after unmerge, distinct candidates = %v, want the pair", got)
	}
}

func hasPair(cs []storage.MergeCandidate, a, b string) bool {
	return slices.ContainsFunc(cs, func(c storage.MergeCandidate) bool {
		return c.ID == storage.PairID(a, b)
	})
}

func labelVectors(t *testing.T, drv storage.StorageDriver) {
	ctx := context.Background()
	es := drv.Entities()
	k1, k2 := storage.VectorKey("Germany (place): a country"), storage.VectorKey("Allemagne (place)")
	if err := es.PutLabelVectors(ctx, []storage.LabelVector{
		{Key: k1, Model: "m-a", Vector: []float32{1, 0, 0.5}},
		{Key: k2, Model: "m-a", Vector: []float32{0, 1, -0.25}},
		{Key: k1, Model: "m-b", Vector: []float32{9, 9, 9}},
	}); err != nil {
		t.Fatal(err)
	}
	// A key stored for the model is kept as it is.
	if err := es.PutLabelVectors(ctx, []storage.LabelVector{{Key: k1, Model: "m-a", Vector: []float32{7, 7, 7}}}); err != nil {
		t.Fatal(err)
	}
	got, err := es.LabelVectors(ctx, "m-a", []string{k1, k2, "absent"})
	if err != nil || len(got) != 2 {
		t.Fatalf("LabelVectors(m-a) = %v, %v; want two", got, err)
	}
	if !slices.Equal(got[k1].Vector, []float32{1, 0, 0.5}) || !slices.Equal(got[k2].Vector, []float32{0, 1, -0.25}) {
		t.Errorf("vectors = %v, %v; want the first values stored", got[k1].Vector, got[k2].Vector)
	}
	if other, _ := es.LabelVectors(ctx, "m-b", []string{k1, k2}); len(other) != 1 || other[k1].Vector[0] != 9 {
		t.Errorf("LabelVectors(m-b) = %v, want its own vector only", other)
	}
	if n, err := es.DeleteLabelVectors(ctx, "m-a"); err != nil || n != 2 {
		t.Errorf("DeleteLabelVectors(m-a) = %d, %v; want 2", n, err)
	}
	if left, _ := es.LabelVectors(ctx, "m-a", []string{k1, k2}); len(left) != 0 {
		t.Errorf("m-a vectors after delete = %v", left)
	}
	if left, _ := es.LabelVectors(ctx, "m-b", []string{k1}); len(left) != 1 {
		t.Errorf("m-b vectors after deleting m-a = %v, want kept", left)
	}
}
