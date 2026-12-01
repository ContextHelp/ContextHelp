package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_TagFilter runs the cross-driver multi-tag selection
// contract against a fresh SQLite database.
func TestConformance_TagFilter(t *testing.T) {
	storagetest.TagFilterConformance(t, newTestDriver(t))
}

// TestConformance_TagSpellingFilter: tag selection ignores case.
func TestConformance_TagSpellingFilter(t *testing.T) {
	storagetest.TagSpellingFilterConformance(t, newTestDriver(t))
}

// TestConformance_TagSpellingReinforce: a duplicate adds no second spelling.
func TestConformance_TagSpellingReinforce(t *testing.T) {
	storagetest.TagSpellingReinforceConformance(t, newTestDriver(t))
}

// TestConformance_TagSpellingLimits: spelling lookups bounded and scoped.
func TestConformance_TagSpellingLimits(t *testing.T) {
	storagetest.TagSpellingLimitsConformance(t, newTestDriver(t))
}

// TestConformance_TagJoiner: an enabled joiner equals a space.
func TestConformance_TagJoiner(t *testing.T) {
	storagetest.TagJoinerConformance(t, newTestDriver(t))
}

// TestConformance_TagKeyRSQL: the query language matches tags by key.
func TestConformance_TagKeyRSQL(t *testing.T) {
	storagetest.TagKeyRSQLConformance(t, newTestDriver(t))
}

// TestConformance_TagKeyReconcile: a joiner change re-keys stored tags.
func TestConformance_TagKeyReconcile(t *testing.T) {
	storagetest.TagKeyReconcileConformance(t, newTestDriver(t))
}
