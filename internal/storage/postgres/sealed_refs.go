package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
)

// sealedRow is true of a row with column encryption: the SQL of
// legacyHolds cannot read what it names.
const sealedRow = `(COALESCE(raw_content LIKE '` + encTextPrefix + `%', FALSE)
	OR COALESCE(text_content LIKE '` + encTextPrefix + `%', FALSE)
	OR COALESCE(metadata ? '` + encJSONMarker + `', FALSE)
	OR COALESCE(graph_json ? '` + encJSONMarker + `', FALSE))`

// sealedRefs remembers the blobs each sealed older row holds, by the
// row version they were read from, so a sweep opens a row once.
type sealedRefs struct {
	mu   sync.Mutex
	rows map[string]sealedRowRefs
}

type sealedRowRefs struct {
	version string // the row's xmin, which every update of it changes
	keys    []string
}

// countSealedOlderRefs counts the sealed rows with no recorded keys that
// hold blob key, opening each to read them. A row it cannot open is an
// error: nothing may then be taken as unreferenced.
func (s *ObjectStore) countSealedOlderRefs(ctx context.Context, key string) (int, error) {
	idx := 1
	clause, sargs := s.andScope(&idx)
	// #nosec G202 -- clause is compiled SQL whose values are bound in sargs.
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, xmin::text FROM objects WHERE blob_keys IS NULL AND `+sealedRow+clause, sargs...)
	if err != nil {
		return 0, fmt.Errorf("list sealed older rows: %w", err)
	}
	defer rows.Close()
	versions := map[string]string{}
	for rows.Next() {
		var id, version string
		if err := rows.Scan(&id, &version); err != nil {
			return 0, fmt.Errorf("list sealed older rows: %w", err)
		}
		versions[id] = version
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("list sealed older rows: %w", err)
	}
	n := 0
	for id, version := range versions {
		keys, err := s.sealedRowKeys(ctx, id, version)
		if err != nil {
			return 0, err
		}
		if slices.Contains(keys, key) {
			n++
		}
	}
	return n, nil
}

func (s *ObjectStore) sealedRowKeys(ctx context.Context, id, version string) ([]string, error) {
	s.sealed.mu.Lock()
	known, ok := s.sealed.rows[id]
	s.sealed.mu.Unlock()
	if ok && known.version == version {
		return known.keys, nil
	}
	obj, err := s.Get(ctx, id)
	if errors.Is(err, errObjectNotFound) {
		return nil, nil // deleted since it was listed
	}
	if err != nil {
		return nil, fmt.Errorf("object %s was written before blob references were recorded and its sealed columns "+
			"cannot be opened, so no blob is deleted until they can: %w", id, err)
	}
	s.sealed.mu.Lock()
	defer s.sealed.mu.Unlock()
	if s.sealed.rows == nil {
		s.sealed.rows = map[string]sealedRowRefs{}
	}
	s.sealed.rows[id] = sealedRowRefs{version: version, keys: obj.BlobKeys}
	return obj.BlobKeys, nil
}
