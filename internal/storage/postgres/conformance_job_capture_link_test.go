//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_JobCaptureLink runs the job capture link contract
// against a fresh Postgres database.
func TestConformance_JobCaptureLink(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.JobCaptureLinkConformance(t, drv)
}
