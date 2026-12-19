package federation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// fakePublisher serves GET /api/v1/objects in change order the way a
// publisher does for a viewer: the objects in rows, each with the change
// sequence of its position, pages cut by limit, a cursor in
// next_changed_after.
type fakePublisher struct {
	mu       sync.Mutex
	key      string
	rows     []storage.KnowledgeObject // row i has change seq i+1
	requests []string                  // raw queries seen
	// failWith, when set, answers every request with this status (and
	// retryAfter in Retry-After when not empty).
	failWith   int
	retryAfter string
	// failAfter fails only from the n-th request on (1-based; 0 = from the first).
	failAfter int
}

func (p *fakePublisher) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.requests = append(p.requests, r.URL.RawQuery)
		if r.URL.Path != "/api/v1/objects" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+p.key {
			http.Error(w, `{"error":{"code":"UNAUTHORIZED"}}`, http.StatusUnauthorized)
			return
		}
		if p.failWith != 0 && len(p.requests) > p.failAfter {
			if p.retryAfter != "" {
				w.Header().Set("Retry-After", p.retryAfter)
			}
			http.Error(w, `{"error":{"code":"X"}}`, p.failWith)
			return
		}
		after, err := strconv.ParseInt(r.URL.Query().Get("changed_after"), 10, 64)
		if err != nil {
			t.Errorf("changed_after missing or bad: %q", r.URL.Query().Get("changed_after"))
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		var page []storage.KnowledgeObject
		next := after
		for i := int(after); i < len(p.rows); i++ {
			if limit > 0 && len(page) == limit {
				break
			}
			page = append(page, p.rows[i])
			next = int64(i + 1)
		}
		if page == nil {
			page = []storage.KnowledgeObject{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": page, "total": len(p.rows) - int(after), "next_changed_after": next,
		})
	})
}

func (p *fakePublisher) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

// pubObj is a published object as a viewer sees it under a field
// projection: no content, no content hash.
func pubObj(id, title string) storage.KnowledgeObject {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	return storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive,
		Summaries: []string{title}, Tags: []storage.Tag{{Label: "topic-a"}},
		CreatedAt: at, UpdatedAt: at,
	}
}

func newPuller(t *testing.T, pub *fakePublisher, pageSize int) (*PullSyncer, storage.StorageDriver) {
	t.Helper()
	srv := httptest.NewServer(pub.handler(t))
	t.Cleanup(srv.Close)
	dst, _ := newTestDB(t)
	return NewPullSyncer(config.FederationPullEntry{
		Name: "pub", URL: srv.URL, Key: pub.key, Interval: time.Minute, PageSize: pageSize,
	}, dst), dst
}

func storedIDs(t *testing.T, dst storage.StorageDriver) []string {
	t.Helper()
	objs, _, err := dst.Objects().List(context.Background(), storage.ObjectFilter{Status: "all"})
	require.NoError(t, err)
	var ids []string
	for _, o := range objs {
		ids = append(ids, o.ID)
	}
	return ids
}

func TestPullStoresViewerObjectsWithProvenance(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{pubObj("a", "first"), pubObj("b", "second"), pubObj("c", "third")}}
	p, dst := newPuller(t, pub, 2)

	n, err := p.Pull(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	assert.ElementsMatch(t, []string{"a", "b", "c"}, storedIDs(t, dst))
	assert.Equal(t, 2, pub.requestCount(), "a short page ends the pull")

	got, err := dst.Objects().Get(context.Background(), "b")
	require.NoError(t, err)
	assert.Equal(t, []string{"second"}, got.Summaries)
	prov, ok := got.Metadata[PullOriginKey].(map[string]any)
	require.True(t, ok, "metadata carries the publisher provenance, got %v", got.Metadata)
	assert.Equal(t, "pub", prov["pull"])
	assert.Equal(t, "b", prov["object_id"])
	assert.NotEmpty(t, prov["instance"])
	assert.NotContains(t, prov["instance"], "k1", "the key never lands in provenance")

	cursor, err := dst.Watermarks().GetWatermark(context.Background(), PullCursorKey("pub"))
	require.NoError(t, err)
	assert.EqualValues(t, 3, cursor)
}

func TestPullResumesFromCursorWithoutDuplicates(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{pubObj("a", "first"), pubObj("b", "second")}}
	p, dst := newPuller(t, pub, 10)
	ctx := context.Background()

	n, err := p.Pull(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, n)

	before := pub.requestCount()
	n, err = p.Pull(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, n, "nothing new, nothing stored")
	pub.mu.Lock()
	assert.Contains(t, pub.requests[before], "changed_after=2", "resumes from the stored cursor, not from zero")
	pub.mu.Unlock()

	// A new puller over the same store resumes too (cursor is persisted).
	p2 := NewPullSyncer(config.FederationPullEntry{Name: "pub", URL: p.baseURL, Key: "k1", Interval: time.Minute}, dst)
	pub.mu.Lock()
	edited := pubObj("a", "first, edited") // an edit lists the object again, later in change order
	pub.rows = append(pub.rows, pubObj("c", "third"), edited)
	pub.mu.Unlock()
	n, err = p2.Pull(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.ElementsMatch(t, []string{"a", "b", "c"}, storedIDs(t, dst), "the edited object updates in place")
	got, err := dst.Objects().Get(ctx, "a")
	require.NoError(t, err)
	assert.Equal(t, []string{"first, edited"}, got.Summaries)
}

func TestPullBacksOffOnRateLimit(t *testing.T) {
	pub := &fakePublisher{
		key: "k1", failWith: http.StatusTooManyRequests, retryAfter: "7", failAfter: 1,
		rows: []storage.KnowledgeObject{pubObj("a", "first"), pubObj("b", "second")},
	}
	p, dst := newPuller(t, pub, 1)

	n, pullErr := p.Pull(context.Background())
	var rl *RateLimitedError
	require.ErrorAs(t, pullErr, &rl)
	assert.Equal(t, 7*time.Second, rl.RetryAfter)
	assert.Equal(t, 1, n, "the page before the refusal is kept")
	assert.Equal(t, 2, pub.requestCount(), "one retry-less request after the refusal: no hammering")
	assert.Equal(t, []string{"a"}, storedIDs(t, dst))
	cursor, err := dst.Watermarks().GetWatermark(context.Background(), PullCursorKey("pub"))
	require.NoError(t, err)
	assert.EqualValues(t, 1, cursor, "the cursor stops at the last stored page")

	assert.Equal(t, 7*time.Second, pullDelay(time.Second, pullErr), "wait the publisher's Retry-After when longer than the interval")
	assert.Equal(t, time.Minute, pullDelay(time.Minute, pullErr), "the interval when it is longer")
	assert.Equal(t, time.Minute, pullDelay(time.Minute, errors.New("boom")))
}

func TestPullRateLimitWithoutRetryAfterStillBacksOff(t *testing.T) {
	pub := &fakePublisher{key: "k1", failWith: http.StatusTooManyRequests}
	p, _ := newPuller(t, pub, 10)
	_, err := p.Pull(context.Background())
	var rl *RateLimitedError
	require.ErrorAs(t, err, &rl)
	assert.Positive(t, rl.RetryAfter, "a missing header gets a default wait")
}

func TestPullBadOrRevokedKeyFailsCleanly(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			pub := &fakePublisher{key: "right", failWith: status, rows: []storage.KnowledgeObject{pubObj("a", "x")}}
			srv := httptest.NewServer(pub.handler(t))
			defer srv.Close()
			dst, _ := newTestDB(t)
			p := NewPullSyncer(config.FederationPullEntry{Name: "pub", URL: srv.URL, Key: "wrong", Interval: time.Minute}, dst)

			n, err := p.Pull(context.Background())
			require.ErrorIs(t, err, ErrPullUnauthorized)
			assert.Zero(t, n)
			assert.Empty(t, storedIDs(t, dst))
			assert.NotContains(t, err.Error(), "wrong", "the key stays out of errors")
			cursor, gerr := dst.Watermarks().GetWatermark(context.Background(), PullCursorKey("pub"))
			require.NoError(t, gerr)
			assert.Zero(t, cursor)
			assert.Equal(t, 1, pub.requestCount(), "a refused key is not retried")
		})
	}
}

func TestPullNeverOverwritesALocalObject(t *testing.T) {
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{pubObj("a", "publisher text")}}
	p, dst := newPuller(t, pub, 10)
	local := makeObject("a", "hash-a")
	local.Summaries = []string{"mine"}
	require.NoError(t, dst.Objects().Create(context.Background(), &local))

	n, err := p.Pull(context.Background())
	require.NoError(t, err)
	assert.Zero(t, n)
	got, err := dst.Objects().Get(context.Background(), "a")
	require.NoError(t, err)
	assert.Equal(t, []string{"mine"}, got.Summaries)
}

// A pulled encrypted object is stored with no content hash, as the push
// receivers store it: the publisher's hash is either a plain hash of the
// plaintext (a publisher that never keyed them) or keyed under the
// publisher's own key, meaningless here. A plain object keeps its hash.
// (An update is TestPullUpdateDropsTheHashOfAnEncryptedObject's.)
func TestPullDropsTheHashOfAnEncryptedObject(t *testing.T) {
	sealed := pubObj("s", "sealed")
	sealed.Encrypted, sealed.ContentHash = true, "sha256:plain-of-the-plaintext"
	plain := pubObj("p", "plain")
	plain.ContentHash = "sha256:p-hash"
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{sealed, plain}}
	p, dst := newPuller(t, pub, 10)
	ctx := context.Background()

	n, err := p.Pull(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	got, err := dst.Objects().Get(ctx, "s")
	require.NoError(t, err)
	assert.True(t, got.Encrypted)
	assert.Empty(t, got.ContentHash, "the publisher's hash was stored on a new encrypted object")
	kept, err := dst.Objects().Get(ctx, "p")
	require.NoError(t, err)
	assert.Equal(t, "sha256:p-hash", kept.ContentHash)
}

// A pull that updates an encrypted row it wrote before, one that still
// holds a hash (stored by a pull from before encrypted rows were stored
// with none), stores the update with no hash: the update itself drops
// the publisher's hash and the one the row held.
func TestPullUpdateDropsTheHashOfAnEncryptedObject(t *testing.T) {
	edited := pubObj("s", "sealed, edited")
	edited.Encrypted, edited.ContentHash = true, "sha256:plain-of-the-edit"
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{edited}}
	p, dst := newPuller(t, pub, 10)
	ctx := context.Background()
	held := pubObj("s", "sealed")
	held.Encrypted, held.ContentHash = true, "sha256:plain-of-the-plaintext"
	held.Metadata = map[string]any{PullOriginKey: map[string]any{"instance": p.baseURL, "pull": "pub", "object_id": "s"}}
	require.NoError(t, dst.Objects().Create(ctx, &held))
	before, err := dst.Objects().Get(ctx, "s")
	require.NoError(t, err)
	require.Equal(t, "sha256:plain-of-the-plaintext", before.ContentHash, "the seeded row does not hold its hash")

	n, err := p.Pull(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	got, err := dst.Objects().Get(ctx, "s")
	require.NoError(t, err)
	assert.Equal(t, []string{"sealed, edited"}, got.Summaries, "the pull did not update the row")
	assert.Empty(t, got.ContentHash, "an updated encrypted object kept a hash")
}

// A publisher cannot store an access authority record here: an object
// labelled as one (source "bos" or a bos:// source key) is left out and
// the pull goes on past it.
func TestPullLeavesOutAuthorityRecords(t *testing.T) {
	bySource := pubObj("by-source", "forged")
	bySource.Source = "bos"
	byKey := pubObj("by-key", "forged")
	byKey.SourceKey = "bos://core.documents/x"
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{pubObj("a", "first"), bySource, byKey, pubObj("b", "second")}}
	p, dst := newPuller(t, pub, 10)

	n, err := p.Pull(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	assert.ElementsMatch(t, []string{"a", "b"}, storedIDs(t, dst))
	cursor, err := dst.Watermarks().GetWatermark(context.Background(), PullCursorKey("pub"))
	require.NoError(t, err)
	assert.EqualValues(t, 4, cursor, "the pull moves past the refused objects")
}
