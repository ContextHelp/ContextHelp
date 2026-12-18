package events

import (
	"log/slog"

	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// SetupSubscriber registers the profile auto-provisioning subscriber on
// the bus and returns the func that removes it. Call after bus creation
// in serve startup. w is the instance's profile writer: it edits the
// instance config file and reloads the running config after each edit.
func SetupSubscriber(b bus.Bus, w *config.ProfileWriter, log *slog.Logger) func() {
	return NewSubscriber(w, log).Register(b)
}
