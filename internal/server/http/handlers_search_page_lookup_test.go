package http

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The browser extension's known-page lookup asks for a canonical URL as
// source or as source key. Its captures post the tab URL as is with the
// canonical URL as source key, so a page captured from a URL with
// tracking keys and a fragment is counted through the key; a selection
// from it, keyed <canonical>#sel:<hash>, is not.
func TestSearch_PageLookupMatchesSourceOrSourceKey(t *testing.T) {
	ts := newTestServerBundle(t)
	defer ts.Close()

	const raw = "https://Example.com/post/?utm_source=feed&id=7#comments"
	const canonical = "https://example.com/post?id=7"

	run := func(path string, body map[string]any) string {
		t.Helper()
		code, resp := postCapture(t, ts, path, body)
		if code != http.StatusAccepted {
			t.Fatalf("%s: status %d: %v", path, code, resp)
		}
		done := runWorkerUntilDone(t, ts, resp["job_id"])
		if done.Status != storage.JobCompleted {
			t.Fatalf("%s: job %s: %s", path, done.Status, done.Error)
		}
		return done.ResultID
	}
	page := run("/api/v1/capture/page", map[string]any{
		"url": raw, "source_key": canonical, "title": "A post",
		"content": "The post body.", "pipeline": "text.short",
	})
	const selKey = canonical + "#sel:0123456789abcdef"
	sel := run("/api/v1/capture/selection", map[string]any{
		"url": raw, "source_key": selKey, "title": "A post",
		"selection": "a quote", "pipeline": "text.short",
	})

	search := func(q string) (int, []string) {
		t.Helper()
		resp, err := http.Get(ts.URL + "/api/v1/search?" + url.Values{"q": {q}, "history": {"false"}, "limit": {"5"}}.Encode())
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", q, resp.StatusCode)
		}
		var body struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			Total int `json:"total"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(body.Data))
		for _, o := range body.Data {
			ids = append(ids, o.ID)
		}
		return body.Total, ids
	}

	total, ids := search(`source=="` + canonical + `",source_key=="` + canonical + `"`)
	if total != 1 || len(ids) != 1 || ids[0] != page {
		t.Errorf("lookup: total %d, ids %v; want only the page capture %s", total, ids, page)
	}
	// The selection is stored, under its own key.
	if total, ids := search(`source_key=="` + selKey + `"`); total != 1 || ids[0] != sel {
		t.Errorf("selection by key: total %d, ids %v; want %s", total, ids, sel)
	}
	// The source term alone misses it: the capture's source is the raw URL.
	if total, _ := search(`source=="` + canonical + `"`); total != 0 {
		t.Errorf("source alone: total %d, want 0", total)
	}
}
