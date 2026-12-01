//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_TagCounts runs the cross-driver tag count contract
// against a fresh Postgres database.
func TestConformance_TagCounts(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagCountsConformance(t, drv)
}

// TestConformance_TagSpellingCounts: one row per tag across spellings.
func TestConformance_TagSpellingCounts(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagSpellingCountsConformance(t, drv)
}
