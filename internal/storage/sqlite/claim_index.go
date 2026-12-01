package sqlite

import (
	"context"
	"fmt"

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
