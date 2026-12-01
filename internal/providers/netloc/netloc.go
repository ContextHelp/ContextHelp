// Package netloc judges whether a backend endpoint is on this machine or
// its private network, the one rule gating (pipeline locality) and call
// cost share.
package netloc

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/http/httpproxy"
	kitllm "hop.top/kit/go/ai/llm"
)

// Hosts are the host names the operator declares local
// (providers.local_hosts): an entry matches a host of the same name,
// case-insensitively and ignoring a trailing dot; an entry with a leading
// dot (".lan") matches every name under it ("gpu.lan"), not the bare name
// ("lan"). Names are never looked up. Entries are checked by ValidateHost
// at config load; one that is not a valid entry matches nothing.
type Hosts []string

// Match reports whether host (a bare host, no port) is one of h.
func (h Hosts) Match(host string) bool {
	host = normalize(host)
	if host == "" {
		return false
	}
	for _, e := range h {
		if ValidateHost(e) != nil {
			continue
		}
		e = normalize(e)
		if host == e || (strings.HasPrefix(e, ".") && strings.HasSuffix(host, e)) {
			return true
		}
	}
	return false
}

func normalize(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}

// ValidateHost reports why entry is not a providers.local_hosts entry: a
// host name ("ollama", "gpu.lan") or a leading-dot suffix (".lan"). An IP
// address is refused (loopback and private addresses are local already, a
// public one is not made local by naming it), as are a URL, a port and any
// wildcard or pattern.
func ValidateHost(entry string) error {
	e := strings.TrimSuffix(strings.ToLower(entry), ".")
	switch {
	case strings.TrimSpace(entry) == "":
		return errors.New("empty entry (want a host name such as ollama or gpu.lan, or a suffix such as .lan)")
	case strings.Contains(entry, "://"):
		return fmt.Errorf("invalid entry %q: a URL, want a host name such as ollama or gpu.lan", entry)
	case net.ParseIP(strings.Trim(e, "[]")) != nil:
		return fmt.Errorf("invalid entry %q: an IP address, want a host name (loopback and private addresses already count as local)", entry)
	case strings.Contains(e, ":"):
		return fmt.Errorf("invalid entry %q: a port, want a host name alone (it matches every port)", entry)
	}
	name := strings.TrimPrefix(e, ".")
	for _, label := range strings.Split(name, ".") {
		if label == "" {
			return fmt.Errorf("invalid entry %q: empty label, want a host name such as gpu.lan or a suffix such as .lan", entry)
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
				return fmt.Errorf("invalid entry %q: %q is not a host name character (no URLs, ports or wildcards; a leading dot is the only suffix form)", entry, r)
			}
		}
	}
	return nil
}

// Local reports whether endpoint is loopback, or on the private network
// and not sent through a proxy by the environment's proxy settings, as
// llm.EndpointLocality judges by the host alone (no DNS lookup). A host
// given by name is local only when it is one of hosts (the operator's
// providers.local_hosts), and then, like a private address, only when no
// proxy carries the request. An empty or unparsable endpoint is not local.
func Local(endpoint string, hosts Hosts) bool {
	if endpoint == "" {
		return false
	}
	loc, err := kitllm.EndpointLocality(endpoint)
	switch {
	case err != nil:
		return false
	case loc == kitllm.LocalityLoopback:
		return true
	case loc == kitllm.LocalityPrivate:
		return !ViaProxy(endpoint)
	}
	if len(hosts) == 0 {
		return false
	}
	u, err := url.Parse(endpoint)
	if err != nil || net.ParseIP(u.Hostname()) != nil || !hosts.Match(u.Hostname()) {
		return false
	}
	return !ViaProxy(endpoint)
}

// ViaProxy reports whether a request to rawURL would go through a proxy
// under the standard environment settings, read afresh (loopback never
// does). An unparsable URL counts as proxied.
func ViaProxy(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return true
	}
	p, err := httpproxy.FromEnvironment().ProxyFunc()(u)
	return err != nil || p != nil
}
