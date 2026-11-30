// Package xlang measures cross-language retrieval: original-language
// chunks against an English pivot layer against both. It holds the
// fixture types, metrics, rank fusion and the deterministic translation
// checks; the runner lives in cmd/xlang-eval.
package xlang

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// Doc is one corpus document: a public Wikipedia article, referenced by
// language and title. Text is fetched, never stored in the repo.
type Doc struct {
	ID    string `json:"id"`
	Lang  string `json:"lang"`
	Title string `json:"title"`
}

// Query kinds.
const (
	KindSame   = "same"  // query language == document language
	KindCross  = "cross" // query language != document language
	KindExact  = "exact" // French name or term that must match literally
	KindHard   = "hard"  // cross-language question on a fact deep in the document
	LangFR     = "fr"
	LangEN     = "en"
	maxDocRune = 3000
)

// Query is one retrieval case with its known relevant documents.
type Query struct {
	ID       string   `json:"id"`
	Lang     string   `json:"lang"`
	Text     string   `json:"text"`
	Kind     string   `json:"kind"`
	Relevant []string `json:"relevant"`
	// Term is the literal term an exact query must find in the relevant
	// documents' original text; the fixture is invalid otherwise.
	Term string `json:"term,omitempty"`
}

// LoadDocs reads the corpus fixture.
func LoadDocs(path string) ([]Doc, error) {
	var out []Doc
	err := readJSON(path, &out)
	return out, err
}

// LoadQueries reads the query fixture.
func LoadQueries(path string) ([]Query, error) {
	var out []Query
	err := readJSON(path, &out)
	return out, err
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path) // #nosec G304 -- fixture path
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// FixturesDir is the directory holding corpus.json and queries.json.
func FixturesDir() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "fixtures"
	}
	return filepath.Join(filepath.Dir(file), "fixtures")
}

// Truncate cuts text to at most maxDocRune runes on a paragraph boundary
// where one exists in the second half, else on a rune boundary.
func Truncate(s string) string {
	r := []rune(s)
	if len(r) <= maxDocRune {
		return strings.TrimSpace(s)
	}
	cut := string(r[:maxDocRune])
	if i := strings.LastIndex(cut, "\n"); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimSpace(cut)
}

// Validate checks every query refers to known documents and every exact
// query's term occurs in each relevant document's text.
func Validate(docs []Doc, qs []Query, text map[string]string) []error {
	known := map[string]bool{}
	for _, d := range docs {
		known[d.ID] = true
	}
	var errs []error
	seen := map[string]bool{}
	for _, q := range qs {
		if seen[q.ID] {
			errs = append(errs, fmt.Errorf("query %s: duplicate id", q.ID))
		}
		seen[q.ID] = true
		if len(q.Relevant) == 0 {
			errs = append(errs, fmt.Errorf("query %s: no relevant docs", q.ID))
		}
		for _, id := range q.Relevant {
			if !known[id] {
				errs = append(errs, fmt.Errorf("query %s: unknown doc %s", q.ID, id))
				continue
			}
			if q.Kind == KindExact && text != nil && !strings.Contains(spaced(text[id]), spaced(q.Term)) {
				errs = append(errs, fmt.Errorf("query %s: term %q not in %s", q.ID, q.Term, id))
			}
		}
	}
	return errs
}

// RecallAt is 1 when any relevant doc is in the first k ranked ids.
func RecallAt(ranked, relevant []string, k int) float64 {
	rel := set(relevant)
	for i, id := range ranked {
		if i >= k {
			break
		}
		if rel[id] {
			return 1
		}
	}
	return 0
}

// ReciprocalRank is 1/rank of the first relevant doc, 0 when absent.
func ReciprocalRank(ranked, relevant []string) float64 {
	rel := set(relevant)
	for i, id := range ranked {
		if rel[id] {
			return 1 / float64(i+1)
		}
	}
	return 0
}

func set(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

// Leg is one ranked list with its fusion weight.
type Leg struct {
	IDs    []string
	Weight float64
}

// Fuse merges ranked legs by weighted reciprocal rank fusion with the
// service's formula: weight * 1/(k+rank+1), rank zero-based. Ties break
// on id for determinism.
func Fuse(legs []Leg, k int) []string {
	score := map[string]float64{}
	for _, l := range legs {
		for rank, id := range l.IDs {
			score[id] += l.Weight * (1.0 / float64(k+rank+1))
		}
	}
	out := make([]string, 0, len(score))
	for id := range score {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if score[out[i]] != score[out[j]] {
			return score[out[i]] > score[out[j]]
		}
		return out[i] < out[j]
	})
	return out
}

// Fold lowercases and strips accents.
func Fold(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	out, _, err := transform.String(t, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return out
}

// spaced folds s and treats hyphens as spaces, so a term matches however
// the document hyphenates it.
func spaced(s string) string { return strings.ReplaceAll(Fold(s), "-", " ") }
