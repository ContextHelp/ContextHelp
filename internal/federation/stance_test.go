package federation

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// seedStanced stores one object in a fresh source DB and gives it a
// stance twice, so it carries a stance, a history and a version past 1.
func seedStanced(t *testing.T, id string) storage.StorageDriver {
	t.Helper()
	ctx := context.Background()
	src := seedSource(t, id)
	for _, s := range []storage.Stance{storage.StanceAgree, storage.StanceLeanDisagree} {
		if _, err := src.Objects().SetStance(ctx, id, storage.StanceUpdate{
			Next: storage.StancePtr(s), By: "prn_owner_canary", At: syncBase.Add(time.Minute),
		}); err != nil {
			t.Fatalf("set stance: %v", err)
		}
	}
	o, err := src.Objects().Get(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, o.Stance, "seed: the source object carries its stance")
	require.Greater(t, o.Version, int64(1), "seed: the source object's version moved")
	return src
}

// A remote push never carries the stance, its history or the version:
// they are owner-private and stay on the source instance.
func TestRemotePush_OmitsOwnerPrivateFields(t *testing.T) {
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	src := seedStanced(t, "st-1")
	if n := mustSync(t, src, NewRemotePusher("st", srv.URL, ""), 0); n != 1 {
		t.Fatalf("pushed %d, want 1", n)
	}
	require.Len(t, bodies, 1)
	for _, leak := range []string{`"stance"`, `"stance_history"`, `"version"`, "lean-disagree", "prn_owner_canary"} {
		assert.NotContains(t, bodies[0], leak, "push body leaks %s", leak)
	}
	var req FederationPushRequest
	require.NoError(t, json.Unmarshal([]byte(bodies[0]), &req))
	require.Len(t, req.Objects, 1)
	assert.Equal(t, "st-1", req.Objects[0].ID, "the object itself is still pushed")
}

// The pusher strips a stance handed to it directly, without modifying the
// caller's object.
func TestRemotePusher_StripsStanceOfCallerObject(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	o := makeObject("st-2", "h-st-2")
	o.Stance = storage.StancePtr(storage.StanceAgree)
	o.StanceHistory = []storage.StanceChange{{Next: storage.StancePtr(storage.StanceAgree), Principal: "prn_owner_canary"}}
	o.Version = 7
	require.NoError(t, NewRemotePusher("st", srv.URL, "").Push(context.Background(), []storage.KnowledgeObject{o}, nil, nil))
	for _, leak := range []string{`"stance"`, `"stance_history"`, `"version"`, "prn_owner_canary"} {
		assert.False(t, strings.Contains(body, leak), "push body leaks %s: %s", leak, body)
	}
	assert.NotNil(t, o.Stance, "caller's object modified")
}

// A local push lands the object at the target without its stance or
// stance history.
func TestLocalPush_OmitsStance(t *testing.T) {
	ctx := context.Background()
	src := seedStanced(t, "st-3")
	_, targetPath := newTestDB(t)
	if n := mustSync(t, src, NewLocalPusher("st", targetPath, nil, src.Blobs()), 0); n != 1 {
		t.Fatalf("pushed %d, want 1", n)
	}
	dst, err := storageutil.NewDriver("sqlite", targetPath, storageutil.NewTestBlobStore(t))
	require.NoError(t, err)
	defer dst.Close(ctx)
	require.NoError(t, dst.Init(ctx))
	got, err := dst.Objects().Get(ctx, "st-3")
	require.NoError(t, err)
	assert.Nil(t, got.Stance, "target holds the source's stance")
	hist, err := dst.Objects().StanceHistory(ctx, "st-3")
	require.NoError(t, err)
	assert.Empty(t, hist, "target holds stance history")
}

// A pulled object is stored without the stance a publisher sent.
func TestPull_DropsStance(t *testing.T) {
	o := pubObj("a", "first")
	o.Stance = storage.StancePtr(storage.StanceDisagree)
	o.Version = 5
	pub := &fakePublisher{key: "k1", rows: []storage.KnowledgeObject{o}}
	p, dst := newPuller(t, pub, 10)
	_, err := p.Pull(context.Background())
	require.NoError(t, err)
	got, err := dst.Objects().Get(context.Background(), "a")
	require.NoError(t, err)
	assert.Nil(t, got.Stance, "a pulled stance was stored")
}
