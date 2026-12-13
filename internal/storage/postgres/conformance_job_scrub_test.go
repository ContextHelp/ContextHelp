//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobScrub runs the job scrub contract against a fresh
// Postgres database.
func TestConformance_JobScrub(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.JobScrubConformance(t, drv)
}
