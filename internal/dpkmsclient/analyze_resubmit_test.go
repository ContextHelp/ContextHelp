package dpkmsclient_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
)

// A served resubmit answer decodes into Resubmit and Updated beside the
// earlier capture's job and object.
func TestAnalyzeSubmissionDecodesResubmit(t *testing.T) {
	srv, _ := countingServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"job_id":"j1","object_id":"o1","resubmit":"updated","updated":["inbox_note","tags"],"duplicate_age_s":40}`))
	})
	c := newClient(t, dpkmsclient.Endpoint{URL: srv.URL})
	res, err := c.AnalyzeSubmission(context.Background(), dpkmsclient.AnalyzeRequest{Content: "x"})
	require.NoError(t, err)
	assert.Equal(t, dpkmsclient.AnalyzeResult{
		JobID: "j1", ObjectID: "o1", Resubmit: "updated", Updated: []string{"inbox_note", "tags"}, DuplicateAgeS: 40,
	}, res)
	assert.Empty(t, res.Deduplicated)
}
