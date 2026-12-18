package storage_test

import (
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The object writes splice MaskedPIIColumnList into their SQL as a
// constant; it must name exactly MaskedPIIColumns, in order, or a new
// PII category would be left out of every insert and update.
func TestMaskedPIIColumnList_NamesEveryMaskedPIIColumn(t *testing.T) {
	want := strings.Join(storage.MaskedPIIColumns(), ", ")
	if storage.MaskedPIIColumnList != want {
		t.Fatalf("MaskedPIIColumnList = %q, want %q", storage.MaskedPIIColumnList, want)
	}
}
