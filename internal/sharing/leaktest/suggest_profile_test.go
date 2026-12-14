package leaktest

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A focus profile is the owner's configuration. A restricted caller
// naming one on the suggest routes gets the answer it gets naming none:
// no profile term, no narrowing by the profile's mention namespaces,
// and no 400 for a name that matches no profile (which would tell it
// which names do). This holds for every restricted principal, the
// expired and the revoked one included: whatever status a principal
// gets without a profile (the expired one 403 on mentions, the revoked
// one 401), it gets the same with one. The owner still gets the
// profile on both forms and both kinds.
func TestSuggestIgnoresProfileForRestricted(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	type call struct{ method, path string }
	calls := []call{
		{http.MethodGet, "/suggest/tags?q=p"},
		{http.MethodGet, "/suggest/mentions?q=a"},
		{http.MethodPost, "/suggest/tags"},
		{http.MethodPost, "/suggest/mentions"},
	}
	do := func(t *testing.T, p Principal, c call, profile string) Result {
		t.Helper()
		path := c.path
		var body any
		if c.method == http.MethodPost {
			b := map[string]any{"content": suggestDraft + " " + CanaryProfileTag + " " + CanaryProfileTopic}
			if profile != "" {
				b["profile"] = profile
			}
			body = b
		} else if profile != "" {
			path += "&profile=" + profile
		}
		r, err := f.HTTP(context.Background(), p, c.method, path, body)
		require.NoError(t, err)
		return r
	}
	// plainStatus is what p gets naming no profile: a viewer is
	// answered; the expired principal still reaches tags (no rows) but
	// mentions need a grant in force; the revoked key is refused.
	plainStatus := func(p Principal, path string) int {
		switch {
		case p.Name == NameRevoked:
			return http.StatusUnauthorized
		case p.Name == NameExpired && strings.HasPrefix(path, "/suggest/mentions"):
			return http.StatusForbidden
		}
		return http.StatusOK
	}
	restricted := f.Restricted()
	names := make([]string, 0, len(restricted))
	for _, p := range restricted {
		names = append(names, p.Name)
	}
	require.Subset(t, names, []string{NameExpired, NameRevoked}, "the expired and the revoked principal are covered")
	for _, p := range restricted {
		for _, c := range calls {
			t.Run(p.Name+"/"+c.method+" "+c.path, func(t *testing.T) {
				plain := do(t, p, c, "")
				require.Equal(t, plainStatus(p, c.path), plain.Status, "%s", excerpt(plain.Body))
				for _, name := range []string{SeededProfile, none} {
					r := do(t, p, c, name)
					assert.Equal(t, plain.Status, r.Status, "profile %q: %s", name, excerpt(r.Body))
					assert.JSONEq(t, string(plain.Body), string(r.Body), "profile %q changed the answer", name)
				}
			})
		}
	}

	t.Run("owner", func(t *testing.T) {
		for _, c := range calls {
			plain := do(t, f.Owner(), c, "")
			require.Equal(t, http.StatusOK, plain.Status, "%s %s: %s", c.method, c.path, excerpt(plain.Body))
			r := do(t, f.Owner(), c, SeededProfile)
			require.Equal(t, http.StatusOK, r.Status, "%s %s: %s", c.method, c.path, excerpt(r.Body))
			if strings.HasPrefix(c.path, "/suggest/tags") {
				assert.Contains(t, string(r.Body), CanaryProfileTag, "%s %s: the owner's profile term", c.method, c.path)
				assert.NotContains(t, string(plain.Body), CanaryProfileTag, "%s %s: only the profile supplies it", c.method, c.path)
			} else {
				assert.Contains(t, string(plain.Body), "@person.", "%s %s: a person mention without the profile", c.method, c.path)
				assert.NotContains(t, string(r.Body), "@person.", "%s %s: the profile's namespaces narrow mentions", c.method, c.path)
			}
			r = do(t, f.Owner(), c, none)
			assert.Equal(t, http.StatusBadRequest, r.Status, "%s %s: the owner is told a profile does not exist", c.method, c.path)
		}
	})
}
