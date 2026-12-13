package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// principalCtx carries a restricted viewer for principal id.
func principalCtx(t *testing.T, id string) context.Context {
	t.Helper()
	tpl, _ := sharing.Template(sharing.TemplateColleagues)
	v, err := sharing.Compile(sharing.Input{PrincipalID: id, Grants: []sharing.Grant{{ID: "g", Audience: "a", Policy: tpl}}})
	require.NoError(t, err)
	return sharing.WithViewer(context.Background(), v)
}

// Analyze and Enqueue dedupe a restricted principal's replay to its own
// job; another principal reusing the key gets a job of its own.
func TestIdempotencyKeyScopedToPrincipal(t *testing.T) {
	for name, submit := range map[string]func(*Service, context.Context, AnalyzeRequest) (string, error){
		"analyze": (*Service).Analyze,
		"enqueue": (*Service).Enqueue,
	} {
		t.Run(name, func(t *testing.T) {
			svc := newTestService(t)
			req := AnalyzeRequest{Content: "once", Type: "text", Source: "cli", IdempotencyKey: "k", Force: true}
			alice, bob := principalCtx(t, "prn_alice"), principalCtx(t, "prn_bob")

			a1, err := submit(svc, alice, req)
			require.NoError(t, err)
			a2, err := submit(svc, alice, req)
			require.NoError(t, err)
			assert.Equal(t, a1, a2, "restricted replay must resolve to its own job")

			b1, err := submit(svc, bob, req)
			require.NoError(t, err)
			assert.NotEqual(t, a1, b1)
			o1, err := submit(svc, ownerCtx(), req)
			require.NoError(t, err)
			assert.NotEqual(t, a1, o1)
			assert.NotEqual(t, b1, o1)

			_, total, err := svc.ListJobs(ownerCtx(), storage.JobFilter{})
			require.NoError(t, err)
			assert.Equal(t, 3, total)
		})
	}
}

// A restricted caller whose principal is unresolved shares its recorded
// principal with every other such caller: its key is not stored or
// matched, so a replay enqueues anew and never fails on the index.
func TestIdempotencyKeyUnresolvedPrincipalNotDeduped(t *testing.T) {
	svc := newTestService(t)
	ctx := sharing.WithViewer(context.Background(), sharing.Viewer{})
	req := AnalyzeRequest{Content: "once", Type: "text", Source: "cli", IdempotencyKey: "k", Force: true}
	id1, err := svc.Analyze(ctx, req)
	require.NoError(t, err)
	id2, err := svc.Analyze(ctx, req)
	require.NoError(t, err)
	assert.NotEqual(t, id1, id2)
	job, err := svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), id1)
	require.NoError(t, err)
	assert.Equal(t, storage.JobPrincipalUnresolved, job.UserPrincipal)
	assert.Empty(t, job.IdempotencyKey)
}

// Supplied content stays text under its source when it is a URL, and a
// named pipeline that fetches is refused; without the flag, /analyze
// keeps promoting URL content to a url job.
func TestAnalyzeSuppliedContent(t *testing.T) {
	svc := newTestService(t)
	svc.Pipes.Upsert("url.generic", &pipeline.Pipeline{PipelineName: "url.generic"})
	const page, link = "https://example.com/a", "https://other.example/x"

	id, err := svc.Analyze(ownerCtx(), AnalyzeRequest{Content: link, Type: "text", Source: page, SuppliedContent: true})
	require.NoError(t, err)
	job, err := svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, "ingest:text", job.Type)
	assert.Equal(t, page, job.Source)
	assert.Equal(t, "text.short", job.Pipeline)

	_, err = svc.Analyze(ownerCtx(), AnalyzeRequest{Content: "body", Type: "text", Source: page, Pipeline: "url.generic", SuppliedContent: true, Force: true})
	assert.True(t, errors.Is(err, ErrPipelineContentConflict), "got %v", err)

	id, err = svc.Analyze(ownerCtx(), AnalyzeRequest{Content: link, Type: "text", Source: page, Force: true})
	require.NoError(t, err)
	job, err = svc.Store(ownerCtx()).Jobs().Get(ownerCtx(), id)
	require.NoError(t, err)
	assert.Equal(t, "ingest:url", job.Type)
	assert.Equal(t, link, job.Source)
}

// idempotency_key and source_key are bounded like the ambient ids.
func TestValidateSubmissionKeyLimits(t *testing.T) {
	over := func(n int) string { return strings.Repeat("k", n) }
	assert.ErrorIs(t, validateSubmission(AnalyzeRequest{IdempotencyKey: over(MaxAnalyzeKeyBytes + 1)}), ErrInvalidSubmission)
	assert.ErrorIs(t, validateSubmission(AnalyzeRequest{SourceKey: over(MaxAnalyzeKeyBytes + 1)}), ErrInvalidSubmission)
	assert.NoError(t, validateSubmission(AnalyzeRequest{IdempotencyKey: over(MaxAnalyzeKeyBytes), SourceKey: over(MaxAnalyzeKeyBytes)}))
}
