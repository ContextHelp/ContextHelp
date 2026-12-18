//go:build integration

package postgres_test

import (
	"context"
	"testing"

	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// TestPgMigration070_BlanksEncryptedContentHashes mirrors SQLite 089: a
// schema-67 database gains instance_keys, every encrypted object's
// content hash (an unkeyed hash of its plaintext) is blanked and a
// plaintext object's kept, and a replay is a no-op. A blanked object
// moves in the change order, to be pushed to peers again (they hold the
// same hash); a plaintext object does not.
func TestPgMigration070_BlanksEncryptedContentHashes(t *testing.T) {
	ctx := context.Background()
	dsn, _ := freshDatabaseDSN(t)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}
	t.Cleanup(func() { drv.Close(context.Background()) })
	if err := drv.MigrateThroughForTest(ctx, 67); err != nil {
		t.Fatalf("migrate through 67: %v", err)
	}
	db := drv.DB()
	for _, row := range []struct {
		id, hash  string
		encrypted bool
	}{
		{"sealed", "plainhashofsealed", true},
		{"open", "plainhashofopen", false},
	} {
		if _, err := db.ExecContext(ctx, `INSERT INTO objects (id, type, raw_content, content_hash, encrypted, created_at, updated_at)
			VALUES ($1, 'text', 'x', $2, $3, NOW(), NOW())`, row.id, row.hash, row.encrypted); err != nil {
			t.Fatalf("insert %s: %v", row.id, err)
		}
	}
	seq := func(id string) int64 {
		t.Helper()
		var n int64
		if err := db.QueryRowContext(ctx, `SELECT change_seq FROM objects WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	sealedBefore, openBefore := seq("sealed"), seq("open")
	if err := drv.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if err := drv.ReplayStatementsForTest(ctx, 70); err != nil {
		t.Fatalf("replay 70: %v", err)
	}
	hash := func(id string) string {
		t.Helper()
		var h string
		if err := db.QueryRowContext(ctx, `SELECT content_hash FROM objects WHERE id = $1`, id).Scan(&h); err != nil {
			t.Fatal(err)
		}
		return h
	}
	if got := hash("sealed"); got != "" {
		t.Errorf("encrypted object content_hash = %q, want blank", got)
	}
	if got := hash("open"); got != "plainhashofopen" {
		t.Errorf("plaintext object content_hash = %q, want it kept", got)
	}
	if got := seq("sealed"); got <= sealedBefore {
		t.Errorf("encrypted object change_seq = %d, want past %d: the blank is pushed to peers", got, sealedBefore)
	}
	if got := seq("open"); got != openBefore {
		t.Errorf("plaintext object change_seq = %d, want %d kept", got, openBefore)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_name = 'instance_keys'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("instance_keys tables = %d, want 1", n)
	}
}
