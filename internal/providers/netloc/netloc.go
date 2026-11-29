// Package netloc judges whether a backend endpoint is on this machine or
// its private network, the one rule gating (pipeline locality) and call
// cost share.
package netloc

import (
	"net/url"

	"golang.org/x/net/http/httpproxy"
	kitllm "hop.top/kit/go/ai/llm"
)

// Local reports whether endpoint is loopback, or on the private network
// and not sent through a proxy by the environment's proxy settings, as
// llm.EndpointLocality judges by the host alone (no DNS lookup: a
// hostname is never local). An empty or unparsable endpoint is not local.
func Local(endpoint string) bool {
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
	return false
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
