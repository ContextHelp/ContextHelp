//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// TestPgMigration073_ObligationsTakeTheAuthorityOrigin migrates a
// schema-72 database holding an obligation stored before the origin
// column: it came through the access protocol's mount, so after the
// upgrade (run twice) it is the authority's, readable under its id, and
// not the owner's; the owner can save an obligation under the same id
// and the authority's row is unchanged.
func TestPgMigration073_ObligationsTakeTheAuthorityOrigin(t *testing.T) {
	ctx := context.Background()
	dsn, _ := freshDatabaseDSN(t)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}
	t.Cleanup(func() { drv.Close(ctx) })
	if err := drv.MigrateThroughForTest(ctx, 72); err != nil {
		t.Fatalf("migrate through 72: %v", err)
	}
	if _, err := drv.DB().ExecContext(ctx, `INSERT INTO bos_obligations (id, kind, request_sha256, state, status_json, created_at, updated_at)
		VALUES ('ob-before', 'hold', 'sha-before', 'applied', '{"id":"ob-before","state":"applied"}', now(), now())`); err != nil {
		t.Fatalf("seed schema-72 obligation: %v", err)
	}

	for i := 0; i < 2; i++ {
		if err := drv.Migrate(ctx); err != nil {
			t.Fatalf("Migrate #%d: %v", i+1, err)
		}
	}

	store := drv.Obligations()
	got, err := store.Get(ctx, storage.ObligationOriginAuthority, "ob-before")
	if err != nil || got.RequestSHA256 != "sha-before" || got.State != "applied" || got.Origin != storage.ObligationOriginAuthority {
		t.Fatalf("authority Get = (%+v, %v)", got, err)
	}
	if _, err := store.Get(ctx, storage.ObligationOriginOwner, "ob-before"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("owner Get err = %v, want ErrNotFound", err)
	}

	now := time.Now().UTC()
	if err := store.Save(ctx, &storage.ObligationRecord{
		Origin: storage.ObligationOriginOwner, ID: "ob-before", Kind: "erase", RequestSHA256: "sha-owner",
		State: "accepted", StatusJSON: `{"id":"ob-before","state":"accepted"}`, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("owner Save of the same id: %v", err)
	}
	own, err := store.Get(ctx, storage.ObligationOriginOwner, "ob-before")
	if err != nil || own.RequestSHA256 != "sha-owner" || own.Kind != "erase" {
		t.Fatalf("owner Get after Save = (%+v, %v)", own, err)
	}
	again, err := store.Get(ctx, storage.ObligationOriginAuthority, "ob-before")
	if err != nil || again.RequestSHA256 != "sha-before" || again.State != "applied" || again.Kind != "hold" || again.StatusJSON != got.StatusJSON {
		t.Fatalf("authority row changed by the owner's Save: (%+v, %v)", again, err)
	}
}
