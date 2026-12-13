//go:build integration

package postgres_test

import (
	"context"
	"testing"

	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// TestPgMigration056_SourceIndex mirrors SQLite 075: a schema-55 database
// gains idx_objects_source, and a replay is a no-op.
func TestPgMigration056_SourceIndex(t *testing.T) {
	ctx := context.Background()
	dsn, _ := freshDatabaseDSN(t)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}
	t.Cleanup(func() { drv.Close(context.Background()) })
	if err := drv.MigrateThroughForTest(ctx, 55); err != nil {
		t.Fatalf("migrate through 55: %v", err)
	}
	db := drv.DB()
	count := func() int {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_indexes WHERE tablename = 'objects' AND indexname = 'idx_objects_source'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != 0 {
		t.Fatalf("schema 55 has idx_objects_source (%d)", n)
	}
	if err := drv.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if n := count(); n != 1 {
		t.Fatalf("idx_objects_source count after migrate = %d, want 1", n)
	}
	if err := drv.ReplayStatementsForTest(ctx, 56); err != nil {
		t.Fatalf("replay 56: %v", err)
	}
	if n := count(); n != 1 {
		t.Errorf("idx_objects_source count after replay = %d, want 1", n)
	}
}
