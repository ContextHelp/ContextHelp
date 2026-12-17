package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// everyGrantCtx is a restricted principal holding a grant of every
// built-in template.
func everyGrantCtx(t *testing.T) context.Context {
	t.Helper()
	var grants []sharing.Grant
	for i, p := range sharing.Templates() {
		grants = append(grants, sharing.Grant{ID: "g" + string(rune('a'+i)), Audience: "a", Policy: p})
	}
	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn_all", Grants: grants})
	require.NoError(t, err)
	require.False(t, v.IsUnrestricted())
	return sharing.WithViewer(context.Background(), v)
}

// Job stats answer the owner only: a restricted principal with every
// grant gets ErrOwnerOnlyStats and no field. Without a running server's
// sources the answer is not live and carries no in-memory field.
func TestJobStatsOwnerOnly(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	seedPending(t, svc, "owner", 2)

	got, err := svc.JobStats(everyGrantCtx(t))
	require.ErrorIs(t, err, ErrOwnerOnlyStats)
	assert.Equal(t, JobStats{}, got)
	_, err = svc.JobStats(principalCtx(t, "prn_a"))
	require.ErrorIs(t, err, ErrOwnerOnlyStats)

	got, err = svc.JobStats(ownerCtx())
	require.NoError(t, err)
	assert.False(t, got.Live)
	assert.Equal(t, 2, got.Jobs.Pending)
	assert.Equal(t, 2, got.Queue.Pending)
	assert.Equal(t, MaxPending, got.Queue.MaxPending)
	assert.Nil(t, got.Queue.Overloaded)
	assert.Nil(t, got.Queue.DeferredAtStart)
	assert.Nil(t, got.Window1h)
	assert.Empty(t, got.Providers)
	assert.Equal(t, currentThresholds(), got.Thresholds)
	assert.Equal(t, 600, got.Thresholds.DedupWindowS)
	assert.Equal(t, 120, got.Thresholds.PrincipalPerMin)
	assert.Equal(t, 500, got.Thresholds.MaxPending)
}

// A running server's stats count the hour: work admitted, repeats
// answered, refusals by rule, the busiest principals and hosts, its
// breakers and worker counts. An hour later the window is empty.
func TestJobStatsLiveWindow(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	breakers := providers.NewBreakers(providers.BreakersOptions{})
	t.Cleanup(breakers.Close)
	svc.SetRuntimeSources(breakers, func() jobs.RunCounters { return jobs.RunCounters{DeferredAtStart: 3, DegradedRuns: 1} })

	a := principalCtx(t, "prn_a")
	for i := 0; i < 3; i++ {
		_, err := svc.SubmitAnalyze(a, keyed(i, sameBody))
		require.NoError(t, err)
	}
	var err error
	for i, p := range []string{"prn_b", "prn_d", "prn_e", "prn_f", "prn_g"} {
		_, err = svc.EnqueueSubmission(principalCtx(t, p), distinct(i))
		require.NoError(t, err)
	}
	_, err = svc.SubmitCapture(ownerCtx(), CapturePageWire{URL: "https://news.example.com/a", Content: "a page"})
	require.NoError(t, err)
	svc.RunDegraded(&storage.Job{ID: "j"})

	// Past the principal's minute: refusals count by rule.
	c := principalCtx(t, "prn_c")
	_, refused := burst(t, PerScopePerMinute+5, "principal", func(i int) error {
		_, err := svc.EnqueueSubmission(c, distinct(100+i))
		if err == nil {
			settle(t, svc, []string{""})
		}
		return err
	})

	got, err := svc.JobStats(ownerCtx())
	require.NoError(t, err)
	require.True(t, got.Live)
	require.NotNil(t, got.Window1h)
	w := *got.Window1h
	assert.EqualValues(t, 7+PerScopePerMinute, w.Submitted, "prn_a 1 (its repeats are answered), prn_b and prn_d to prn_g 1 each, the owner's capture 1, prn_c 120")
	assert.EqualValues(t, 2, w.DedupHits)
	assert.EqualValues(t, refused, w.RateLimited)
	assert.EqualValues(t, 1, w.DegradedRuns)
	assert.Zero(t, w.Overloaded)
	require.NotNil(t, got.Queue.Overloaded)
	assert.False(t, *got.Queue.Overloaded)
	assert.EqualValues(t, 3, *got.Queue.DeferredAtStart)
	assert.EqualValues(t, 1, *got.Queue.DegradedRuns)
	require.Len(t, got.Providers, 2)
	assert.Equal(t, providers.BreakerLLM, got.Providers[0].Name)
	assert.Equal(t, providers.BreakerClosed, got.Providers[0].State)
	assert.Nil(t, got.Providers[0].OpenUntil)

	require.NotEmpty(t, got.TopPrin1h)
	assert.Equal(t, PrinCount{Principal: "prn_c", Submitted: PerScopePerMinute}, got.TopPrin1h[0])
	require.Len(t, got.TopPrin1h, topN, "seven principals submitted; the busiest five are listed")
	assert.Equal(t, []PrinCount{{"prn_c", PerScopePerMinute}, {"prn_a", 1}, {"prn_b", 1}, {"prn_d", 1}, {"prn_e", 1}}, got.TopPrin1h)
	assert.Equal(t, []HostCount{{Host: "news.example.com", Captures: 1}}, got.TopHost10m)

	clk.Advance(61 * time.Minute)
	got, err = svc.JobStats(ownerCtx())
	require.NoError(t, err)
	assert.Equal(t, WindowStats{}, *got.Window1h)
	assert.Empty(t, got.TopPrin1h)
	assert.Empty(t, got.TopHost10m)
}

// Refusals past the pending share and while overloaded count under
// their own rules.
func TestJobStatsPendingRefusals(t *testing.T) {
	clk := newAdmissionClock()
	svc := admittedService(t, clk)
	svc.SetRuntimeSources(nil, nil)
	ctx := principalCtx(t, "prn_a")
	seedPending(t, svc, "principal:prn_a", PrincipalMaxPending)
	_, err := svc.EnqueueSubmission(ctx, distinct(1))
	principalPending(t, err, PrincipalMaxPending)

	seedPending(t, svc, "owner", MaxPending-PrincipalMaxPending)
	_, err = svc.EnqueueSubmission(principalCtx(t, "prn_b"), distinct(2))
	overloaded(t, err)

	got, err := svc.JobStats(ownerCtx())
	require.NoError(t, err)
	assert.EqualValues(t, 1, got.Window1h.PrincipalPendingRefused)
	assert.EqualValues(t, 1, got.Window1h.Overloaded)
	assert.True(t, *got.Queue.Overloaded)
	assert.Equal(t, MaxPending, got.Queue.Pending)
}
