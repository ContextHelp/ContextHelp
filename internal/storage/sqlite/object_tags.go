package sqlite

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// sqlLimitClause appends a bound row limit to a paged query.
const sqlLimitClause = " LIMIT ?"

// TagCounts implements storage.ObjectStore. Tags live in the objects
// table's JSON tags column, so the labels are unnested with json_each
// over the active, visible objects (the scope predicate runs in the
// inner query, where its column names are unambiguous) and grouped by
// exact spelling, in order of each spelling's earliest-created object (to
// the second); storage.FoldTagCounts folds the spellings of one tag,
// counting objects across them with tagCountsAcross, and applies the
// prefix and limit. A malformed tags value counts as no tags.
func (s *ObjectStore) TagCounts(ctx context.Context, q storage.TagQuery) ([]storage.TagCount, error) {
	inner, args := s.tagCountInner()
	// #nosec G202 -- inner is tagCountInner's fixed predicates; values are bound.
	query := "SELECT j.value->>'label' AS label, COUNT(DISTINCT o.oid) AS n FROM (" + inner +
		") AS o, json_each(o.tags) AS j WHERE label IS NOT NULL AND label <> ''" +
		" GROUP BY label ORDER BY MIN(datetime(o.created)) ASC, label ASC"
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("count tags: %w", err)
	}
	defer rows.Close()
	var out []storage.TagCount
	for rows.Next() {
		var tc storage.TagCount
		if err := rows.Scan(&tc.Label, &tc.Count); err != nil {
			return nil, fmt.Errorf("count tags: %w", err)
		}
		out = append(out, tc)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("count tags: %w", err)
	}
	return storage.FoldTagCounts(ctx, out, q, s.tagCountsAcross)
}

// tagCountInner is the active, visible objects TagCounts counts over.
func (s *ObjectStore) tagCountInner() (string, []any) {
	inner := "SELECT id AS oid, created_at AS created, CASE WHEN json_valid(tags) THEN tags ELSE '[]' END AS tags FROM objects WHERE status = ?"
	args := []any{storage.ObjectStatusActive}
	if term, sargs := scopeTerm(s.scope); term != "" {
		inner += " AND " + term
		args = append(args, sargs...)
	}
	return inner, args
}

// tagCountsAcross counts, in one query, the distinct objects TagCounts
// counts that carry any label of each group (label -> group index), the
// groups bound as one JSON object.
func (s *ObjectStore) tagCountsAcross(ctx context.Context, groups map[string]int) (map[int]int, error) {
	inner, args := s.tagCountInner()
	b, err := json.Marshal(groups)
	if err != nil {
		return nil, err
	}
	// #nosec G202 -- inner is tagCountInner's fixed predicates; values are bound.
	query := "SELECT g.value, COUNT(DISTINCT o.oid) FROM (" + inner + ") AS o, json_each(o.tags) AS j, json_each(?) AS g" +
		" WHERE j.value->>'label' = g.key GROUP BY g.value"
	rows, err := s.db.QueryContext(ctx, query, append(args, string(b))...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]int{}
	for rows.Next() {
		var g, n int
		if err := rows.Scan(&g, &n); err != nil {
			return nil, err
		}
		out[g] = n
	}
	return out, rows.Err()
}

// resolveTags is filter with its tags resolved to the spellings visible
// to it (storage.ResolveTagFilter).
func (s *ObjectStore) resolveTags(ctx context.Context, filter storage.ObjectFilter) (storage.ObjectFilter, error) {
	return storage.ResolveTagFilter(ctx, filter, storage.TagVisibility(s.scope, filter), func(ctx context.Context) ([]string, error) {
		return s.visibleTagLabels(ctx, filter)
	})
}

// visibleTagLabels is every distinct tag label on the objects filter's
// query may see: the store's scope, filter's status and profile.
func (s *ObjectStore) visibleTagLabels(ctx context.Context, filter storage.ObjectFilter) ([]string, error) {
	conds, args := objectListConditions(storage.ObjectFilter{Status: filter.Status, ProfileID: filter.ProfileID}, false, s.scope)
	// #nosec G202 -- whereClause joins objectListConditions' fixed predicates; values are bound.
	query := "SELECT DISTINCT j.value->>'label' FROM (SELECT tags FROM objects" + whereClause(conds) +
		") AS o, json_each(CASE WHEN json_valid(o.tags) THEN o.tags ELSE '[]' END) AS j" +
		" WHERE j.value->>'label' IS NOT NULL AND j.value->>'label' <> ''"
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list tag labels: %w", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, fmt.Errorf("list tag labels: %w", err)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
