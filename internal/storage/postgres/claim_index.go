package postgres

import (
	"context"
	"fmt"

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
