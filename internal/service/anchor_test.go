package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/expiry"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

var testAnchor = storage.QuoteAnchor{Exact: "the retry budget resets", Prefix: "shared by all requests. ", Suffix: " whenever a request"}

// A selection's anchor rides on the job to the worker.
func TestAnalyze_AnchorOnJob(t *testing.T) {
	svc, _ := jpEnv(t)
	res, err := svc.AnalyzeSubmission(ownerCtx(), AnalyzeRequest{
		Content: "the retry budget resets", Type: "text", Pipeline: "regr", Source: "https://example.com/a",
		SuppliedContent: true, Anchor: testAnchor,
	})
	require.NoError(t, err)
	job, err := svc.Queue.Get(context.Background(), res.JobID)
	require.NoError(t, err)
	assert.Equal(t, testAnchor, job.UserAnchor)
}

// An anchor outside the shape or the limits is an invalid submission and
// nothing is enqueued; so is an anchor on an encrypted capture, which
// would keep a quote of the content in clear.
func TestAnalyze_AnchorRefusals(t *testing.T) {
	for name, req := range map[string]AnalyzeRequest{
		"no exact":    {Anchor: storage.QuoteAnchor{Prefix: "p"}},
		"long exact":  {Anchor: storage.QuoteAnchor{Exact: strings.Repeat("x", storage.MaxAnchorExactBytes+1)}},
		"long prefix": {Anchor: storage.QuoteAnchor{Exact: "x", Prefix: strings.Repeat("p", storage.MaxAnchorContextBytes+1)}},
		"nul suffix":  {Anchor: storage.QuoteAnchor{Exact: "x", Suffix: "a\x00"}},
		"encrypt":     {Anchor: testAnchor, Encrypt: true},
		"scope":       {Anchor: testAnchor, EncryptScope: "names"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, driver := jpEnv(t)
			req.Content, req.Type, req.Pipeline, req.SuppliedContent = "selected", "text", "regr", true
			_, err := svc.AnalyzeSubmission(ownerCtx(), req)
			require.Error(t, err)
			assert.True(t, errors.Is(err, ErrInvalidSubmission), "%v", err)
			assert.Contains(t, err.Error(), "anchor")
			assert.Zero(t, jobCount(t, driver))
		})
	}
}

// The worker stores the anchor as the object's metadata anchor; a later
// capture of the same quote reinforces the object and its anchor
// replaces the stored one.
func TestWorker_AnchorLandsOnObject(t *testing.T) {
	svc, driver := jpEnv(t)
	got := jpRun(t, svc, driver, &storage.Job{ID: "j-anchor-1", Payload: "an anchored quote", Source: "https://example.com/a", UserAnchor: testAnchor}, false)
	require.Equal(t, storage.JobCompleted, got.Status, "job error: %s", got.Error)
	obj := regrGet(t, driver, got.ResultID)
	a, ok := storage.AnchorOf(obj.Metadata)
	require.True(t, ok, "metadata %v", obj.Metadata)
	assert.Equal(t, testAnchor, a)

	moved := storage.QuoteAnchor{Exact: testAnchor.Exact, Prefix: "edited. "}
	again := jpRun(t, svc, driver, &storage.Job{ID: "j-anchor-2", Payload: "an anchored quote", Source: "https://example.com/a", UserAnchor: moved}, false)
	require.Equal(t, storage.JobCompleted, again.Status, "job error: %s", again.Error)
	require.Equal(t, got.ResultID, again.ResultID, "the same quote reinforces")
	a, _ = storage.AnchorOf(regrGet(t, driver, got.ResultID).Metadata)
	assert.Equal(t, moved, a)
}

// A capture carrying an anchor updates what is stored: never dropped as a
// duplicate before the worker applies it.
func TestAnalyze_AnchorIsNotADroppedDuplicate(t *testing.T) {
	assert.True(t, AnalyzeRequest{Anchor: testAnchor}.updatesStored())
	assert.False(t, AnalyzeRequest{}.updatesStored())
}

// A scoped expiry redaction drops the anchor: it quotes the content as it
// was captured, which the redaction may have just removed.
func TestExpiryRedaction_DropsAnchor(t *testing.T) {
	for name, plan := range map[string]expiry.ScopePlan{
		"raw content": {RawContent: true},
		"note only":   {InboxNote: true},
	} {
		t.Run(name, func(t *testing.T) {
			obj := &storage.KnowledgeObject{RawContent: "call 555-123-4567", Metadata: map[string]any{"title": "T"}, InboxNote: "n"}
			testAnchor.SetOn(&obj.Metadata)
			_, err := applyExpiryRedaction(context.Background(), obj, "x", plan, nil)
			require.NoError(t, err)
			_, ok := storage.AnchorOf(obj.Metadata)
			assert.False(t, ok)
			assert.Equal(t, "T", obj.Metadata["title"])
		})
	}
}
