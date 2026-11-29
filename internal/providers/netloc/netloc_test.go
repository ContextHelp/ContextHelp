package netloc

import "testing"

func TestLocal(t *testing.T) {
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		t.Setenv(k, "")
	}
	for ep, want := range map[string]bool{
		"":                            false,
		"http://127.0.0.1:8080/v1":    true,
		"http://localhost:11434":      true,
		"http://192.168.1.20:8080/v1": true,
		"https://llm.example.net/v1":  false,
		"http://100.64.0.7:8080/v1":   false,
		"not a url":                   false,
	} {
		if got := Local(ep); got != want {
			t.Errorf("Local(%q) = %v, want %v", ep, got, want)
		}
	}
	t.Setenv("HTTP_PROXY", "http://proxy.example:3128")
	if Local("http://192.168.1.20:8080/v1") {
		t.Error("private endpoint sent through a proxy counted local")
	}
	if !Local("http://127.0.0.1:8080/v1") {
		t.Error("loopback with a proxy set counted remote")
	}
}
