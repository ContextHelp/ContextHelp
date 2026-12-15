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

// canonicalURL is the URL a captured object says it is, or its source.
func canonicalURL(obj *storage.KnowledgeObject) string {
	if head, ok := obj.Metadata["ibr_head"]; ok {
		var h authors.Head
		if b, err := json.Marshal(head); err == nil && json.Unmarshal(b, &h) == nil {
			for _, l := range h.Link {
				for _, tok := range strings.Fields(strings.ToLower(l["rel"])) {
					if tok == "canonical" && strings.TrimSpace(l["href"]) != "" {
						return strings.TrimSpace(l["href"])
					}
				}
			}
			for _, m := range h.Meta {
				name := strings.ToLower(m["property"])
				if name == "" {
					name = strings.ToLower(m["name"])
				}
				if name == "og:url" && strings.TrimSpace(m["content"]) != "" {
					return strings.TrimSpace(m["content"])
				}
			}
		}
	}
	return strings.TrimSpace(obj.Source)
}

// trackingParams are query parameters that name where a visitor came from,
// not what page it is; utm_ and mc_ are prefixes.
var trackingParams = map[string]bool{
	"fbclid": true, "gclid": true, "ref": true, "ref_src": true, "s": true, "t": true,
	"trk": true, "trackingid": true, "rcm": true, "si": true, "source": true, "igshid": true, "r": true,
}

func isTrackingParam(name string) bool {
	n := strings.ToLower(name)
	return trackingParams[n] || strings.HasPrefix(n, "utm_") || strings.HasPrefix(n, "mc_")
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
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	var pairs []string
	for name, vals := range u.Query() {
		if isTrackingParam(name) {
			continue
		}
		for _, v := range vals {
			pairs = append(pairs, url.QueryEscape(name)+"="+url.QueryEscape(v))
		}
	}
	sort.Strings(pairs)
	out := host + strings.TrimRight(u.EscapedPath(), "/")
	if len(pairs) > 0 {
		out += "?" + strings.Join(pairs, "&")
	}
	return out
}
