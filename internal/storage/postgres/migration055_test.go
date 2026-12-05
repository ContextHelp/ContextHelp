//go:build integration

package postgres_test

import (
	"context"
	"strings"
	"testing"

	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// TestPgMigration055_Collections mirrors SQLite 074: the two tables appear
// with the designed columns, and a replay keeps their rows.
func TestPgMigration055_Collections(t *testing.T) {
	ctx := context.Background()
	dsn, _ := freshDatabaseDSN(t)
	drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
	if err != nil {
		t.Fatalf("postgres.New: %v", err)
	}
	t.Cleanup(func() { drv.Close(context.Background()) })
	if err := drv.MigrateThroughForTest(ctx, 54); err != nil {
		t.Fatalf("migrate through 54: %v", err)
	}
	db := drv.DB()
	tables := map[string]string{
		"collections":      "id profile_id kind name medium feed_id settings created_at updated_at",
		"collection_items": "collection_id object_id item_key home position added_at",
	}
	cols := func(table string) string {
		rows, err := db.QueryContext(ctx, `SELECT column_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				t.Fatal(err)
			}
			out = append(out, c)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return strings.Join(out, " ")
	}
	for table := range tables {
		if got := cols(table); got != "" {
			t.Fatalf("schema 54 already has %s (%s)", table, got)
		}
	}
	if err := drv.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	for table, want := range tables {
		if got := cols(table); got != want {
			t.Errorf("%s columns = %q, want %q", table, got, want)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO collections (id, kind, created_at, updated_at) VALUES ('c1', 'feed', NOW(), NOW())`); err != nil {
		t.Fatal(err)
	}
	if err := drv.ReplayStatementsForTest(ctx, 55); err != nil {
		t.Fatalf("replay 55: %v", err)
	}
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM collections`).Scan(&n); err != nil || n != 1 {
		t.Errorf("collections rows after the replay = %d, %v; want 1", n, err)
	}
}
