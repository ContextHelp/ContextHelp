package postgres

import "testing"

// The object insert and update splice constant masked PII fragments at
// fixed parameter positions; each must equal what the column list
// gives at that position, or the row's values bind to the wrong
// columns.
func TestObjectMaskedPIIFragments_MatchTheColumns(t *testing.T) {
	if want := maskedPIIPlaceholders(objectInsertMaskedPIIFrom); objectInsertMaskedPIIPlaceholders != want {
		t.Errorf("objectInsertMaskedPIIPlaceholders = %q, want %q", objectInsertMaskedPIIPlaceholders, want)
	}
	if want := maskedPIISets(objectUpdateMaskedPIIFrom); objectUpdateMaskedPIISets != want {
		t.Errorf("objectUpdateMaskedPIISets = %q, want %q", objectUpdateMaskedPIISets, want)
	}
}
