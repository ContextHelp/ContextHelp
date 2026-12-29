package providers

import (
	"testing"
	"time"
)

// SetUnloadWait shortens the wait for a model to leave memory.
func SetUnloadWait(t testing.TB, d time.Duration) {
	prev := unloadWait
	unloadWait = d
	t.Cleanup(func() { unloadWait = prev })
}

// SetRecoveryClock replaces the clock of the recovery cool-down.
func SetRecoveryClock(t testing.TB, now func() time.Time) {
	prev := recoveryNow
	recoveryNow = now
	t.Cleanup(func() { recoveryNow = prev })
}
