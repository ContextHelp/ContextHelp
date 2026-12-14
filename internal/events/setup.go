package events

import (
	"log/slog"

	"hop.top/kit/go/runtime/bus"
)

// SetupSubscriber registers the profile auto-provisioning subscriber on
// the bus and returns the func that removes it. Call after bus creation
// in serve startup. cfgPath is the instance config file the profile
// entries are edited in; reload reloads the running config after each
// edit.
func SetupSubscriber(b bus.Bus, cfgPath string, reload func() error, log *slog.Logger) func() {
	return NewSubscriber(cfgPath, reload, log).Register(b)
}
