package sqlite

import (
	"context"
	"testing"
)

// Migration 085 adds jobs.user_elements and is a no-op when run again.
func TestMigration085_AddsJobElementsIdempotent(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()
	for range 2 {
		if err := migrate085JobElements(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('jobs') WHERE name = 'user_elements'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("jobs.user_elements columns = %d, want 1", n)
	}
}
