package leaktest

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// assertSuggestions checks the suggest routes: every suggested tag is one
// of the visible objects' labels with its visible count, and no
// suggested mention names a hidden entity (mentions carry the slug in
// @namespace.name form, which the slug search of AssertNoLeak misses).
func assertSuggestions(t testing.TB, f *Fixture, p Principal, route string, r Result) {
	t.Helper()
	var out struct {
		Data []struct {
			Value string `json:"value"`
			Count int    `json:"count"`
		} `json:"data"`
	}
	switch route {
	case HTTPKey(http.MethodGet, "/suggest/tags"), HTTPKey(http.MethodPost, "/suggest/tags"):
		if json.Unmarshal(r.Body, &out) != nil {
			return
		}
		visible := f.VisibleTagCounts(p)
		for _, row := range out.Data {
			if n, ok := visible[row.Value]; !ok || n != row.Count {
				t.Errorf("%s as %s: suggests tag %q (count %d); visible tags %v", route, p.Name, row.Value, row.Count, visible)
			}
		}
	case HTTPKey(http.MethodGet, "/suggest/mentions"), HTTPKey(http.MethodPost, "/suggest/mentions"):
		body := string(r.Body)
		for _, h := range f.Hidden(p) {
			if !strings.Contains(h, "/") {
				continue
			}
			if m := "@" + strings.ReplaceAll(h, "/", "."); strings.Contains(body, m) {
				t.Errorf("%s as %s: suggests hidden entity %q: %s", route, p.Name, m, excerpt(r.Body))
			}
		}
	}
}
