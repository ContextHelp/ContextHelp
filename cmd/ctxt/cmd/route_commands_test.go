package cmd

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
)

// Every route row that names a ctxt command names one that exists in the
// cobra tree, by its full path (ADR-093 §2). Reachability (TestMain)
// then proves the command reaches the route.
func TestRouteCommandsExist(t *testing.T) {
	routes := dpkmstest.CommandRoutes("ctxt")
	if len(routes) == 0 {
		t.Fatal("no route names a ctxt command")
	}
	keys := make([]string, 0, len(routes))
	for k := range routes {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		path := routes[key]
		c, rest, err := rootCmd.Find(strings.Fields(path))
		if err != nil || len(rest) > 0 || c == rootCmd || c.CommandPath() != rootCmd.Name()+" "+path {
			t.Errorf("%s names command %q, which is not in the ctxt command tree", key, path)
		}
	}
}

// The reachability guard only holds if CI runs this package unfiltered:
// make ci-test-unit must cover ./... with no -run filter.
func TestRouteReachabilityRunsInCI(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	recipe := regexp.MustCompile(`(?m)^ci-test-unit:.*\n((?:\t.*\n)+)`).FindStringSubmatch(string(raw))
	if recipe == nil {
		t.Fatal("Makefile has no ci-test-unit recipe")
	}
	body := recipe[1]
	if !strings.Contains(body, "go) test") && !strings.Contains(body, " test ") {
		t.Errorf("ci-test-unit does not run go test:\n%s", body)
	}
	if !strings.Contains(body, "./...") {
		t.Errorf("ci-test-unit no longer covers ./...:\n%s", body)
	}
	for _, filter := range []string{"-run", "-skip", "-list"} {
		if strings.Contains(body, filter) {
			t.Errorf("ci-test-unit filters tests with %s; the reachability guard needs the whole package:\n%s", filter, body)
		}
	}
}
