package service

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
)

// topicRows is the payloads of the outbox rows of topic, oldest first.
func topicRows(t *testing.T, svc *Service, topic bus.Topic) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, r := range rows(t, svc) {
		if r.Topic != string(topic) {
			continue
		}
		var p map[string]any
		require.NoError(t, json.Unmarshal(r.Payload, &p))
		assert.EqualValues(t, 1, p["schema_version"], "%s payload %v", topic, p)
		out = append(out, p)
	}
	return out
}

// Dup storm: 50 identical submits record repeat_detected once, at the
// fifth dedup answer, naming the job and neither the key nor a profile.
func TestAdmissionEventRepeatDetected(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := principalCtx(t, "prn_a")
	req := sameBody
	req.Profile = "work"
	var first string
	for i := 0; i < 50; i++ {
		res, err := svc.SubmitAnalyze(ctx, keyed(i, req))
		require.NoError(t, err)
		if i == 0 {
			first = res.JobID
		}
	}
	got := topicRows(t, svc, events.TopicCaptureRepeatDetected)
	require.Len(t, got, 1)
	assert.Equal(t, map[string]any{"schema_version": float64(1), "principal": "prn_a", "job_id": first,
		"hits": float64(RepeatHitsEvent), "window_s": float64(600)}, got[0])
}

// The first refusal of a scope by a rule in 10 minutes records
// rate_limited; later ones in the window do not.
func TestAdmissionEventRateLimited(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := principalCtx(t, "prn_a")
	submit := func(i int) error {
		_, err := svc.EnqueueSubmission(ctx, distinct(i))
		if err == nil {
			settle(t, svc, []string{""}) // workers keep up: only the bucket binds
		}
		return err
	}
	burst(t, 200, "principal", submit)
	got := topicRows(t, svc, events.TopicCaptureRateLimited)
	require.Len(t, got, 1)
	assert.Equal(t, "principal", got[0]["scope"])
	assert.Equal(t, "prn_a", got[0]["principal"])
	assert.EqualValues(t, PerScopePerMinute, got[0]["limit"])
	assert.EqualValues(t, 60, got[0]["window_s"])

	clk.Advance(5 * time.Minute)
	burst(t, 200, "principal", func(i int) error { return submit(1000 + i) })
	assert.Len(t, topicRows(t, svc, events.TopicCaptureRateLimited), 1, "suppressed within 10 minutes")
	clk.Advance(5*time.Minute + time.Second)
	burst(t, 200, "principal", func(i int) error { return submit(2000 + i) })
	assert.Len(t, topicRows(t, svc, events.TopicCaptureRateLimited), 2)
}

// Overload records overloaded on entering and recovered below 400,
// once each.
func TestAdmissionEventOverload(t *testing.T) {
	svc := newTestService(t)
	c := principalCtx(t, "prn_c")
	ids := seedPending(t, svc, "", MaxPending)
	for i := 0; i < 3; i++ {
		_, err := svc.EnqueueSubmission(c, distinct(i))
		overloaded(t, err)
	}
	got := topicRows(t, svc, events.TopicQueueOverloaded)
	require.Len(t, got, 1)
	assert.EqualValues(t, MaxPending, got[0]["pending"])
	assert.EqualValues(t, MaxPending, got[0]["max_pending"])
	settle(t, svc, ids[:MaxPending-RecoverPending+1])
	_, err := svc.EnqueueSubmission(c, distinct(10))
	require.NoError(t, err)
	_, err = svc.EnqueueSubmission(c, distinct(11))
	require.NoError(t, err)
	rec := topicRows(t, svc, events.TopicQueueRecovered)
	require.Len(t, rec, 1)
	assert.EqualValues(t, RecoverPending-1, rec[0]["pending"])
}

// Three replays of an always-failing job within an hour record
// replay_repeated once; a fourth does not.
func TestAdmissionEventReplayRepeated(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := ownerCtx()
	req := distinct(1)
	req.IdempotencyKey = "k-replay"
	first, err := svc.EnqueueSubmission(ctx, req)
	require.NoError(t, err)
	for i := 0; i < 4; i++ {
		job, err := svc.store.Jobs().AcquireNext(context.Background())
		require.NoError(t, err)
		require.NoError(t, svc.store.Jobs().Fail(context.Background(), job.ID, "boom"))
		clk.Advance(10 * time.Minute)
		res, err := svc.EnqueueSubmission(ctx, req)
		require.NoError(t, err)
		require.True(t, res.Replayed)
		if i == 2 {
			got := topicRows(t, svc, events.TopicJobReplayRepeated)
			require.Len(t, got, 1)
			assert.Equal(t, first.JobID, got[0]["job_id"])
			assert.EqualValues(t, 3, got[0]["replay_count"])
			assert.EqualValues(t, 3, got[0]["replays_in_window"])
			assert.EqualValues(t, 3600, got[0]["window_s"])
		}
	}
	assert.Len(t, topicRows(t, svc, events.TopicJobReplayRepeated), 1)
}

// 301 submissions of one principal within an hour record
// principal.rate_exceeded once; 300 do not.
func TestAdmissionEventPrincipalRate(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := principalCtx(t, "prn_a")
	for i := 0; i < PrincipalSubmissionsEvent; i++ {
		_, err := svc.SubmitAnalyze(ctx, distinct(i))
		require.NoError(t, err)
		settle(t, svc, []string{""})
		clk.Advance(time.Second)
	}
	assert.Empty(t, topicRows(t, svc, events.TopicPrincipalRateExceeded))
	_, err := svc.SubmitAnalyze(ctx, distinct(PrincipalSubmissionsEvent))
	require.NoError(t, err)
	got := topicRows(t, svc, events.TopicPrincipalRateExceeded)
	require.Len(t, got, 1)
	assert.Equal(t, "prn_a", got[0]["principal"])
	assert.EqualValues(t, PrincipalSubmissionsEvent+1, got[0]["count"])
	_, err = svc.SubmitAnalyze(ctx, distinct(PrincipalSubmissionsEvent+1))
	require.NoError(t, err)
	assert.Len(t, topicRows(t, svc, events.TopicPrincipalRateExceeded), 1, "once per principal per hour")
}

// V1 is visibility, not admission: the owner, whom the admission limits
// do not refuse, is still counted. 301 owner submissions within an hour
// record principal.rate_exceeded once, with no principal ID; the owner
// and a restricted principal are counted apart.
func TestAdmissionEventPrincipalRateCountsTheOwner(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	owner, other := ownerCtx(), principalCtx(t, "prn_a")
	for i := 0; i < PrincipalSubmissionsEvent; i++ {
		_, err := svc.SubmitAnalyze(owner, distinct(i))
		require.NoError(t, err)
		_, err = svc.SubmitAnalyze(other, distinct(10_000+i))
		require.NoError(t, err)
		settle(t, svc, []string{"", ""})
		clk.Advance(time.Second)
	}
	assert.Empty(t, topicRows(t, svc, events.TopicPrincipalRateExceeded), "300 each is not past the limit")
	_, err := svc.SubmitAnalyze(owner, distinct(PrincipalSubmissionsEvent))
	require.NoError(t, err)
	got := topicRows(t, svc, events.TopicPrincipalRateExceeded)
	require.Len(t, got, 1)
	assert.Equal(t, "", got[0]["principal"], "the owner has no principal ID")
	assert.EqualValues(t, PrincipalSubmissionsEvent+1, got[0]["count"])
	_, err = svc.SubmitAnalyze(owner, distinct(PrincipalSubmissionsEvent+1))
	require.NoError(t, err)
	assert.Len(t, topicRows(t, svc, events.TopicPrincipalRateExceeded), 1, "once per hour")
}

// 101 captures from one host within 10 minutes record
// origin.rate_exceeded once, with the host and no profile, path or
// principal; 100 from each of two hosts record nothing.
func TestAdmissionEventOriginRate(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	ctx := ownerCtx()
	capture := func(host string, i int) {
		_, err := svc.SubmitCapture(ctx, CapturePageWire{URL: fmt.Sprintf("https://%s/secret/path/%d", host, i),
			Content: fmt.Sprintf("page %s %d", host, i), CaptureSubmissionWire: CaptureSubmissionWire{Profile: "work"}})
		require.NoError(t, err)
		settle(t, svc, []string{""})
		clk.Advance(time.Second)
	}
	for i := 0; i < OriginCapturesEvent; i++ {
		capture("a.example.com", i)
		capture("b.example.com", i)
	}
	assert.Empty(t, topicRows(t, svc, events.TopicOriginRateExceeded))
	capture("A.example.com", 1000)
	got := topicRows(t, svc, events.TopicOriginRateExceeded)
	require.Len(t, got, 1)
	assert.Equal(t, map[string]any{"schema_version": float64(1), "host": "a.example.com",
		"count": float64(OriginCapturesEvent + 1), "window_s": float64(600)}, got[0])
}

// A provider breaker opening and closing records circuit_opened (with
// when it may half-open) and circuit_closed.
func TestAdmissionEventCircuit(t *testing.T) {
	svc := newTestService(t)
	until := time.Date(2026, 12, 1, 12, 0, 30, 0, time.UTC)
	svc.ProviderCircuitChanged(providers.BreakerState{Name: providers.BreakerLLM, State: providers.BreakerOpen, Trips: 1, OpenUntil: until})
	svc.ProviderCircuitChanged(providers.BreakerState{Name: providers.BreakerLLM, State: providers.BreakerClosed, Trips: 1})
	opened := topicRows(t, svc, events.TopicProviderCircuitOpened)
	require.Len(t, opened, 1)
	assert.Equal(t, providers.BreakerLLM, opened[0]["provider"])
	assert.Equal(t, until.Format(time.RFC3339), opened[0]["open_until"])
	closed := topicRows(t, svc, events.TopicProviderCircuitClosed)
	require.Len(t, closed, 1)
	assert.NotContains(t, closed[0], "open_until")
}
