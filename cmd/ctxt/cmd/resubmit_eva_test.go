package cmd

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// cliEvaClock is the instant the resubmit fixtures' admission clock
// starts from.
var cliEvaClock = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

// Each capture command's --format json answer, as the owner gets it, to
// an identical request (<contract>-duplicate.cli-owner.json) and to the
// resubmits merged into the earlier capture
// (resubmit-<contract>-{wording,note,note-wording}.cli-owner.json).
// ctxt analyze and ctxt capture [source] post to the analyze route:
// their fixtures sit under the analyze contracts, capture [source]'s
// named analyze-capture. Admission runs on a clock moved one minute
// before each send, so every age in the answers is fixed whatever the
// wall clock does between sends.
func TestResubmitCLIEvaFixtures(t *testing.T) {
	contract := map[string]string{
		"analyze":           "analyze",
		"capture":           "analyze-capture",
		"capture page":      "capture-page",
		"capture selection": "capture-selection",
		"capture element":   "capture-element",
		"capture item":      "capture-item",
	}
	const (
		wording  = "Otters hold hands while they sleep."
		reworded = "Otters HOLD hands while they sleep."
	)
	hints := []string{"otters"}
	for _, c := range resubmitCommands() {
		t.Run(c.name, func(t *testing.T) {
			db := setupTestDB(t)
			var now atomic.Int64
			now.Store(cliEvaClock.Unix())
			db.Server.Stack.Service.SetAdmissionClock(func() time.Time { return time.Unix(now.Load(), 0).UTC() })
			run := func(content, note string, hints []string) string {
				t.Helper()
				now.Add(int64(time.Minute / time.Second))
				args := append(c.args(t, content, note, hints), "--server", db.Server.URL, "--format", "json")
				out, stderr, err := db.execIO(t, "", args...)
				require.NoError(t, err, out+stderr)
				// The harness sends the command's stderr (the dedup note)
				// to the captured stdout; the JSON document starts at "{".
				if i := strings.Index(out, "{"); i > 0 {
					require.Contains(t, out[:i], "note: same content as job", out)
					out = out[i:]
				}
				return out
			}
			name := contract[c.name]
			run(wording, "seen at the aquarium", hints)
			checkCLIFixture(t, name+"-duplicate.cli-owner.json", run(wording, "seen at the aquarium", hints))
			checkCLIFixture(t, "resubmit-"+name+"-wording.cli-owner.json", run(reworded, "seen at the aquarium", hints))
			checkCLIFixture(t, "resubmit-"+name+"-note.cli-owner.json", run(reworded, "they also keep a pet stone", hints))
			checkCLIFixture(t, "resubmit-"+name+"-note-wording.cli-owner.json",
				run(wording, "and they groom for hours", []string{"otters", "grooming"}))
		})
	}
}
