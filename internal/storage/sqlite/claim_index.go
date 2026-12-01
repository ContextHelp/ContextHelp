package sqlite

import (
	"context"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/claimindex"
	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
)

// migrate073ClaimIndex creates claim_index (ADR-087 section 3) and fills
// it from the claim nodes the stored graphs already hold. The table holds
// no claim text. ADR-070 bucket reindex_auto: derived from stored data,
// no model. A replay is a no-op.
func migrate073ClaimIndex(ctx context.Context, d *Driver) error {
	for _, stmt := range claimindex.DDLSQLite {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create claim_index: %w", err)
		}
	}
	if _, err := claimindex.Ensure(ctx, d.db, indexsig.DialectSQLite, claimindex.PlainGraph, false); err != nil {
		return fmt.Errorf("fill claim_index: %w", err)
	}
	return nil
}

// EnsureClaimIndex rebuilds claim_index from the stored graphs when its
// signature is absent or stale, and stamps it; it reports whether it
// rebuilt. dpkms serve calls it at start (ADR-070 reindex_auto).
func (d *Driver) EnsureClaimIndex(ctx context.Context) (bool, error) {
	return claimindex.Ensure(ctx, d.db, indexsig.DialectSQLite, claimindex.PlainGraph, false)
}

var _ storage.ClaimCandidateStore = (*ObjectStore)(nil)

// ClaimsByEntity implements storage.ClaimCandidateStore.
func (s *ObjectStore) ClaimsByEntity(ctx context.Context, entities []string, excludeObject string, limit int) ([]storage.ClaimRef, error) {
	if s.scope != nil {
		return nil, storage.ErrRestrictedViewer
	}
	if len(entities) == 0 || limit <= 0 {
		return nil, nil
	}
	in := strings.TrimSuffix(strings.Repeat("?,", len(entities)), ",")
	args := make([]any, 0, 2*len(entities)+2)
	for range 2 {
		for _, e := range entities {
			args = append(args, e)
		}
	}
	args = append(args, excludeObject, limit)
	// #nosec G202 -- in is a run of ? placeholders; values are bound.
	rows, err := s.db.QueryContext(ctx, `SELECT ci.claim_id, ci.object_id
		FROM claim_index ci JOIN objects o ON o.id = ci.object_id
		WHERE o.status = 'active' AND ci.entity_slug <> ''
		  AND ci.entity_slug IN (SELECT slug FROM entities WHERE slug IN (`+in+`) OR merged_into IN (`+in+`))
		  AND ci.object_id <> ?
		GROUP BY ci.claim_id, ci.object_id
		ORDER BY MAX(o.created_at) DESC, ci.claim_id
		LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("claims by entity: %w", err)
	}
	defer rows.Close()
	var out []storage.ClaimRef
	for rows.Next() {
		var r storage.ClaimRef
		if err := rows.Scan(&r.ClaimID, &r.ObjectID); err != nil {
			return nil, fmt.Errorf("claims by entity: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
