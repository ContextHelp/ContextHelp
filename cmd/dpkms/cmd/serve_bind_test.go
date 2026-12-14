package cmd

import (
	"errors"
	"strings"
	"testing"

	"hop.top/kit/go/console/output"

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
		host, err := serveBindHost(srv, tc.access)
		if err != nil {
			t.Fatalf("bind %q, access %s: %v", tc.bind, tc.access, err)
		}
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

// The listener guard itself refuses every interface on a private
// instance, whatever resolved the bind mode.
func TestServeBindHost_AllOnPrivateRefused(t *testing.T) {
	_, err := serveBindHost(config.ServerConfig{Bind: config.BindAll}, config.AccessPrivate)
	if err == nil || !strings.Contains(err.Error(), "server.access") {
		t.Fatalf("bind all on private: want an error naming server.access, got %v", err)
	}
}

// --bind loopback|all overrides server.bind and CH_SERVER_BIND, and is
// checked against the access class serve resolved (--public folded in),
// before any listener binds.
func TestResolveServeAccess_BindFlag(t *testing.T) {
	const publicURL = "server:\n  public_url: https://kb.example.com\n"
	cases := []struct {
		name       string
		body       string
		env        string // CH_SERVER_BIND
		flags      map[string]string
		wantAccess string
		wantHost   string
		wantErr    string // substring; "" = no error
		wantExit   int    // output.Error exit code when wantErr is set; 0 = any
	}{
		{
			name:    "--bind all on private refused naming server.access",
			flags:   map[string]string{"bind": "all"},
			wantErr: "server.access",
		},
		{
			name:       "--bind all --public with auth configured binds all",
			body:       publicURL,
			flags:      map[string]string{"bind": "all", "public": "true"},
			wantAccess: config.AccessPublic,
			wantHost:   allInterfacesHost,
		},
		{
			name:       "config bind all, --bind loopback binds loopback",
			body:       "server:\n  access: protected\n  bind: all\n  public_url: https://kb.example.com\n",
			flags:      map[string]string{"bind": "loopback"},
			wantAccess: config.AccessProtected,
			wantHost:   loopbackHost,
		},
		{
			name:       "config bind all on private, --bind loopback binds loopback",
			body:       "server:\n  bind: all\n",
			flags:      map[string]string{"bind": "loopback"},
			wantAccess: config.AccessPrivate,
			wantHost:   loopbackHost,
		},
		{
			name:       "--bind beats CH_SERVER_BIND",
			body:       publicURL,
			env:        config.BindAll,
			flags:      map[string]string{"bind": "loopback", "public": "true"},
			wantAccess: config.AccessPublic,
			wantHost:   loopbackHost,
		},
		{
			name:     "unknown --bind value is a usage error",
			flags:    map[string]string{"bind": "lan"},
			wantErr:  "--bind",
			wantExit: 2,
		},
		{
			name:     "a host address is not a bind mode",
			flags:    map[string]string{"bind": "0.0.0.0"},
			wantErr:  "--bind",
			wantExit: 2,
		},
		{
			name:       "no flag: private stays on loopback",
			wantAccess: config.AccessPrivate,
			wantHost:   loopbackHost,
		},
		{
			name:       "no flag: --public takes every interface",
			body:       publicURL,
			flags:      map[string]string{"public": "true"},
			wantAccess: config.AccessPublic,
			wantHost:   allInterfacesHost,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CH_SERVER_BIND", tc.env)
			c := loadServeConfig(t, tc.body, nil)
			resetAllFlags(serveCmd)
			t.Cleanup(func() { resetAllFlags(serveCmd) })
			for k, v := range tc.flags {
				if err := serveCmd.Flags().Set(k, v); err != nil {
					t.Fatalf("set --%s=%s: %v", k, v, err)
				}
			}
			access, host, err := resolveServeAccess(serveCmd.Flags(), c)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				if tc.wantExit != 0 {
					var oe *output.Error
					if !errors.As(err, &oe) || oe.ExitCode != tc.wantExit {
						t.Fatalf("want exit %d, got %v", tc.wantExit, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveServeAccess: %v", err)
			}
			if access != tc.wantAccess || host != tc.wantHost {
				t.Errorf("access %s, host %s; want %s, %s", access, host, tc.wantAccess, tc.wantHost)
			}
		})
	}
}

// An explicit private instance never reaches every interface through
// --public: the combination is refused naming server.access, whether
// all comes from --bind, server.bind or CH_SERVER_BIND, and no bind
// host is resolved.
func TestResolveServeAccess_PrivatePublicBindAll(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		env   string // CH_SERVER_BIND
		flags map[string]string
	}{
		{
			name:  "--bind all",
			body:  "server:\n  access: private\n",
			flags: map[string]string{"bind": "all", "public": "true"},
		},
		{
			name:  "server.bind all",
			body:  "server:\n  access: private\n  bind: all\n",
			flags: map[string]string{"public": "true"},
		},
		{
			name:  "CH_SERVER_BIND all",
			body:  "server:\n  access: private\n",
			env:   config.BindAll,
			flags: map[string]string{"public": "true"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CH_SERVER_BIND", tc.env)
			c := loadServeConfig(t, tc.body, nil)
			resetAllFlags(serveCmd)
			t.Cleanup(func() { resetAllFlags(serveCmd) })
			for k, v := range tc.flags {
				if err := serveCmd.Flags().Set(k, v); err != nil {
					t.Fatalf("set --%s=%s: %v", k, v, err)
				}
			}
			access, host, err := resolveServeAccess(serveCmd.Flags(), c)
			if err == nil || !strings.Contains(err.Error(), "server.access") {
				t.Fatalf("want an error naming server.access, got access %q host %q err %v", access, host, err)
			}
			if host != "" {
				t.Errorf("refused start resolved bind host %q", host)
			}
		})
	}
}
