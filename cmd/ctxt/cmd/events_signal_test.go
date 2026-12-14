//go:build unix

package cmd

import (
	"bytes"
	"context"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An interrupt (Ctrl-C) while events --follow streams ends the command
// with exit 0, after what it already printed.
func TestEventsCmd_InterruptEndsCleanly(t *testing.T) {
	db := setupTestDB(t)
	f := newFakeStream(t, twoFrames, false)

	// The test holds its own subscription, so the interrupt never falls
	// through to the default action and stops the test binary.
	held := make(chan os.Signal, 1)
	signal.Notify(held, os.Interrupt)
	defer signal.Stop(held)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out := &lineStop{stop: 2, cancel: func() {
		_ = syscall.Kill(os.Getpid(), syscall.SIGINT)
	}}
	var stderr bytes.Buffer
	err := executeCommandIO(ctx, out, &stderr, "--config", db.ConfigPath, "--server", f.URL, "events", "--follow", "--format", "json")
	require.NoError(t, err, stderr.String())
	require.NoError(t, ctx.Err(), "the run ended on the interrupt, not the test's deadline")
	assert.Equal(t, []string{evIngested, evUpdated}, out.lines())
}
