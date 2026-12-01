package sqlite

import (
	"context"
	"fmt"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// sqlLimitClause appends a bound row limit to a paged query.
const sqlLimitClause = " LIMIT ?"

// TagCounts implements storage.ObjectStore. Tags live in the objects
// table's JSON tags column, so the labels are unnested with json_each
// over the active, visible objects (the scope predicate runs in the
// inner query, where its column names are unambiguous) and grouped by
// exact spelling, first stored first; storage.MergeTagCounts folds the
// spellings of one tag and applies the prefix and limit. A malformed
// tags value counts as no tags.
func (s *ObjectStore) TagCounts(ctx context.Context, q storage.TagQuery) ([]storage.TagCount, error) {
	inner := "SELECT id AS oid, created_at AS created, CASE WHEN json_valid(tags) THEN tags ELSE '[]' END AS tags FROM objects WHERE status = ?"
	args := []any{storage.ObjectStatusActive}
	if term, sargs := scopeTerm(s.scope); term != "" {
		inner += " AND " + term
		args = append(args, sargs...)
	}
	query := "SELECT j.value->>'label' AS label, COUNT(DISTINCT o.oid) AS n FROM ("
	query += inner
	query += ") AS o, json_each(o.tags) AS j WHERE label IS NOT NULL AND label <> ''"
	query += " GROUP BY label ORDER BY MIN(datetime(o.created)) ASC, label ASC"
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
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT j.value->>'label' FROM objects,
		json_each(CASE WHEN json_valid(objects.tags) THEN objects.tags ELSE '[]' END) AS j
		WHERE j.value->>'label' IS NOT NULL AND j.value->>'label' <> ''`)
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
