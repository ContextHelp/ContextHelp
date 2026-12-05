package postgres

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// TagCounts implements storage.ObjectStore: the labels of the jsonb
// tags column of the active, visible objects, unnested and grouped by
// exact spelling, in order of each spelling's earliest-created object (to
// the second, as the other drivers); storage.FoldTagCounts folds the
// spellings of one tag, counting objects across them with
// tagCountsAcross, and applies the prefix and limit. Labels order by byte
// value, as the other drivers do.
func (s *ObjectStore) TagCounts(ctx context.Context, q storage.TagQuery) ([]storage.TagCount, error) {
	inner, args, _ := s.tagCountInner()
	// Group and order by the one collated label expression: Postgres
	// rejects an ORDER BY key that differs from the GROUP BY key.
	// #nosec G202 -- inner is tagCountInner's fixed predicates; values are bound.
	query := `SELECT (t->>'label') COLLATE "C" AS label, COUNT(DISTINCT o.oid) AS n FROM (` + inner +
		") AS o, jsonb_array_elements(o.tags) AS t WHERE t->>'label' IS NOT NULL AND t->>'label' <> ''" +
		" GROUP BY 1 ORDER BY MIN(date_trunc('second', o.created)) ASC, label ASC"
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

// tagCountInner is the active, visible objects TagCounts counts over,
// with its arguments and the next placeholder number.
func (s *ObjectStore) tagCountInner() (string, []any, int) {
	args := []any{storage.ObjectStatusActive}
	idx := 2
	inner := "SELECT id AS oid, created_at AS created, CASE WHEN jsonb_typeof(tags) = 'array' THEN tags ELSE '[]'::jsonb END AS tags FROM objects WHERE status = $1"
	if term, sargs := scopeTerm(s.scope, &idx); term != "" {
		inner += " AND " + term
		args = append(args, sargs...)
	}
	return inner, args, idx
}

// tagCountsAcross counts, in one query, the distinct objects TagCounts
// counts that carry any label of each group (label -> group index), the
// groups bound as one JSON object.
func (s *ObjectStore) tagCountsAcross(ctx context.Context, groups map[string]int) (map[int]int, error) {
	inner, args, idx := s.tagCountInner()
	b, err := json.Marshal(groups)
	if err != nil {
		return nil, err
	}
	// #nosec G202 -- inner is tagCountInner's fixed predicates and only the placeholder number is formatted in; values are bound.
	query := "SELECT g.value::int, COUNT(DISTINCT o.oid) FROM (" + inner + ") AS o, jsonb_array_elements(o.tags) AS t, " +
		fmt.Sprintf("jsonb_each_text($%d::jsonb) AS g(key, value)", idx) +
		" WHERE t->>'label' = g.key GROUP BY g.value"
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
