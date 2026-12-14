package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// server.bind loads from a config file, and CH_SERVER_BIND beats the file.
func TestLoad_ServerBind(t *testing.T) {
	clearPortEnv(t)
	t.Setenv("CH_SERVER_BIND", "")
	assert.Empty(t, loadPorts(t, "", nil).Bind, "unset by default")
	assert.Equal(t, BindLoopback, loadPorts(t, "server:\n  bind: loopback\n", nil).Bind)

	t.Setenv("CH_SERVER_BIND", BindAll)
	assert.Equal(t, BindAll, loadPorts(t, "server:\n  bind: loopback\n", nil).Bind)

	t.Setenv("CH_SERVER_BIND", "")
	s := loadPorts(t, "", map[string]any{"server": map[string]any{"bind": BindLoopback}})
	assert.Equal(t, BindLoopback, s.Bind, "-c server.bind=loopback")
}

// Unset, the bind follows the access class as before: private stays on
// loopback, protected and public take every interface. An explicit
// value wins.
func TestEffectiveBind(t *testing.T) {
	cases := []struct {
		bind, access, want string
	}{
		{"", AccessPrivate, BindLoopback},
		{"", AccessProtected, BindAll},
		{"", AccessPublic, BindAll},
		{BindLoopback, AccessPrivate, BindLoopback},
		{BindLoopback, AccessProtected, BindLoopback},
		{BindLoopback, AccessPublic, BindLoopback},
		{BindAll, AccessProtected, BindAll},
		{BindAll, AccessPublic, BindAll},
	}
	for _, tc := range cases {
		s := ServerConfig{Bind: tc.bind}
		assert.Equal(t, tc.want, s.EffectiveBind(tc.access), "bind %q, access %s", tc.bind, tc.access)
	}
}

func TestValidateServerBind(t *testing.T) {
	protected := func(c *Config) {
		c.Server.Access = AccessProtected
		c.Server.Auth.SignIn = []string{}
	}
	cases := []struct {
		name      string
		mutate    func(*Config)
		wantField string // "" = expect no errors
	}{
		{"loopback with protected access", func(c *Config) { protected(c); c.Server.Bind = BindLoopback }, ""},
		{"all with protected access", func(c *Config) { protected(c); c.Server.Bind = BindAll }, ""},
		{"loopback with public access", func(c *Config) {
			c.Server.Access = AccessPublic
			c.Server.Auth.SignIn = []string{}
			c.Server.Bind = BindLoopback
		}, ""},
		{"loopback with private access", func(c *Config) { c.Server.Bind = BindLoopback }, ""},
		{"all with private access exposes an open listener", func(c *Config) { c.Server.Bind = BindAll }, "server.bind"},
		{"all with explicit private access", func(c *Config) {
			c.Server.Access = AccessPrivate
			c.Server.Bind = BindAll
		}, "server.bind"},
		{"all with the public shorthand", func(c *Config) {
			c.Server.Public = true
			c.Server.Auth.SignIn = []string{}
			c.Server.Bind = BindAll
		}, ""},
		{"a host address is not a bind mode", func(c *Config) { protected(c); c.Server.Bind = "127.0.0.1" }, "server.bind"},
		{"unknown bind mode", func(c *Config) { protected(c); c.Server.Bind = "lan" }, "server.bind"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &Config{}
			tc.mutate(cfg)
			errs := Validate(cfg)
			if tc.wantField == "" {
				assert.Empty(t, errs)
				return
			}
			require.NotEmpty(t, errs)
			assert.Equal(t, tc.wantField, errs[0].Field)
			// serve checks the same rule before binding anything.
			assert.ErrorContains(t, cfg.ValidateAccess(), "server.bind")
		})
	}
}

// CheckBind is the one bind rule: config validation and serve (against
// the access class it resolved, --public folded in) both call it.
func TestCheckBind(t *testing.T) {
	cases := []struct {
		bind, access string
		wantErr      string // "" = allowed
	}{
		{"", AccessPrivate, ""},
		{"", AccessProtected, ""},
		{BindLoopback, AccessPrivate, ""},
		{BindLoopback, AccessPublic, ""},
		{BindAll, AccessProtected, ""},
		{BindAll, AccessPublic, ""},
		{BindAll, AccessPrivate, "server.access"},
		{"lan", AccessProtected, "unknown bind mode"},
	}
	for _, tc := range cases {
		err := CheckBind(tc.bind, tc.access)
		if tc.wantErr == "" {
			assert.NoError(t, err, "bind %q, access %s", tc.bind, tc.access)
			continue
		}
		var ve ValidationError
		require.ErrorAs(t, err, &ve, "bind %q, access %s", tc.bind, tc.access)
		assert.Equal(t, "server.bind", ve.Field)
		assert.Contains(t, ve.Message, tc.wantErr)
	}
}
