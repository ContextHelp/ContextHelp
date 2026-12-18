package sqlite

import (
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The masked PII fragments are constants so the object writes stay
// constant SQL; each must match the column list it stands for.
func TestMaskedPIIFragments_MatchTheColumns(t *testing.T) {
	cols := storage.MaskedPIIColumns()
	if want := strings.Repeat(", ?", len(cols)); maskedPIIPlaceholders != want {
		t.Errorf("maskedPIIPlaceholders = %q, want %q", maskedPIIPlaceholders, want)
	}
	if want := strings.Join(cols, " = ?, ") + " = ?"; maskedPIISets != want {
		t.Errorf("maskedPIISets = %q, want %q", maskedPIISets, want)
	}
}
