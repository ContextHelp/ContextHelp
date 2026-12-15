package authors

import "testing"

func TestPostKey(t *testing.T) {
	for url, want := range map[string]string{
		"https://x.com/jack/status/123":                      "x:post:123",
		"https://mobile.twitter.com/jack/status/123/photo/1": "x:post:123",
		"https://x.com/i/web/status/123/video/2":             "x:post:123",
		"https://x.com/jack":                                 "",
		"https://x.com/jack/status/abc":                      "",
		"https://example.com/jack/status/123":                "",
		// A URL naming both ids is keyed by the activity id.
		"https://www.linkedin.com/feed/update/urn:li:ugcPost:222/urn:li:activity:111": "linkedin:post:111",
		"https://www.linkedin.com/feed/update/urn:li:ugcPost:222/":                    "linkedin:post:222",
		"https://www.linkedin.com/in/jane":                                            "",
	} {
		if got := PostKey(url); got != want {
			t.Errorf("PostKey(%q) = %q, want %q", url, got, want)
		}
	}
}
