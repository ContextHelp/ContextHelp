package leaktest

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

// assertRelated checks POST /related: every row and the seen-before
// capture are objects p sees, no row carries a stance, which is
// owner-private and never reaches another principal, and a restricted
// principal's draft reaches no embedder.
func assertRelated(t testing.TB, f *Fixture, p Principal, route string, r Result) {
	t.Helper()
	if route != HTTPKey(http.MethodPost, "/related") {
		return
	}
	var out struct {
		Data []map[string]any `json:"data"`
		Seen *struct {
			ObjectID string `json:"object_id"`
		} `json:"seen_before"`
		Embedding string `json:"embedding"`
	}
	if json.Unmarshal(r.Body, &out) != nil {
		return
	}
	if p.Restricted() && r.Status == http.StatusOK && out.Embedding != "none" {
		t.Errorf("%s as %s: draft embedded (embedding %q)", route, p.Name, out.Embedding)
	}
	visible := f.VisibleObjects(p)
	for _, row := range out.Data {
		id, _ := row["object_id"].(string)
		if !slices.Contains(visible, id) {
			t.Errorf("%s as %s: row %q is not visible (visible %v)", route, p.Name, id, visible)
		}
		if _, ok := row["stance"]; ok {
			t.Errorf("%s as %s: row %q carries a stance", route, p.Name, id)
		}
	}
	if out.Seen != nil && !slices.Contains(visible, out.Seen.ObjectID) {
		t.Errorf("%s as %s: seen_before names %q, not visible", route, p.Name, out.Seen.ObjectID)
	}
}
