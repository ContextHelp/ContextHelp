package authors

import (
	"net/url"
	"strings"
)

// PostKey names the platform post a URL points at, independent of how the
// URL is spelled: "x:post:<id>" for a status on x.com or twitter.com (any
// of their www and mobile hosts, /<handle>/status/<id>, which covers
// /i/status/<id>, or /i/web/status/<id>), "linkedin:post:<id>" for a LinkedIn activity,
// ugcPost or share (a /posts/ slug or a feed/update urn). It returns "" for
// any other URL.
func PostKey(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case isHost(host, "x.com") || isHost(host, "twitter.com"):
		p := strings.Split(strings.Trim(u.Path, "/"), "/")
		switch {
		// Any path after the id (/photo/1, /video/2, /analytics) is the same post.
		case len(p) >= 3 && p[1] == statusSegment && isDigits(p[2]):
			return "x:post:" + p[2]
		case len(p) >= 4 && p[0] == "i" && p[1] == "web" && p[2] == statusSegment && isDigits(p[3]):
			return "x:post:" + p[3]
		}
	case isHost(host, "linkedin.com"):
		if urns := postURNs(u); len(urns) > 0 {
			// A URL naming both an activity and a ugcPost id is keyed by the
			// activity id, the one a person sees.
			pick := urns[0]
			for _, urn := range urns {
				if strings.HasPrefix(urn, "urn:li:activity:") {
					pick = urn
					break
				}
			}
			return "linkedin:post:" + pick[strings.LastIndex(pick, ":")+1:]
		}
	}
	return ""
}

// statusSegment is the path segment before a post id on x.com and
// twitter.com: /<handle>/status/<id>.
const statusSegment = "status"
