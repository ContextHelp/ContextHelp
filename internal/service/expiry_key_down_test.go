package service

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// An expiry sweep that meets objects it cannot erase while the key is
// down (a sealed set note is stored) logs one warning for the sweep with
// their count, the objects one by one at debug only, and counts each as
// an error in its result; no log line names a page.
func TestSweepExpiredKeyDownWarnsOncePerSweep(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	kp := memKeys(t)
	keyed := noteSvc(drv, kp)
	const page = "https://example.com/sweep-key-down"
	ids := []string{"kd-1", "kd-2", "kd-3"}
	for _, id := range ids {
		storeHighlight(t, drv, kp, page, id)
		require.NoError(t, drv.Objects().SetExpiry(ownerCtx(), id, time.Now().Add(-time.Hour), ""))
	}
	_, err := keyed.SetPageNote(ownerCtx(), page, "sealed", 0)
	require.NoError(t, err)

	for _, tc := range []struct {
		level     slog.Level
		wantLines int
	}{{slog.LevelInfo, 1}, {slog.LevelDebug, 1 + len(ids)}} {
		var logs bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: tc.level})))
		res, err := noteSvc(drv, downKeys{kp}).SweepExpired(ownerCtx(), time.Now(), 10)
		slog.SetDefault(prev)
		require.NoError(t, err)

		assert.Equal(t, len(ids), res.Errors, "the error count stays")
		assert.Equal(t, len(ids), res.KeyUnavailable)
		assert.Empty(t, res.DeletedIDs)
		var warns, lines int
		for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
			if !strings.Contains(line, "expiry sweep") {
				continue
			}
			lines++
			assert.NotContains(t, line, page)
			if strings.Contains(line, "level=WARN") {
				warns++
				assert.Contains(t, line, "count=3")
			}
		}
		assert.Equal(t, 1, warns, "one warning for the sweep at %s", tc.level)
		assert.Equal(t, tc.wantLines, lines, "at %s", tc.level)
	}
}
