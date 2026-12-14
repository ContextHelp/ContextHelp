package stack

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	kitbus "hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// suggestTags fetches GET /api/v1/suggest/tags?q=..&profile=.. and
// returns the suggested values.
func suggestTags(t *testing.T, st *Stack, q, profile string) []string {
	t.Helper()
	rec := httptest.NewRecorder()
	st.Router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/suggest/tags?q="+q+"&profile="+profile, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var body struct {
		Data []struct {
			Value string `json:"value"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	out := make([]string, len(body.Data))
	for i, r := range body.Data {
		out[i] = r.Value
	}
	return out
}

// A profile change reaches GET /profiles and suggest on the next
// request, through the same router and stack: no restart. The derived
// state follows: a second profile drops the implicit default, a changed
// description and vocabulary are served at once.
func TestReloadUpdatesServedProfiles(t *testing.T) {
	st, path := profileStackFile(t, map[string]config.FocusProfile{
		"p": {Description: "first", Tags: []string{"alpha"}},
	}, nil)
	router, svc := st.Router, st.Service

	got := listProfiles(t, st)
	require.Len(t, got, 1)
	assert.True(t, got[0].Default, "the only profile is the implicit default")
	assert.Equal(t, []string{"alpha"}, suggestTags(t, st, "a", "p"))

	writeProfiles(t, path, map[string]config.FocusProfile{
		"p":      {Description: "second", Tags: []string{"apex"}},
		"growth": {Description: "new"},
	})
	require.NoError(t, st.Config.Reload(st.Config.Options()))

	got = listProfiles(t, st)
	require.Len(t, got, 2)
	assert.Equal(t, "growth", got[0].Slug)
	assert.Equal(t, "second", got[1].Description)
	assert.False(t, got[0].Default || got[1].Default, "the implicit default is gone")
	assert.Equal(t, []string{"apex"}, suggestTags(t, st, "a", "p"))
	assert.Same(t, router, st.Router)
	assert.Same(t, svc, st.Service)
}

// A reload the instance refuses leaves the served profiles alone.
func TestRefusedReloadKeepsServedProfiles(t *testing.T) {
	st, path := profileStackFile(t, map[string]config.FocusProfile{"p": {Description: "first"}}, nil)
	writeProfiles(t, path, map[string]config.FocusProfile{
		"p": {Description: "x", Default: true}, "q": {Description: "y", Default: true},
	})
	require.Error(t, st.Config.Reload(st.Config.Options()))
	got := listProfiles(t, st)
	require.Len(t, got, 1)
	assert.Equal(t, "first", got[0].Description)
}

// The reload events go to the service bus only: the hub dpkms serve
// passes as the policy bus (served at /ws/bus to peers) never sees one.
// A registered profile cache is dropped once per applied change.
func TestReloadEventsStayOnServiceBus(t *testing.T) {
	hub := kitbus.New()
	t.Cleanup(func() { _ = hub.Close(context.Background()) })
	var onHub atomic.Int32
	hub.Subscribe("#", func(_ context.Context, e kitbus.Event) error {
		if e.Topic.Match(events.TopicDpkmsConfigReloadAll) || e.Topic.Match(events.TopicApsProfileAll) {
			onHub.Add(1)
		}
		return nil
	})
	st, path := profileStackFile(t, map[string]config.FocusProfile{"p": {Description: "first"}}, hub)
	var drops atomic.Int32
	st.ProfileCaches.Register(func() { drops.Add(1) })
	seen := make(chan kitbus.Event, 4)
	st.Bus.Subscribe(events.TopicDpkmsConfigReloadAll, func(_ context.Context, e kitbus.Event) error {
		seen <- e
		return nil
	})

	writeProfiles(t, path, map[string]config.FocusProfile{"p": {Description: "second"}})
	require.NoError(t, st.Config.Reload(st.Config.Options()))
	select {
	case e := <-seen:
		assert.Equal(t, events.TopicDpkmsConfigReloaded, e.Topic)
	case <-time.After(5 * time.Second):
		t.Fatal("no reload event on the service bus")
	}
	assert.Equal(t, int32(1), drops.Load())
	assert.Zero(t, onHub.Load(), "a reload event reached the hub")
}

// Without loader options the stack holds its profiles fixed: a reload
// from the aps subscriber is refused, the served profiles stay.
func TestStackWithoutOptionsHoldsProfilesFixed(t *testing.T) {
	cfg := stubProviders(&config.Config{})
	cfg.Profile.Profiles = map[string]config.FocusProfile{"p": {Description: "fixed"}}
	access, err := ResolveInboundAuth(cfg, false)
	require.NoError(t, err)
	st, err := Build(Inputs{Config: cfg, Driver: storageutil.NewTestDriver(t), Access: access, PolicyBus: kitbus.New()})
	require.NoError(t, err)
	t.Cleanup(st.Close)
	assert.Equal(t, "fixed", st.Config.Snapshot().Profile.Profiles["p"].Description)
	assert.Empty(t, st.Service.Cfg.Profile.Profiles, "the service's config copy holds no profiles")
	got := listProfiles(t, st)
	require.Len(t, got, 1)
}
