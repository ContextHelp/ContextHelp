//go:build integration

package postgres_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_TagFilter runs the cross-driver multi-tag selection
// contract against a fresh Postgres database.
func TestConformance_TagFilter(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagFilterConformance(t, drv)
}

// TestConformance_TagSpellingFilter: tag selection ignores case.
func TestConformance_TagSpellingFilter(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagSpellingFilterConformance(t, drv)
}

// TestConformance_TagSpellingReinforce: a duplicate adds no second spelling.
func TestConformance_TagSpellingReinforce(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagSpellingReinforceConformance(t, drv)
}

// TestConformance_TagSpellingLimits: spelling lookups bounded and scoped.
func TestConformance_TagSpellingLimits(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagSpellingLimitsConformance(t, drv)
}

// TestConformance_TagJoiner: an enabled joiner equals a space.
func TestConformance_TagJoiner(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagJoinerConformance(t, drv)
}

// TestConformance_TagKeyRSQL: the query language matches tags by key.
func TestConformance_TagKeyRSQL(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagKeyRSQLConformance(t, drv)
}

// TestConformance_TagKeyReconcile: a joiner change re-keys stored tags.
func TestConformance_TagKeyReconcile(t *testing.T) {
	drv, _ := freshIntegrationDriver(t)
	storagetest.TagKeyReconcileConformance(t, drv)
}
