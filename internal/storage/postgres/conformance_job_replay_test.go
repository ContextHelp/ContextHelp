//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobReplay runs the cross-driver contract for the
// re-run of a failed job against a fresh Postgres database.
func TestConformance_JobReplay(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.JobReplayConformance(t, drv)
}
