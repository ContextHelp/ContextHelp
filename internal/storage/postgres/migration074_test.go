//go:build integration

package postgres_test

import (
	"context"
	"testing"

	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// TestPgMigration074_HoldsKeyedPerSource mirrors SQLite 093: a version-73
// database keeps every hold's source, the active-hold key becomes
// (object, source, hold id), a second source may then hold the same
// object under the same hold id while one source still may not hold it
// twice, and replaying the migration changes nothing.
func TestPgMigration72_HoldsKeyedPerSource(t *testing.T) {
	ctx := context.Background()
	dsn, _ := freshDatabaseDSN(t)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}
	t.Cleanup(func() { drv.Close(context.Background()) })
	if err := drv.MigrateThroughForTest(ctx, 73); err != nil {
		t.Fatalf("migrate through 73: %v", err)
	}
	db := drv.DB()
	if _, err := db.ExecContext(ctx, `INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at, released_by, released_at, release_reason) VALUES
		('h-op', 'o-1', '', 'case-42', 'operator', 'review', 'operator', NOW(), '', NULL, ''),
		('h-auth', 'o-1', 'bos://core.documents/d1', 'lit-1', 'bos', 'litigation', 'bos', NOW(), '', NULL, ''),
		('h-old', 'o-1', '', 'case-42', 'bos', 'earlier', 'bos', NOW(), 'bos', NOW(), 'closed')`); err != nil {
		t.Fatalf("seed v73 holds: %v", err)
	}

	check := func(stage string) {
		t.Helper()
		for id, want := range map[string]string{"h-op": "operator", "h-auth": "bos", "h-old": "bos"} {
			var src string
			if err := db.QueryRowContext(ctx, `SELECT source FROM object_holds WHERE id = $1`, id).Scan(&src); err != nil {
				t.Fatalf("%s: read %s: %v", stage, id, err)
			}
			if src != want {
				t.Errorf("%s: %s source = %q, want %q", stage, id, src, want)
			}
		}
		for name, want := range map[string]int{"idx_object_holds_active_key": 1, "idx_object_holds_active_pair": 0} {
			var n int
			if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_indexes WHERE indexname = $1`, name).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n != want {
				t.Errorf("%s: index %s count = %d, want %d", stage, name, n, want)
			}
		}
	}

	if err := drv.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	check("migrated")
	if err := drv.Migrate(ctx); err != nil {
		t.Fatalf("Migrate again: %v", err)
	}
	if err := drv.ReplayStatementsForTest(ctx, 74); err != nil {
		t.Fatalf("replay 74: %v", err)
	}
	check("replayed")

	if _, err := db.ExecContext(ctx, `INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
		VALUES ('h-auth-42', 'o-1', '', 'case-42', 'bos', 'litigation', 'bos', NOW())`); err != nil {
		t.Errorf("the authority cannot hold o-1 under case-42 beside the operator: %v", err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO object_holds (id, object_id, source_key, hold_id, source, reason, placed_by, placed_at)
		VALUES ('h-op-dup', 'o-1', '', 'case-42', 'operator', 'again', 'operator', NOW())`); err == nil {
		t.Error("one source holds o-1 twice under case-42: the per-source key is not unique")
	}
}
