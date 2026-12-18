package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureEvery submits req once a minute for ticks minutes, as
// `ctxt capture --every 1m [--ttl ttl]` does: each tick's expires_at is
// that tick's time plus ttl, to the second. It returns the jobs made.
func captureEvery(t *testing.T, ttl time.Duration, ticks int) int {
	t.Helper()
	clk := newAdmissionClock()
	clk.Advance(3 * time.Minute) // off the 10-minute grid
	svc := admittedService(t, clk)
	ctx := ownerCtx()
	for i := 0; i < ticks; i++ {
		req := sameBody
		if ttl > 0 {
			exp := clk.Now().UTC().Add(ttl).Truncate(time.Second)
			req.ExpiresAt = &exp
		}
		_, err := svc.SubmitAnalyze(ctx, req)
		require.NoError(t, err)
		clk.Advance(time.Minute)
	}
	return jobTotal(t, svc)
}

// A capture loop with a relative expiry dedups like one without: its
// expires_at moves with every tick, but the key rounds it down to the
// dedup window, so the loop runs at most once more (the first window,
// cut short by the grid) than the same loop with no expiry.
func TestDedupCaptureEveryWithTTL(t *testing.T) {
	const ticks = 30
	plain := captureEvery(t, 0, ticks)
	assert.Equal(t, 3, plain, "no expiry: one job per dedup window")
	withTTL := captureEvery(t, 7*24*time.Hour, ticks)
	assert.LessOrEqual(t, withTTL, plain+1, "--ttl 7d: at most one more job than without")
	short := captureEvery(t, 30*time.Minute, ticks)
	assert.LessOrEqual(t, short, plain+1, "--ttl 30m: at most one more job than without")
}
