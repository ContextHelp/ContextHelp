package cmd

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"testing"

	kitconfig "hop.top/kit/go/core/config"
	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/pidfile"
)

// recordReloads keeps the instance's reload state beside its pidfile:
// watching from the start, then each outcome with a growing count, the
// reason and section paths only. Stopping removes it.
func TestRecordReloadsKeepsState(t *testing.T) {
	runDir := t.TempDir()
	b := bus.New()
	t.Cleanup(func() { _ = b.Close(context.Background()) })

	stop, err := recordReloads(runDir, applyTestPort, b)
	if err != nil {
		t.Fatal(err)
	}
	read := func() pidfile.ReloadState {
		t.Helper()
		s, err := pidfile.ReadReload(runDir, applyTestPort)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := read(); s.PID != os.Getpid() || s.Seq != 0 || s.Outcome != pidfile.ReloadWatching {
		t.Errorf("start state %+v, want watching, seq 0, own pid", s)
	}

	publish := func(topic bus.Topic, payload any) {
		t.Helper()
		if err := b.Publish(context.Background(), bus.NewEvent(topic, events.ReloadSource, payload)); err != nil {
			t.Fatal(err)
		}
	}
	publish(events.TopicDpkmsConfigReloaded, kitconfig.ReloadedPayload{Changed: []string{"profile.profiles"}})
	if s := read(); s.Seq != 1 || s.Outcome != pidfile.ReloadApplied || !slices.Equal(s.Sections, []string{"profile.profiles"}) {
		t.Errorf("after an applied reload: %+v", s)
	}
	publish(events.TopicDpkmsConfigReloadFailed, kitconfig.ReloadFailedPayload{
		Reason: kitconfig.ReloadFailReasonImmutableChanged, Offending: []string{"server.port"}, Error: "server.port: 1 -> 2",
	})
	s := read()
	if s.Seq != 2 || s.Outcome != pidfile.ReloadRefused || s.Reason != "immutable_changed" || !slices.Equal(s.Sections, []string{"server.port"}) {
		t.Errorf("after a refused reload: %+v", s)
	}

	publish(events.TopicDpkmsConfigReloadFailed, events.ReloadRefusedPayload{
		ReloadFailedPayload: kitconfig.ReloadFailedPayload{Reason: kitconfig.ReloadFailReasonValidationError},
		Rule:                "more than one default",
	})
	if s := read(); s.Seq != 3 || s.Outcome != pidfile.ReloadRefused || s.Reason != "validation_error" || s.Rule != "more than one default" {
		t.Errorf("after a refused rule: %+v", s)
	}

	stop()
	if _, err := pidfile.ReadReload(runDir, applyTestPort); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("state after stop: %v, want removed", err)
	}
}
