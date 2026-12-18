// Package jobstats prints job stats as text for ctxt job stats and
// dpkms job stats.
package jobstats

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/service"
)

// Write prints s as text.
func Write(out io.Writer, s service.JobStats) {
	j := s.Jobs
	fmt.Fprintf(out, "Jobs:       %d total, %d pending, %d running, %d completed, %d failed, %d replays\n",
		j.Total, j.Pending, j.Running, j.Completed, j.Failed, j.Replays)
	q := s.Queue
	fmt.Fprintf(out, "Queue:      %d of %d pending, %d waiting to retry", q.Pending, q.MaxPending, q.RetriesWaiting)
	if q.Overloaded != nil && *q.Overloaded {
		fmt.Fprint(out, ", OVERLOADED: new work refused")
	}
	fmt.Fprintln(out)
	if !s.Live {
		fmt.Fprintln(out, "live counters: no running server")
	} else {
		if q.DeferredAtStart != nil && q.DegradedRuns != nil {
			fmt.Fprintf(out, "Runs:       %d deferred by a provider breaker, %d completed degraded\n",
				*q.DeferredAtStart, *q.DegradedRuns)
		}
		for _, p := range s.Providers {
			line := fmt.Sprintf("Provider:   %s %s, %d trips", p.Name, p.State, p.Trips)
			if p.OpenUntil != nil {
				line += ", open until " + p.OpenUntil.Local().Format(time.TimeOnly)
			}
			fmt.Fprintln(out, line)
		}
		if w := s.Window1h; w != nil {
			fmt.Fprintf(out, "Last hour:  %d admitted, %d repeats answered (%d exact, %d updated the earlier capture), %d replays (%d deferred), %d degraded runs\n",
				w.Submitted, w.DedupHits, w.DedupHits-w.DedupUpdated, w.DedupUpdated, w.Replays, w.ReplaysDeferred, w.DegradedRuns)
			if w.AmendmentsDropped > 0 {
				fmt.Fprintf(out, "Dropped:    %d resubmit updates, the capture sealed before they were applied\n", w.AmendmentsDropped)
			}
			fmt.Fprintf(out, "Refused:    %d lookup rate, %d submission rate, %d principal queue share, %d overloaded\n",
				w.LookupLimited, w.RateLimited, w.PrincipalPendingRefused, w.Overloaded)
		}
		if len(s.TopPrin1h) > 0 {
			parts := make([]string, 0, len(s.TopPrin1h))
			for _, p := range s.TopPrin1h {
				parts = append(parts, fmt.Sprintf("%s (%d)", p.Principal, p.Submitted))
			}
			fmt.Fprintf(out, "Principals: %s\n", strings.Join(parts, ", "))
		}
		if len(s.TopHost10m) > 0 {
			parts := make([]string, 0, len(s.TopHost10m))
			for _, h := range s.TopHost10m {
				parts = append(parts, fmt.Sprintf("%s (%d)", h.Host, h.Captures))
			}
			fmt.Fprintf(out, "Hosts 10m:  %s\n", strings.Join(parts, ", "))
		}
	}
	t := s.Thresholds
	fmt.Fprintf(out, "Limits:     %d/min per principal, %d/min instance, %d pending per principal, %d pending (recovers below %d), repeats within %ds\n",
		t.PrincipalPerMin, t.InstancePerMin, t.PrincipalMaxPending, t.MaxPending, t.RecoverPending, t.DedupWindowS)
}
