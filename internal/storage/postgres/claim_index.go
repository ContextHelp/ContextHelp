package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/claimindex"
	"github.com/ideacrafterslabs/ctxt/internal/storage/indexsig"
)

// migrateClaimIndex creates claim_index (ADR-087 section 3), mirroring
// SQLite 073, and fills it from the claim nodes the stored graphs already
// hold. The table holds no claim text. ADR-070 bucket reindex_auto:
// derived from stored data, no model. A replay is a no-op.
func migrateClaimIndex(ctx context.Context, d *Driver) error {
	for _, stmt := range claimindex.DDLPostgres {
		if _, err := d.db.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("create claim_index: %w", err)
		}
	}
	if _, err := d.EnsureClaimIndex(ctx); err != nil {
		return fmt.Errorf("fill claim_index: %w", err)
	}
	return nil
}

// EnsureClaimIndex rebuilds claim_index from the stored graphs when its
// signature is absent or stale, and stamps it; it reports whether it
// rebuilt. A column-encrypted graph is opened with the driver's key
// provider. dpkms serve calls it at start (ADR-070 reindex_auto).
func (d *Driver) EnsureClaimIndex(ctx context.Context) (bool, error) {
	read := func(ctx context.Context, id string, raw []byte) (*storage.ObjectGraph, error) {
		plain, err := openObjectJSONColumn(ctx, d.enc.KeyProvider, id, "graph_json", raw)
		if err != nil {
			return nil, err
		}
		return claimindex.PlainGraph(ctx, id, plain)
	}
	return claimindex.Ensure(ctx, d.db, indexsig.DialectPostgres, read, d.enc.columnMode() != config.ColumnEncryptionOff)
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
	holders := make([]string, len(entities))
	args := make([]any, 0, len(entities)+2)
	for i, e := range entities {
		holders[i] = fmt.Sprintf("$%d", i+1)
		args = append(args, e)
	}
	in := strings.Join(holders, ",")
	args = append(args, excludeObject, limit)
	n := len(entities)
	// #nosec G202 -- in is a run of $N placeholders; values are bound.
	rows, err := s.db.QueryContext(ctx, `SELECT ci.claim_id, ci.object_id
		FROM claim_index ci JOIN objects o ON o.id = ci.object_id
		WHERE o.status = 'active' AND ci.entity_slug <> ''
		  AND ci.entity_slug IN (SELECT slug FROM entities WHERE slug IN (`+in+`) OR merged_into IN (`+in+`))
		  AND ci.object_id <> $`+fmt.Sprint(n+1)+`
		GROUP BY ci.claim_id, ci.object_id
		ORDER BY MAX(o.created_at) DESC, ci.claim_id
		LIMIT $`+fmt.Sprint(n+2), args...)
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
