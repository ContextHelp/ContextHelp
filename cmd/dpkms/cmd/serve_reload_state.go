package cmd

import (
	"fmt"
	"os"
	"sync"

	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

// recordReloads keeps this instance's reload state beside its pidfile
// in runDir: watching from now on, then the outcome of every reload
// published on b with a growing count, so dpkms reload and dpkms
// profile read what happened. The state names section paths, the
// reason and a profile rule's fixed name only. stop unsubscribes and removes the state; it is never
// nil, even when the first write fails.
func recordReloads(runDir string, port int, b kitbus.Bus) (stop func(), err error) {
	pid := os.Getpid()
	var mu sync.Mutex
	var seq int64
	mu.Lock()
	unsub := events.OnReload(b, func(o events.ReloadOutcome) {
		mu.Lock()
		defer mu.Unlock()
		seq++
		s := pidfile.ReloadState{PID: pid, Seq: seq, Outcome: pidfile.ReloadApplied, Sections: o.Sections}
		if !o.Applied {
			s.Outcome, s.Reason, s.Rule = pidfile.ReloadRefused, o.Reason, o.Rule
		}
		if err := pidfile.WriteReload(runDir, port, s); err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not record the reload outcome: %v\n", err)
		}
	})
	err = pidfile.WriteReload(runDir, port, pidfile.ReloadState{PID: pid, Outcome: pidfile.ReloadWatching})
	mu.Unlock()
	return func() {
		unsub()
		_ = pidfile.RemoveReload(runDir, port)
	}, err
}
