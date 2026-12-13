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

// A capture's mentions tell a restricted principal nothing about the
// entity they name. Mentioning the entity only hidden notes mention
// answers exactly as mentioning one never recorded: for a principal
// without write scope, the same refusal with nothing enqueued; for a
// writer, the same 202 (apart from its job id), leak-free, with the
// hidden entity left as it was.
func TestCaptureMentionsRevealNothing(t *testing.T) {
	captureMentionsRevealNothing(t, storageutil.NewTestDriver)
}

func captureMentionsRevealNothing(t *testing.T, newDriver driverFunc) {
	f := Start(t, newDriver(t))
	driver := f.Server.Driver
	ctx := context.Background()
	const never = "person.never-recorded"
	body := func(slug string) map[string]any {
		return map[string]any{
			"url": "https://leak.example/mentions", "selection": "a passage naming someone", "pipeline": "text.short",
			"mentions": []string{"@" + slug},
		}
	}
	secretBefore, err := driver.Entities().Get(ctx, EntitySecret)
	require.NoError(t, err)
	jobsBefore, _, err := driver.Jobs().List(ctx, storage.JobFilter{Limit: 100})
	require.NoError(t, err)

	for _, p := range f.Restricted() {
		answers := map[string]Result{}
		for _, slug := range []string{EntitySecret, never} {
			r, err := f.HTTP(ctx, p, http.MethodPost, "/capture/selection", body(slug))
			require.NoError(t, err)
			answers[slug] = r
		}
		hidden, fresh := answers[EntitySecret], answers[never]
		assert.Equal(t, fresh.Status, hidden.Status, "%s: hidden and unknown mentions answer differently", p.Name)
		assert.Equal(t, string(fresh.Body), string(hidden.Body), "%s", p.Name)
		assert.GreaterOrEqual(t, hidden.Status, http.StatusBadRequest, "%s: capture accepted without write scope", p.Name)
	}
	jobsAfter, _, err := driver.Jobs().List(ctx, storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	assert.Len(t, jobsAfter, len(jobsBefore), "a refused capture enqueued a job")

	writer := seedListWriter(t, f)
	route := HTTPKey(http.MethodPost, "/capture/selection")
	answers := map[string]Result{}
	for _, slug := range []string{EntitySecret, never} {
		r, err := f.HTTP(ctx, writer, http.MethodPost, "/capture/selection", body(slug))
		require.NoError(t, err)
		r.route = route
		AssertNoLeak(t, f, writer, route, r)
		answers[slug] = r
	}
	hidden, fresh := answers[EntitySecret], answers[never]
	assert.Equal(t, http.StatusAccepted, fresh.Status, "%s", fresh.Body)
	assert.Equal(t, fresh.Status, hidden.Status, "hidden and unknown mentions answer the writer differently")
	assert.Equal(t, withoutIDs(t, fresh.Body), withoutIDs(t, hidden.Body))
	assert.NotContains(t, string(hidden.Body), "Secret Contact")

	secretAfter, err := driver.Entities().Get(ctx, EntitySecret)
	require.NoError(t, err)
	assert.Equal(t, secretBefore, secretAfter, "a restricted mention changed the hidden entity")
}
