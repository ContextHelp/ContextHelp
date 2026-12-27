package service_test

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestFindHybridCodes(t *testing.T) {
	servicetest.RunKeywordMatches(t, storageutil.NewTestDriver(t))
}

func TestFindHybridKeywordMatchesRestricted(t *testing.T) {
	servicetest.RunKeywordMatchesRestricted(t, storageutil.NewTestDriver(t))
}
