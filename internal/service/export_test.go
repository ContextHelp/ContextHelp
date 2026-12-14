package service

import (
	"io"
	"testing"
)

// SetDBSourceHook wraps the database entry's reader during a restore,
// so a test can make the write fail part-way. Reset on cleanup.
func SetDBSourceHook(t testing.TB, hook func(io.Reader) io.Reader) {
	t.Helper()
	prev := dbSourceHook
	dbSourceHook = hook
	t.Cleanup(func() { dbSourceHook = prev })
}

// SetAnalyzeHook makes hook see every request AnalyzeSubmission
// receives. Reset on cleanup.
func SetAnalyzeHook(t testing.TB, hook func(AnalyzeRequest)) {
	t.Helper()
	prev := analyzeHook
	analyzeHook = hook
	t.Cleanup(func() { analyzeHook = prev })
}
