package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitconfig "hop.top/kit/go/core/config"
)

func TestLocalHostsLoad(t *testing.T) {
	cfg, err := loadFromYAML(t, "providers:\n  local_hosts:\n    - ollama\n    - GPU.LAN.\n    - .lan\n")
	require.NoError(t, err)
	// stored normalized: lower case, no trailing dot
	assert.Equal(t, []string{"ollama", "gpu.lan", ".lan"}, cfg.Providers.LocalHosts)

	cfg, err = loadFromYAML(t, "storage:\n  type: sqlite\n")
	require.NoError(t, err)
	assert.Empty(t, cfg.Providers.LocalHosts)
}

// -c sets the list as it sets any other providers key: a YAML flow list.
func TestLocalHostsFromConfigArg(t *testing.T) {
	t.Setenv(EnvConfigPath, filepath.Join(t.TempDir(), "none.yaml"))
	_, overrides, err := kitconfig.ParseConfigArgs([]string{"providers.local_hosts=[ollama, .lan]"})
	require.NoError(t, err)
	cfg, err := LoadWithOverrides("ctxt", "", nil, overrides)
	require.NoError(t, err)
	assert.Equal(t, []string{"ollama", ".lan"}, cfg.Providers.LocalHosts)

	_, overrides, err = kitconfig.ParseConfigArgs([]string{"providers.local_hosts=[ollama:11434]"})
	require.NoError(t, err)
	_, err = LoadWithOverrides("ctxt", "", nil, overrides)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "providers.local_hosts[0]")
}

// An IP, a URL, a port or a wildcard is refused at load, naming the entry.
func TestLocalHostsMalformedRejected(t *testing.T) {
	for entry, want := range map[string]string{
		"192.168.1.20":        "IP address",
		"\"::1\"":             "IP address",
		"http://ollama:11434": "URL",
		"ollama:11434":        "a port",
		"\"*.lan\"":           "not a host name character",
		"\"\"":                "empty",
		".":                   "empty label",
		".com":                "public suffix",
		"com":                 "public suffix",
		"\"co.uk\"":           "public suffix",
		"10.1":                "all digits",
		".8":                  "all digits",
	} {
		_, err := loadFromYAML(t, "providers:\n  local_hosts:\n    - ollama\n    - "+entry+"\n")
		require.Error(t, err, entry)
		assert.Contains(t, err.Error(), "providers.local_hosts[1]", entry)
		assert.Contains(t, err.Error(), want, entry)
	}
}

// The list survives WriteBack and loads back as written (normalized).
func TestLocalHostsWriteBackRoundTrip(t *testing.T) {
	cfg, err := loadFromYAML(t, "providers:\n  local_hosts:\n    - ollama\n    - .lan\n    - home.arpa\n")
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "out.yaml")
	require.NoError(t, WriteBack(cfg, path))
	back, err := loadFromYAML(t, mustRead(t, path))
	require.NoError(t, err)
	assert.Equal(t, []string{"ollama", ".lan", "home.arpa"}, back.Providers.LocalHosts)
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}
