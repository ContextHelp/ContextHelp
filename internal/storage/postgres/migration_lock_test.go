//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"slices"
	"sync"
	"testing"

	pgdrv "github.com/ideacrafterslabs/ctxt/internal/storage/postgres"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// TestPostgres_Migrate_ConcurrentInitializersSerialize pins the advisory
// lock around Migrate: several initializers pointed at the same fresh
// database must serialize behind pg_advisory_lock instead of racing the
// schema_version inserts (duplicate-key on the version PK) and the catalog
// DDL (concurrent CREATE TABLE IF NOT EXISTS can still collide on
// pg_type's unique index).
func TestPostgres_Migrate_ConcurrentInitializersSerialize(t *testing.T) {
	dsn, _ := freshDatabaseDSN(t)

	const n = 6
	drivers := make([]*pgdrv.Driver, n)
	for i := range drivers {
		drv, err := pgdrv.New(dsn, storageutil.NewTestBlobStore(t))
		if err != nil {
			t.Fatalf("postgres.New(%d): %v", i, err)
		}
		t.Cleanup(func() { drv.Close(context.Background()) })
		drivers[i] = drv
	}

	start := make(chan struct{})
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range drivers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = drivers[i].Migrate(context.Background())
		}(i)
	}
	close(start)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Errorf("initializer %d: %v", i, err)
		}
	}

	// The ledger must look exactly like a single sequential Migrate wrote
	// it: every declared version once, no duplicates.
	got := ledgerVersions(t, drivers[0].DB())
	if len(got) == 0 {
		t.Fatal("schema_version ledger empty after concurrent Migrate")
	}
	if want := pgdrv.MigrationVersionsForTest(); !slices.Equal(got, want) {
		t.Errorf("ledger after concurrent Migrate %v, declared migrations %v", got, want)
	}
}

// ledgerVersions returns every schema_version row's version, in order,
// duplicates kept.
func ledgerVersions(t *testing.T, db *sql.DB) []int {
	t.Helper()
	rows, err := db.Query(`SELECT version FROM schema_version ORDER BY version`)
	if err != nil {
		t.Fatalf("read schema_version: %v", err)
	}
	defer rows.Close()
	var out []int
	for rows.Next() {
		var v int
		if err := rows.Scan(&v); err != nil {
			t.Fatalf("scan schema_version: %v", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read schema_version: %v", err)
	}
	return out
}
