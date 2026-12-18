package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A replay or a retry counts toward the pending share of the caller who
// asked for it: the job is stamped with that caller's scope, also when
// it was created with none (outside admission) or under another scope.
func TestRerunStampsCallerScope(t *testing.T) {
	svc := newTestService(t)
	bg := context.Background()
	now := time.Now().Truncate(time.Second)
	failedJob := func(id, principal, key string) {
		t.Helper()
		require.NoError(t, svc.store.Jobs().Create(bg, &storage.Job{
			ID: id, Type: "ingest:text", Status: storage.JobPending, Payload: "content of " + id,
			Pipeline: "text.short", Source: "cli", MaxRetries: 3, CreatedAt: now, UpdatedAt: now,
			UserPrincipal: principal, IdempotencyKey: key,
		}))
		require.NoError(t, svc.store.Jobs().Fail(bg, id, "boom"))
	}
	scopeOf := func(id string) string {
		t.Helper()
		j, err := svc.store.Jobs().Get(bg, id)
		require.NoError(t, err)
		return j.AdmissionScope
	}

	failedJob("job-unscoped", "", "")
	require.NoError(t, svc.RetryJob(ownerCtx(), "job-unscoped"))
	assert.Equal(t, "owner", scopeOf("job-unscoped"), "a retry stamps the owner's scope on a job created with none")
	assert.Equal(t, 1, pendingIn(t, svc, "owner"))

	failedJob("job-replayed", "prn_a", "key-a")
	_, err := svc.SubmitAnalyze(principalCtx(t, "prn_a"), AnalyzeRequest{Content: "again", Type: "text", Source: "cli", IdempotencyKey: "key-a"})
	require.NoError(t, err)
	assert.Equal(t, "principal:prn_a", scopeOf("job-replayed"), "a replay stamps the replaying principal's scope")
	assert.Equal(t, 1, pendingIn(t, svc, "principal:prn_a"))
}
