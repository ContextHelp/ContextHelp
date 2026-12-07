package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// ErrAmbiguousCollection indicates multiple collections matched a name query.
var ErrAmbiguousCollection = errors.New("ambiguous collection name")

// CollectionMatchStatus classifies how a collection name-or-ID query matched.
type CollectionMatchStatus int

const (
	// CollectionMatchNone indicates no collection matched.
	CollectionMatchNone CollectionMatchStatus = iota
	// CollectionMatchExact indicates an exact ID or unique case/joiner-folded name match.
	CollectionMatchExact
	// CollectionMatchClose indicates a single close fuzzy/prefix/edit-distance match.
	CollectionMatchClose
	// CollectionMatchAmbiguous indicates multiple exact or close matches.
	CollectionMatchAmbiguous
)

// CollectionMatchResult reports the result of matching a query against collections.
type CollectionMatchResult struct {
	Status     CollectionMatchStatus
	Match      *storage.Collection
	Candidates []*storage.Collection
}

// CollectionResolutionError describes why a collection name query could not be
// resolved automatically (single close suggestion or multiple ambiguous matches).
type CollectionResolutionError struct {
	Query      string
	Suggestion *storage.Collection
	Candidates []*storage.Collection
}

// Error renders an actionable refusal message naming suggested or conflicting collections.
func (e *CollectionResolutionError) Error() string {
	if e.Suggestion != nil {
		return fmt.Sprintf("collection %q not found; did you mean %q (%s)?",
			e.Query, e.Suggestion.Name, e.Suggestion.ID)
	}
	if len(e.Candidates) > 0 {
		parts := make([]string, 0, len(e.Candidates))
		for _, c := range e.Candidates {
			parts = append(parts, fmt.Sprintf("%q (%s)", c.Name, c.ID))
		}
		return fmt.Sprintf("collection %q matches multiple collections: %s",
			e.Query, strings.Join(parts, ", "))
	}
	return fmt.Sprintf("collection %q not found", e.Query)
}

// Unwrap exposes ErrAmbiguousCollection for multi-match refusals and
// storage.ErrNotFound for single close suggestions or misses.
func (e *CollectionResolutionError) Unwrap() error {
	if len(e.Candidates) > 1 {
		return ErrAmbiguousCollection
	}
	return storage.ErrNotFound
}

// FoldCollectionName lowercases name and collapses runs of whitespace and
// joiner characters ('-', '_', '/', '.') into single spaces.
func FoldCollectionName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	prevSpace := true
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if isCollectionJoiner(r) {
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

func isCollectionJoiner(r rune) bool {
	return unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' || r == '.'
}

// MatchCollection matches query against candidates in priority order:
//  1. Exact collection ID match.
//  2. Exact case/joiner-folded name match.
//  3. Close prefix/word-prefix/edit-distance match (single -> Close, multiple -> Ambiguous).
func MatchCollection(query string, candidates []*storage.Collection) CollectionMatchResult {
	q := strings.TrimSpace(query)
	if q == "" || len(candidates) == 0 {
		return CollectionMatchResult{Status: CollectionMatchNone}
	}

	for _, c := range candidates {
		if c != nil && c.ID == q {
			return CollectionMatchResult{Status: CollectionMatchExact, Match: c}
		}
	}

	qFold := FoldCollectionName(q)
	if qFold == "" {
		return CollectionMatchResult{Status: CollectionMatchNone}
	}

	var exact []*storage.Collection
	for _, c := range candidates {
		if c != nil && FoldCollectionName(c.Name) == qFold {
			exact = append(exact, c)
		}
	}
	if len(exact) == 1 {
		return CollectionMatchResult{Status: CollectionMatchExact, Match: exact[0]}
	}
	if len(exact) > 1 {
		sortCollectionsDeterministic(exact)
		return CollectionMatchResult{Status: CollectionMatchAmbiguous, Candidates: exact}
	}

	var closeMatches []*storage.Collection
	for _, c := range candidates {
		if c == nil {
			continue
		}
		if isCloseCollectionMatch(qFold, FoldCollectionName(c.Name)) {
			closeMatches = append(closeMatches, c)
		}
	}
	if len(closeMatches) == 1 {
		return CollectionMatchResult{Status: CollectionMatchClose, Match: closeMatches[0]}
	}
	if len(closeMatches) > 1 {
		sortCollectionsDeterministic(closeMatches)
		return CollectionMatchResult{Status: CollectionMatchAmbiguous, Candidates: closeMatches}
	}
	return CollectionMatchResult{Status: CollectionMatchNone}
}

func isCloseCollectionMatch(qFold, candFold string) bool {
	if qFold == "" || candFold == "" {
		return false
	}
	if len(qFold) >= 2 && (strings.HasPrefix(candFold, qFold) || strings.HasPrefix(qFold, candFold)) {
		return true
	}
	qRunes := []rune(qFold)
	cRunes := []rune(candFold)
	if len(qRunes) < 3 {
		return false
	}
	maxDist := 1
	if len(qRunes) >= 6 || len(cRunes) >= 6 {
		maxDist = 2
	}
	return levenshteinDistance(qRunes, cRunes) <= maxDist
}

func levenshteinDistance(a, b []rune) int {
	if len(a) == 0 {
		return len(b)
	}
	if len(b) == 0 {
		return len(a)
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		curr[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			del := prev[j] + 1
			ins := curr[j-1] + 1
			sub := prev[j-1] + cost
			curr[j] = min(del, min(ins, sub))
		}
		prev, curr = curr, prev
	}
	return prev[len(b)]
}

func sortCollectionsDeterministic(cols []*storage.Collection) {
	sort.Slice(cols, func(i, j int) bool {
		ni, nj := FoldCollectionName(cols[i].Name), FoldCollectionName(cols[j].Name)
		if ni != nj {
			return ni < nj
		}
		return cols[i].ID < cols[j].ID
	})
}

// ResolveCollection resolves nameOrID to a single collection within profileID.
// Exact ID matches and exact case/joiner-folded name matches return immediately.
// Close and ambiguous matches return *CollectionResolutionError.
func (s *Service) ResolveCollection(ctx context.Context, nameOrID, profileID string) (*storage.Collection, error) {
	query := strings.TrimSpace(nameOrID)
	if query == "" {
		return nil, fmt.Errorf("%w: collection name or ID is required", storage.ErrInvalidCollection)
	}

	st := s.Store(ctx).Collections()
	if col, err := st.Get(ctx, query); err == nil && col != nil {
		return col, nil
	} else if err != nil && !errors.Is(err, storage.ErrNotFound) {
		return nil, fmt.Errorf("resolve collection %q: %w", query, err)
	}

	cols, err := st.List(ctx, storage.CollectionFilter{ProfileID: strings.TrimSpace(profileID)})
	if err != nil {
		return nil, fmt.Errorf("resolve collection %q: %w", query, err)
	}

	res := MatchCollection(query, cols)
	switch res.Status {
	case CollectionMatchExact:
		return res.Match, nil
	case CollectionMatchClose:
		return nil, &CollectionResolutionError{Query: query, Suggestion: res.Match}
	case CollectionMatchAmbiguous:
		return nil, &CollectionResolutionError{Query: query, Candidates: res.Candidates}
	default:
		return nil, fmt.Errorf("collection %q: %w", query, storage.ErrNotFound)
	}
}

// objectHasHomeCollection reports whether objectID already has a home=true
// membership row in any collection other than excludeCollectionID.
func (s *Service) objectHasHomeCollection(ctx context.Context, objectID, excludeCollectionID string) (bool, error) {
	if objectID == "" {
		return false, nil
	}
	st := s.Store(ctx).Collections()
	cols, err := st.List(ctx, storage.CollectionFilter{})
	if err != nil {
		return false, err
	}
	for _, col := range cols {
		if col == nil || col.ID == excludeCollectionID {
			continue
		}
		items, err := st.ListItems(ctx, col.ID, 0, 0)
		if err != nil {
			continue
		}
		for _, it := range items {
			if it.ObjectID == objectID && it.Home {
				return true, nil
			}
		}
	}
	return false, nil
}
