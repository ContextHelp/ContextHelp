package storage

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"time"
)

// CandidateStatus is where a merge candidate stands in the review queue.
type CandidateStatus string

// Candidate states: pending waits for a decision (a model's verdict, a
// second signal, an operator), merged was applied (by the automatic
// rule or by an operator), distinct was ruled out and is never proposed
// again.
const (
	CandidatePending  CandidateStatus = "pending"
	CandidateMerged   CandidateStatus = "merged"
	CandidateDistinct CandidateStatus = "distinct"
)

// Valid reports whether s is a state a candidate may hold.
func (s CandidateStatus) Valid() bool {
	return s == CandidatePending || s == CandidateMerged || s == CandidateDistinct
}

// MergeCandidate is one pair of entities of one namespace that the
// semantic stages proposed to merge (ADR-087 section 2): how it was
// found, the evidence gathered, the model's verdict and where it stands.
// Loser is the entity that would redirect (the younger), Winner the one
// it would redirect to.
type MergeCandidate struct {
	// ID identifies the unordered pair (PairID).
	ID          string `json:"id"`
	Namespace   string `json:"namespace"`
	Loser       string `json:"loser"`
	Winner      string `json:"winner"`
	LoserLabel  string `json:"loser_label"`
	WinnerLabel string `json:"winner_label"`
	// Method is how the pair was found: key (a shared match key held
	// back by the homonym guard), skeleton (the same consonant skeleton
	// of every name token), similar (Jaro-Winkler) or vector (the
	// cosine of label embeddings).
	Method string `json:"method"`
	// Cosine is the best cosine of the two entities' label vectors, 0
	// when no vector was compared; Similarity the best Jaro-Winkler of
	// their labels' match keys.
	Cosine     float64 `json:"cosine"`
	Similarity float64 `json:"similarity"`
	// Signals are the independent corroboration signals found.
	Signals []string `json:"signals,omitempty"`
	// CrossLanguage is set when the two entities were named in no
	// language in common.
	CrossLanguage bool `json:"cross_language,omitempty"`
	// Verdict is the model's answer (same, different, unsure); empty
	// when no model was asked.
	Verdict   string          `json:"verdict,omitempty"`
	Status    CandidateStatus `json:"status"`
	Reason    string          `json:"reason,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// PairID is the ID of the unordered pair {a, b}.
func PairID(a, b string) string {
	if b < a {
		a, b = b, a
	}
	sum := sha256.Sum256([]byte(a + "\x00" + b))
	return hex.EncodeToString(sum[:12])
}

// MergeCandidateFilter selects candidates for ListMergeCandidates.
type MergeCandidateFilter struct {
	// Namespace, when non-empty, keeps the candidates of that namespace.
	Namespace string
	// Status, when non-empty, keeps the candidates in that state.
	Status CandidateStatus
}

// LabelVector is the embedding of one label description under one
// model (ADR-071: one row per model, so a new default model leaves the
// old rows readable until they are purged). Key is the hash of the text
// that was embedded; the text itself is not stored, so a vector says
// nothing the object it came from does not.
type LabelVector struct {
	Key       string    `json:"key"`
	Model     string    `json:"model"`
	Vector    []float32 `json:"vector"`
	CreatedAt time.Time `json:"created_at"`
}

// VectorKey is the Key of the vector of text.
func VectorKey(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

// EncodeVector packs v as little-endian float32.
func EncodeVector(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(f))
	}
	return b
}

// DecodeVector is the inverse of EncodeVector; ok is false for a blob
// that is not a whole number of float32.
func DecodeVector(b []byte) (v []float32, ok bool) {
	if len(b)%4 != 0 {
		return nil, false
	}
	v = make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v, true
}

// SplitEntities records that a and b are different entities: each lists
// the other as distinct_from, so the automatic merge never proposes the
// pair again, and the pair's candidate row is closed as distinct. Both
// entities must exist.
func SplitEntities(ctx context.Context, tx MergeTx, a, b string) error {
	if a == b {
		return fmt.Errorf("%w: an entity is not distinct from itself", ErrMergeSame)
	}
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		if err := markDistinct(ctx, tx, pair[0], pair[1]); err != nil {
			return fmt.Errorf("split %s from %s: %w", pair[0], pair[1], err)
		}
	}
	return tx.SetCandidateStatus(ctx, a, b, CandidateDistinct)
}

// SortCandidates orders candidates by namespace, then the pair.
func SortCandidates(cs []MergeCandidate) {
	slices.SortFunc(cs, func(x, y MergeCandidate) int {
		return compareStrings(x.Namespace+"\x00"+x.Winner+"\x00"+x.Loser, y.Namespace+"\x00"+y.Winner+"\x00"+y.Loser)
	})
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
