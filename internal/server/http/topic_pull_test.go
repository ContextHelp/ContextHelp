package http

import (
	"context"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/federation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// pullFixture is a publisher with objects in topic-a, topic-b and
// untagged, a topic-a reader and the reader's own pull key.
func pullFixture(t *testing.T, mutate func(*uiFixture)) (f *uiFixture, key string) {
	t.Helper()
	f = newUIFixture(t)
	if mutate != nil {
		mutate(f)
	}
	f.startCeremonies(config.AuthSignInInvite, config.AuthSignInLink)
	f.topicProbeSeed("topic-a", "topic-b")

	require.Equal(t, http.StatusCreated, f.createAudience(f.ops, "topic-a").StatusCode)
	resp := f.doPolicy(http.MethodPost, "/api/v1/share/policies", "name: topic-a\ndata: \"tag==topic-a\"\nfields:\n  \"*\": [title, summary, tags, created_at]\ncapabilities:\n  search: [fts]\n", withBearer(f.ops))
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))
	resp = f.do(http.MethodPost, "/api/v1/share/grants", map[string]any{"audience": "topic-a", "policy": "topic-a"}, withBearer(f.ops))
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))
	resp = f.do(http.MethodPost, "/api/v1/share/invites", map[string]any{"display_name": "Reader", "audience": "topic-a"}, withBearer(f.ops))
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))
	resp = f.redeemInvite(secretOf(t, decodeBody[linkResponse](t, resp).URL))
	require.Equal(t, http.StatusOK, resp.StatusCode, errBody(t, resp))
	cookie := sessionCookieOf(t, resp)
	resp = f.do(http.MethodPost, "/api/v1/self/keys", map[string]any{"name": "pull"}, withCookie(cookie), fromUI)
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))
	return f, decodeBody[createdKey](t, resp).Key
}

func subscriberStore(t *testing.T) storage.StorageDriver {
	t.Helper()
	drv, err := storageutil.NewDriver("sqlite", filepath.Join(t.TempDir(), "sub.db"), storageutil.NewTestBlobStore(t))
	require.NoError(t, err)
	require.NoError(t, drv.Init(context.Background()))
	t.Cleanup(func() { drv.Close(context.Background()) })
	return drv
}

func heldIDs(t *testing.T, drv storage.StorageDriver) []string {
	t.Helper()
	objs, _, err := drv.Objects().List(context.Background(), storage.ObjectFilter{Status: "all"})
	require.NoError(t, err)
	var ids []string
	for _, o := range objs {
		ids = append(ids, o.ID)
	}
	return ids
}

func newPuller(f *uiFixture, key string, dst storage.StorageDriver) *federation.PullSyncer {
	return federation.NewPullSyncer(config.FederationPullEntry{
		Name: "publisher", URL: f.origin, Key: key, Interval: time.Minute,
	}, dst)
}

// A subscriber's instance pulling with the reader's own key receives the
// topic-a object only, projected to the granted fields, marked as from
// the publisher; topic-b and untagged objects never arrive.
func TestFederationPullHoldsOnlyTheGrantedTopic(t *testing.T) {
	f, key := pullFixture(t, nil)
	dst := subscriberStore(t)

	n, err := newPuller(f, key, dst).Pull(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, []string{"obj-topic-a"}, heldIDs(t, dst))

	got, err := dst.Objects().Get(context.Background(), "obj-topic-a")
	require.NoError(t, err)
	assert.Empty(t, got.RawContent, "content is outside the granted fields")
	assert.NotContains(t, got.RawContent, "zebrafinch")
	assert.Contains(t, got.Metadata, federation.PullOriginKey)

	// Resuming pulls nothing again.
	n, err = newPuller(f, key, dst).Pull(context.Background())
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Equal(t, []string{"obj-topic-a"}, heldIDs(t, dst))
}

// The publisher's read limit surfaces as a back-off with its Retry-After,
// and a wrong key fails without storing anything.
func TestFederationPullHonoursReadLimitAndKeyChecks(t *testing.T) {
	f, key := pullFixture(t, func(f *uiFixture) { f.readLimiter = NewReadLimiter(1, 0, f.clock.now) })
	// The reader's one read per window is spent by a first pull.
	dst := subscriberStore(t)
	_, err := newPuller(f, key, dst).Pull(context.Background())
	require.NoError(t, err)

	_, err = newPuller(f, key, dst).Pull(context.Background())
	var rl *federation.RateLimitedError
	require.ErrorAs(t, err, &rl)
	assert.Positive(t, rl.RetryAfter)

	bad := subscriberStore(t)
	_, err = newPuller(f, "not-a-key", bad).Pull(context.Background())
	require.ErrorIs(t, err, federation.ErrPullUnauthorized)
	assert.Empty(t, heldIDs(t, bad))
}
