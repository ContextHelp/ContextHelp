//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobDedupKey runs the cross-driver job content-dedup contract
// against a fresh Postgres database.
func TestConformance_JobDedupKey(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.JobDedupKeyConformance(t, drv)
}
