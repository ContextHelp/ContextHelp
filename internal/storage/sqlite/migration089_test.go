package sqlite

import (
	"context"
	"testing"
)

// Migration 089 blanks the content hash of every encrypted object (an
// unkeyed hash of its plaintext), leaves plaintext objects' alone, and
// is a no-op when run again.
func TestMigration089_BlanksEncryptedContentHashes(t *testing.T) {
	d := newTestDriver(t)
	ctx := context.Background()
	for _, row := range []struct {
		id, hash  string
		encrypted int
	}{
		{"sealed", "plainhashofsealed", 1},
		{"open", "plainhashofopen", 0},
	} {
		if _, err := d.db.ExecContext(ctx, `INSERT INTO objects (id, type, raw_content, content_hash, encrypted, created_at, updated_at)
			VALUES (?, 'text', 'x', ?, ?, '2026-08-04T12:00:00Z', '2026-08-04T12:00:00Z')`, row.id, row.hash, row.encrypted); err != nil {
			t.Fatalf("insert %s: %v", row.id, err)
		}
	}
	for range 2 {
		if err := migrate089SealedContentHash(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	hash := func(id string) string {
		t.Helper()
		var h string
		if err := d.db.QueryRowContext(ctx, `SELECT content_hash FROM objects WHERE id = ?`, id).Scan(&h); err != nil {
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
	var n int
	if err := d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'instance_keys'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("instance_keys tables = %d, want 1", n)
	}
}
