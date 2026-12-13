package leaktest

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// A capture's attach_to tells a restricted principal nothing: attaching to
// a hidden object answers exactly as attaching to a visible one does, and
// neither enqueues a job or links anything to the hidden object. (The
// fixture's viewers hold no write scope, so both answer the scope refusal;
// a writer's attach to a hidden object is a 404, pinned in the service.)
func TestCaptureAttachToRevealsNothing(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	driver := f.Server.Driver
	before, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 100})
	require.NoError(t, err)

	for _, p := range f.Restricted() {
		answers := map[string]Result{}
		for _, target := range []string{f.ObjectID, NoteSarah} {
			r, err := f.HTTP(context.Background(), p, http.MethodPost, "/capture/selection", map[string]any{
				"url": "https://example.com/attach", "selection": "a passage", "attach_to": target,
			})
			require.NoError(t, err)
			answers[target] = r
		}
		visible, hidden := answers[f.ObjectID], answers[NoteSarah]
		assert.Equal(t, visible.Status, hidden.Status, "%s: hidden and visible attach targets answer differently", p.Name)
		assert.Equal(t, string(visible.Body), string(hidden.Body), "%s", p.Name)
		assert.GreaterOrEqual(t, hidden.Status, http.StatusBadRequest, "%s: attach to a hidden object accepted", p.Name)
	}

	after, _, err := driver.Jobs().List(context.Background(), storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	assert.Len(t, after, len(before), "a restricted attach enqueued a job")
	in, err := driver.Edges().ListTo(context.Background(), storage.EdgeEndpointObject, NoteSarah)
	require.NoError(t, err)
	for _, e := range in {
		assert.NotEqual(t, "has-part", e.EdgeType, "a part was linked to the hidden note")
	}
}
