package sqlite

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage/storagetest"
)

// TestConformance_SuggestFeedback runs the cross-driver suggestion
// feedback contract against a fresh SQLite database.
func TestConformance_SuggestFeedback(t *testing.T) {
	storagetest.SuggestFeedbackConformance(t, newTestDriver(t))
}
