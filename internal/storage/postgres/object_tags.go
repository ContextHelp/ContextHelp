package postgres

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// TagCounts implements storage.ObjectStore: the labels of the jsonb
// tags column of the active, visible objects, unnested and grouped by
// exact spelling, first stored first; storage.MergeTagCounts folds the
// spellings of one tag and applies the prefix and limit. Labels order by
// byte value, as the other drivers do.
func (s *ObjectStore) TagCounts(ctx context.Context, q storage.TagQuery) ([]storage.TagCount, error) {
	args := []any{storage.ObjectStatusActive}
	idx := 2
	inner := "SELECT id AS oid, created_at AS created, CASE WHEN jsonb_typeof(tags) = 'array' THEN tags ELSE '[]'::jsonb END AS tags FROM objects WHERE status = $1"
	if term, sargs := scopeTerm(s.scope, &idx); term != "" {
		inner += " AND " + term
		args = append(args, sargs...)
	}
	query := `SELECT (t->>'label') COLLATE "C" AS label, COUNT(DISTINCT o.oid) AS n FROM (`
	query += inner
	query += ") AS o, jsonb_array_elements(o.tags) AS t WHERE t->>'label' IS NOT NULL AND t->>'label' <> ''"
	// Group and order by the one collated label expression: Postgres
	// rejects an ORDER BY key that differs from the GROUP BY key.
	query += " GROUP BY 1 ORDER BY MIN(o.created) ASC, label ASC"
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
	return storage.MergeTagCounts(out, q), nil
}

// storedTagLabels is every distinct tag label in the objects table, any
// status and scope: the spellings a tag filter resolves against
// (storage.ResolveTagFilter). Extra spellings only widen an IN list the
// query's own predicates still bound.
func (s *ObjectStore) storedTagLabels(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT t->>'label' FROM objects,
		jsonb_array_elements(CASE WHEN jsonb_typeof(objects.tags) = 'array' THEN objects.tags ELSE '[]'::jsonb END) AS t
		WHERE t->>'label' IS NOT NULL AND t->>'label' <> ''`)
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
