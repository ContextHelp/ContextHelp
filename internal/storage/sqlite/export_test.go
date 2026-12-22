package sqlite

import (
	"context"
	"testing"
)

// OpenAtVersionForTest creates a database at path migrated only through
// version, for tests outside the package that drive an upgrade.
func OpenAtVersionForTest(t *testing.T, path string, version int) *Driver {
	t.Helper()
	return openAtVersion(t, path, version)
}

// MigrateLatestForTest migrates d through the latest version.
func (d *Driver) MigrateLatestForTest(ctx context.Context) error {
	return d.migrateThrough(ctx, latestMigrationVersion())
}
