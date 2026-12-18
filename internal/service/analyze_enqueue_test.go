package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/admission"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A submission asking for no fan-out enqueues the ":nofanout" variant
// of its ingest job type; any other the plain type.
func TestAnalyze_NoFanoutJobType(t *testing.T) {
	svc := newTestService(t)
	for noFanout, want := range map[bool]string{false: "ingest:text", true: "ingest:text:nofanout"} {
		req := distinct(map[bool]int{false: 1, true: 2}[noFanout])
		req.NoFanout = noFanout
		id, err := svc.Analyze(ownerCtx(), req)
		require.NoError(t, err)
		job, err := svc.store.Jobs().Get(context.Background(), id)
		require.NoError(t, err)
		assert.Equal(t, want, job.Type, "no fan-out %v", noFanout)
	}
}

// A submission the enqueue gate refuses fails with the refusal, named as
// an analyze error, and enqueues nothing.
func TestAnalyze_RefusedAtEnqueueNamesAnalyze(t *testing.T) {
	svc := newTestService(t)
	seedPending(t, svc, "owner", PrincipalMaxPending)
	_, err := svc.Analyze(ownerCtx(), distinct(1))
	require.Error(t, err)
	assert.True(t, admission.Refused(err), "refusal kept in the chain: %v", err)
	assert.True(t, strings.HasPrefix(err.Error(), "analyze: "), "error %q", err)
	assert.Equal(t, PrincipalMaxPending, pendingIn(t, svc, "owner"), "nothing was enqueued")
}

// raceLosingJobs is a job store on which a keyed insert loses the race
// against a concurrent replay: the replay's job lands first under the
// same idempotency key, and the insert fails as the unique index would
// fail it.
type raceLosingJobs struct {
	storage.JobStore
	winner string
}

var errKeyTaken = errors.New("idempotency key already taken")

func (r *raceLosingJobs) Create(ctx context.Context, job *storage.Job) error {
	if job.IdempotencyKey == "" || r.winner != "" {
		return r.JobStore.Create(ctx, job)
	}
	won := *job
	won.ID = "job-replay-winner"
	if err := r.JobStore.Create(ctx, &won); err != nil {
		return err
	}
	r.winner = won.ID
	return errKeyTaken
}

// A keyed submission whose insert lost the race against a concurrent
// replay answers with the job that won, as a replay; an unkeyed one
// that fails to insert returns the failure.
func TestAnalyze_LostInsertRaceAnswersWithWinner(t *testing.T) {
	svc := newTestService(t)
	racing := &raceLosingJobs{JobStore: svc.store.Jobs()}
	svc.Queue = jobs.NewQueue(racing)

	req := distinct(1)
	req.IdempotencyKey = "key-1"
	res, err := svc.AnalyzeSubmission(ownerCtx(), req)
	require.NoError(t, err)
	assert.Equal(t, "job-replay-winner", res.JobID)
	assert.True(t, res.Replayed)
}

// failingJobs is a job store whose every insert fails.
type failingJobs struct{ storage.JobStore }

func (failingJobs) Create(context.Context, *storage.Job) error { return errKeyTaken }

func TestAnalyze_InsertFailureWithoutWinnerReturned(t *testing.T) {
	svc := newTestService(t)
	svc.Queue = jobs.NewQueue(failingJobs{svc.store.Jobs()})

	req := distinct(1)
	req.IdempotencyKey = "key-1"
	_, err := svc.AnalyzeSubmission(ownerCtx(), req)
	require.ErrorIs(t, err, errKeyTaken)
}
