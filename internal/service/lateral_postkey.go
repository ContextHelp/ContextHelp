package service

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pagemeta/authors"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// postKey is the identity of the post a captured object holds, so one
// post captured under two object ids counts once. In order:
//
//  1. the canonical URL the capture stored, the ibr head's rel=canonical
//     link, else its og:url, else the object's source URL;
//  2. a platform post id (authors.PostKey: x/twitter status, LinkedIn
//     activity), whatever host alias or path form the URL used;
//  3. the URL normalized: host lowercased without www., m. or mobile.,
//     no scheme, default port, fragment or trailing slash, tracking
//     parameters dropped and the others sorted.
//
// An object with no URL is its own post.
func postKey(obj *storage.KnowledgeObject) string {
	raw := canonicalURL(obj)
	if raw == "" {
		return "id:" + obj.ID
	}
	if k := authors.PostKey(raw); k != "" {
		return k
	}
	return normalizedURLKey(raw)
}

// canonicalURL is the URL a captured object says it is, or its source:
// the head's rel=canonical link, else its og:url, each resolved against
// the source and used only when it is a usable address (see usableCanonical).
func canonicalURL(obj *storage.KnowledgeObject) string {
	source := strings.TrimSpace(obj.Source)
	if head, ok := obj.Metadata["ibr_head"]; ok {
		var h authors.Head
		if b, err := json.Marshal(head); err == nil && json.Unmarshal(b, &h) == nil {
			for _, l := range h.Link {
				for _, tok := range strings.Fields(strings.ToLower(l["rel"])) {
					if tok != "canonical" {
						continue
					}
					if u := usableCanonical(l["href"], source); u != "" {
						return u
					}
				}
			}
			for _, m := range h.Meta {
				name := strings.ToLower(m["property"])
				if name == "" {
					name = strings.ToLower(m["name"])
				}
				if name != "og:url" {
					continue
				}
				if u := usableCanonical(m["content"], source); u != "" {
					return u
				}
			}
		}
	}
	return source
}

// usableCanonical resolves a page's own claim about its URL against its
// source and returns it when it can be trusted as that page's identity: an
// absolute http(s) URL that is not a bare site root on a page that is not
// the root (a generic og:url naming the home page would merge every post of
// a site). Otherwise it returns "" and the caller falls through. It does
// not insist on the source's host: a short link canonicalizes to another.
func usableCanonical(href, source string) string {
	href = strings.TrimSpace(href)
	if href == "" {
		return ""
	}
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if base, err := url.Parse(source); err == nil && base.Host != "" {
		u = base.ResolveReference(u)
		if isRootPath(u.Path) && !isRootPath(base.Path) {
			return ""
		}
	}
	if (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
		return ""
	}
	return u.String()
}

func isRootPath(p string) bool { return p == "" || p == "/" }

// globalTracking are query parameters that name where a visitor came from
// on every site; utm_ and mc_ are prefixes.
var globalTracking = map[string]bool{
	"fbclid": true, "gclid": true, "igshid": true, "trk": true, "trackingid": true, "rcm": true,
}

// hostTracking are parameters that are tracking only on some sites: s and t
// are a share source and a start time on x and youtube but a forum's t is
// its topic id; r is a substack referral; ref and source mean something on
// code hosts and forums. Keys are host suffixes.
var hostTracking = map[string][]string{
	"x.com":        {"s", "t", "ref_src", "ref_url"},
	"twitter.com":  {"s", "t", "ref_src", "ref_url"},
	"youtube.com":  {"t", "si"},
	"youtu.be":     {"t", "si"},
	"substack.com": {"r"},
	"medium.com":   {"source", "ref"},
	"linkedin.com": {"original_referer"},
}

func isTrackingParam(host, name string) bool {
	n := strings.ToLower(name)
	if globalTracking[n] || strings.HasPrefix(n, "utm_") || strings.HasPrefix(n, "mc_") {
		return true
	}
	for suffix, names := range hostTracking {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			for _, t := range names {
				if n == t {
					return true
				}
			}
		}
	}
	return false
}

func normalizedURLKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	for _, p := range []string{"www.", "mobile.", "m."} {
		host = strings.TrimPrefix(host, p)
	}
	if (scheme == schemeHTTP && port == "80") || (scheme == schemeHTTPS && port == "443") {
		port = ""
	}
	var pairs []string
	for name, vals := range u.Query() {
		if isTrackingParam(host, name) {
			continue
		}
		for _, v := range vals {
			pairs = append(pairs, url.QueryEscape(name)+"="+url.QueryEscape(v))
		}
	}
	sort.Strings(pairs)
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	out := host + strings.TrimRight(u.EscapedPath(), "/")
	if len(pairs) > 0 {
		out += "?" + strings.Join(pairs, "&")
	}
	return out
}

// The URL schemes the service accepts as web addresses.
const (
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)
