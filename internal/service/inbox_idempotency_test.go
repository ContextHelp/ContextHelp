package service

import (
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Concurrent posts of one keyed note store exactly one, and no caller is
// answered with another: a caller that lost the race is answered the
// surviving note, or an error it retries.
func TestCaptureToInboxConcurrentReplay(t *testing.T) {
	svc := newTestService(t)
	req := InboxCaptureRequest{Content: "raced", IdempotencyKey: "race"}
	const n = 8
	ids := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			obj, err := svc.CaptureToInbox(ownerCtx(), req)
			errs[i] = err
			if err == nil {
				ids[i] = obj.ID
			}
		}()
	}
	wg.Wait()
	var won string
	for i := range n {
		if errs[i] != nil {
			continue
		}
		if won == "" {
			won = ids[i]
		}
		assert.Equal(t, won, ids[i])
	}
	assert.NotEmpty(t, won, "no caller succeeded: %v", errs)
	_, total, err := svc.ListInbox(ownerCtx(), InboxFilter{Limit: 100})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
}

// A replay answers the note as stored now: triaged or discarded since,
// it is still the answer. A note deleted since cannot be answered, and
// is not stored again: the key conflicts.
func TestCaptureToInboxReplayAfterChange(t *testing.T) {
	svc := newTestService(t)
	req := InboxCaptureRequest{Content: "kept", IdempotencyKey: "k"}
	first, err := svc.CaptureToInbox(ownerCtx(), req)
	require.NoError(t, err)

	require.NoError(t, svc.DiscardInbox(ownerCtx(), first.ID))
	again, err := svc.CaptureToInbox(ownerCtx(), req)
	require.NoError(t, err)
	assert.Equal(t, first.ID, again.ID)
	assert.Equal(t, "discarded", again.Status)

	require.NoError(t, svc.Store(ownerCtx()).Objects().Delete(ownerCtx(), first.ID))
	_, err = svc.CaptureToInbox(ownerCtx(), req)
	assert.True(t, errors.Is(err, ErrIdempotencyKeyConflict), "got %v", err)
}
