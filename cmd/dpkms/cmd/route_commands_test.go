package cmd

import (
	"sort"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

// Every route row that names a dpkms command names one that exists in
// the cobra tree, by its full path (ADR-093 §2). Reachability (TestMain)
// then proves the command reaches the route.
func TestRouteCommandsExist(t *testing.T) {
	routes := dpkmstest.CommandRoutes("dpkms")
	keys := make([]string, 0, len(routes))
	for k := range routes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		path := routes[key]
		c, rest, err := rootCmd.Find(strings.Fields(path))
		if err != nil || len(rest) > 0 || c == rootCmd || c.CommandPath() != rootCmd.Name()+" "+path {
			t.Errorf("%s names command %q, which is not in the dpkms command tree", key, path)
		}
	}
}
