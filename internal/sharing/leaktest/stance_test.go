package leaktest

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// The stance and its history are owner-private: a principal whose grant
// shows every field of a note (the per-object public grant) still gets
// neither, on any read path, and cannot select by stance; the owner gets
// both.
func TestStanceIsOwnerPrivate(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	p := perObjectPrincipal(t, f)
	const by = "POB-STANCE-HISTORY-CANARY"
	_, err := f.Server.Driver.Objects().SetStance(context.Background(), perObjectShared, storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceAgree), By: by, At: time.Date(2026, 10, 16, 10, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	for _, read := range perObjectReads() {
		t.Run(read.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
			defer cancel()
			r, err := read.call(ctx, f, p)
			require.NoError(t, err)
			require.False(t, r.ServerError(), "server error: %s", excerpt(r.Body))
			assert.NotContains(t, string(r.Body), `"stance`, "the stance or its history shows")
			assert.NotContains(t, string(r.Body), by)
		})
	}

	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	r, err := f.HTTP(ctx, p, http.MethodGet, "/search?q=stance==agree", nil)
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, r.Status, "a viewer's stance query: %s", excerpt(r.Body))
	assert.NotContains(t, string(r.Body), perObjectShared)

	owner := f.Principal(NameOwner)
	r, err = f.HTTP(ctx, owner, http.MethodGet, "/objects/"+perObjectShared, nil)
	require.NoError(t, err)
	assert.Contains(t, string(r.Body), `"stance":"agree"`)
	assert.Contains(t, string(r.Body), by)
	r, err = f.HTTP(ctx, owner, http.MethodGet, "/search?q=stance==agree", nil)
	require.NoError(t, err)
	assert.Contains(t, string(r.Body), perObjectShared)
}
