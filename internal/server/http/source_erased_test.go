package http

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A capture of a source erased for good answers 410 source_erased on
// every route that takes one, and leaves no job holding its text.
func TestCaptureOfErasedSourceIs410(t *testing.T) {
	const key = "https://example.com/erased"
	for name, c := range map[string]struct {
		path string
		body map[string]any
	}{
		"analyze":           {"/api/v1/analyze", map[string]any{"content": "private text", "source_key": key}},
		"analyze raw":       {"/api/v1/analyze", map[string]any{"content": "private text", "source_key": key, "raw": true}},
		"capture page":      {"/api/v1/capture/page", map[string]any{"url": key, "source_key": key, "content": "private text"}},
		"capture selection": {"/api/v1/capture/selection", map[string]any{"url": key, "source_key": key, "selection": "private text"}},
		"capture item": {"/api/v1/capture/item", map[string]any{"content": "private text", "source": key,
			"list": map[string]any{"url": "https://example.com/search?q=private", "query": "private"}}},
		"pipeline enqueue": {"/api/v1/pipelines/enqueue", map[string]any{"content": "private text", "source_key": key, "pipeline": "text.short"}},
	} {
		t.Run(name, func(t *testing.T) {
			ts := newTestServerBundle(t)
			defer ts.Close()
			drv := ts.svc.Store(ownerCtx())
			require.NoError(t, drv.Tombstones().Put(ownerCtx(), &storage.ErasureTombstone{SourceKey: key, Source: "test"}))

			status, env := postAnalyzeBody(t, ts.URL, c.path, c.body)
			assert.Equal(t, http.StatusGone, status)
			assert.Equal(t, "source_erased", env.Error.Code)

			_, total, err := drv.Jobs().List(ownerCtx(), storage.JobFilter{})
			require.NoError(t, err)
			assert.Zero(t, total, "a refused capture leaves no job")
			_, total, err = drv.Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll})
			require.NoError(t, err)
			assert.Zero(t, total, "nor an object, an item's list included")
		})
	}
}
