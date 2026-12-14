package leaktest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A focus profile is the owner's configuration. A restricted caller
// naming one on the suggest routes gets the answer it gets naming none:
// no profile term, no narrowing by the profile's mention namespaces,
// and no 400 for a name that matches no profile (which would tell it
// which names do). The owner still gets the profile.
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
	for _, p := range f.Viewers() {
		for _, c := range calls {
			t.Run(p.Name+"/"+c.method+" "+c.path, func(t *testing.T) {
				plain := do(t, p, c, "")
				require.Equal(t, http.StatusOK, plain.Status, "%s", excerpt(plain.Body))
				for _, name := range []string{SeededProfile, none} {
					r := do(t, p, c, name)
					assert.Equal(t, plain.Status, r.Status, "profile %q: %s", name, excerpt(r.Body))
					assert.JSONEq(t, string(plain.Body), string(r.Body), "profile %q changed the answer", name)
				}
			})
		}
	}

	t.Run("owner", func(t *testing.T) {
		r := do(t, f.Owner(), calls[0], SeededProfile)
		require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
		assert.Contains(t, string(r.Body), CanaryProfileTag, "the owner's profile term")
		r = do(t, f.Owner(), calls[0], none)
		assert.Equal(t, http.StatusBadRequest, r.Status, "the owner is told a profile does not exist")
	})
}
