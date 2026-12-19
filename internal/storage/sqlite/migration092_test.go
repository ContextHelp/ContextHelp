package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// TestMigration092_ObligationsTakeTheAuthorityOrigin pins the upgrade of
// a version-91 database: an obligation stored before the origin column
// came through the access protocol's mount, so it is the authority's,
// replayable under its id, and not the owner's.
func TestMigration092_ObligationsTakeTheAuthorityOrigin(t *testing.T) {
	ctx := context.Background()
	d := openAtVersion(t, filepath.Join(t.TempDir(), "v91.db"), 91)
	t.Cleanup(func() { d.Close(ctx) })

	if _, err := d.db.ExecContext(ctx, `INSERT INTO bos_obligations (id, kind, request_sha256, state, status_json, created_at, updated_at)
		VALUES ('ob-before', 'hold', 'sha-before', 'applied', '{"id":"ob-before","state":"applied"}', 1, 1)`); err != nil {
		t.Fatalf("seed v91 obligation: %v", err)
	}
	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := d.migrateThrough(ctx, latestMigrationVersion()); err != nil {
		t.Fatalf("migrate again: %v", err)
	}

	got, err := d.Obligations().Get(ctx, storage.ObligationOriginAuthority, "ob-before")
	if err != nil || got.RequestSHA256 != "sha-before" || got.State != "applied" {
		t.Fatalf("authority Get = (%+v, %v)", got, err)
	}
	if _, err := d.Obligations().Get(ctx, storage.ObligationOriginOwner, "ob-before"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("owner Get err = %v, want ErrNotFound", err)
	}
}
