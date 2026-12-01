package netloc

import (
	"strings"
	"testing"
)

func clearProxy(t *testing.T) {
	t.Helper()
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		t.Setenv(k, "")
	}
}

func TestLocal(t *testing.T) {
	clearProxy(t)
	for ep, want := range map[string]bool{
		"":                            false,
		"http://127.0.0.1:8080/v1":    true,
		"http://localhost:11434":      true,
		"http://192.168.1.20:8080/v1": true,
		"https://llm.example.net/v1":  false,
		"http://100.64.0.7:8080/v1":   false,
		"http://ollama:11434":         false,
		"not a url":                   false,
	} {
		if got := Local(ep, nil); got != want {
			t.Errorf("Local(%q) = %v, want %v", ep, got, want)
		}
	}
	t.Setenv("HTTP_PROXY", "http://proxy.example:3128")
	if Local("http://192.168.1.20:8080/v1", nil) {
		t.Error("private endpoint sent through a proxy counted local")
	}
	if !Local("http://127.0.0.1:8080/v1", nil) {
		t.Error("loopback with a proxy set counted remote")
	}
}

func TestLocalDeclaredHosts(t *testing.T) {
	clearProxy(t)
	hosts := Hosts{"ollama", "GPU.Box.", ".lan"}
	for ep, want := range map[string]bool{
		"http://ollama:11434":           true,
		"http://OLLAMA:11434":           true,
		"http://ollama.:11434":          true,
		"https://gpu.box/v1":            true,
		"http://gpu.box.:8080/v1":       true,
		"http://nas.lan:11434":          true,
		"http://a.b.lan:11434":          true,
		"http://lan:11434":              false,
		"http://ollamax:11434":          false,
		"http://xollama:11434":          false,
		"http://ollama.example.com:80":  false,
		"http://evil-lan:11434":         false,
		"http://gpu.box.example.net/v1": false,
		"https://llm.example.net/v1":    false,
		"http://100.64.0.7:8080/v1":     false,
		"ollama":                        false,
	} {
		if got := Local(ep, hosts); got != want {
			t.Errorf("Local(%q, %v) = %v, want %v", ep, hosts, got, want)
		}
	}
}

// A declared host follows the private-address rule: a proxy that would
// carry the request makes it hosted, NO_PROXY exempting it keeps it local.
func TestLocalDeclaredHostViaProxy(t *testing.T) {
	clearProxy(t)
	hosts := Hosts{"ollama", ".lan"}
	t.Setenv("HTTP_PROXY", "http://proxy.example:3128")
	if Local("http://ollama:11434", hosts) {
		t.Error("declared host sent through a proxy counted local")
	}
	if Local("http://nas.lan:11434", hosts) {
		t.Error("declared suffix host sent through a proxy counted local")
	}
	t.Setenv("NO_PROXY", "ollama,.lan")
	if !Local("http://ollama:11434", hosts) {
		t.Error("declared host excluded from the proxy counted hosted")
	}
	if !Local("http://nas.lan:11434", hosts) {
		t.Error("declared suffix host excluded from the proxy counted hosted")
	}
}

func TestValidateHost(t *testing.T) {
	for _, ok := range []string{"ollama", "gpu.lan", "GPU.LAN.", ".lan", ".home.arpa", "my_box", "ollama-1", "home.arpa", "internal", ".internal", "local", ".local", "localhost", "svc.cluster.local", "host1", "1host"} {
		if err := ValidateHost(ok); err != nil {
			t.Errorf("ValidateHost(%q) = %v, want nil", ok, err)
		}
	}
	for bad, want := range map[string]string{
		"":                    "empty",
		"  ":                  "empty",
		"192.168.1.20":        "IP address",
		"8.8.8.8":             "IP address",
		"::1":                 "IP address",
		"[::1]":               "IP address",
		"http://ollama:11434": "URL",
		"ollama:11434":        "a port",
		"*.lan":               "not a host name character",
		"gpu*.lan":            "not a host name character",
		"ollama/v1":           "not a host name character",
		"gpu lan":             "not a host name character",
		".":                   "empty label",
		"..lan":               "empty label",
		"gpu..lan":            "empty label",
		"user@ollama":         "not a host name character",
		".com":                "public suffix",
		"com":                 "public suffix",
		"COM.":                "public suffix",
		".io":                 "public suffix",
		".ai":                 "public suffix",
		".co.uk":              "public suffix",
		".arpa":               "public suffix",
		".dev":                "public suffix",
		"10.1":                "all digits",
		".8":                  "all digits",
		"gpu.10":              "all digits",
		"1234":                "all digits",
	} {
		err := ValidateHost(bad)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateHost(%q) = %v, want error containing %q", bad, err, want)
		}
	}
}

// Blank entries match nothing (config load refuses them).
func TestMatchSkipsBlankEntries(t *testing.T) {
	if (Hosts{"", ".", "  "}).Match("ollama") || (Hosts{""}).Match("") {
		t.Error("a blank entry matched")
	}
}
