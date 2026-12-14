package cmd

import (
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/config"
)

// HTTP and gRPC bind by access class unless server.bind says otherwise;
// the cookie bridge stays on loopback either way.
func TestServeBindHost(t *testing.T) {
	cases := []struct {
		bind, access, want string
	}{
		{"", config.AccessPrivate, "127.0.0.1"},
		{"", config.AccessProtected, "0.0.0.0"},
		{"", config.AccessPublic, "0.0.0.0"},
		{config.BindLoopback, config.AccessProtected, "127.0.0.1"},
		{config.BindLoopback, config.AccessPublic, "127.0.0.1"},
		{config.BindAll, config.AccessProtected, "0.0.0.0"},
	}
	resetAllFlags(serveCmd)
	t.Cleanup(func() { resetAllFlags(serveCmd) })
	for _, tc := range cases {
		srv := loadServerConfig(t, "", nil)
		srv.Bind = tc.bind
		host := serveBindHost(srv, tc.access)
		if host != tc.want {
			t.Errorf("bind %q, access %s: host %s, want %s", tc.bind, tc.access, host, tc.want)
		}
		for _, s := range serveListenSpecs(serveCmd.Flags(), srv, host) {
			want := tc.want
			if s.name == "cookie bridge" {
				want = loopbackHost
			}
			if s.bind != want {
				t.Errorf("bind %q, access %s: %s binds %s, want %s", tc.bind, tc.access, s.name, s.bind, want)
			}
		}
	}
}
