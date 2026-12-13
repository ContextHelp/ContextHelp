package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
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
	owner := f.Principal(NameOwner)
	// Every way to select by stance. GET /search compiles the viewer's
	// RSQL and refuses the owner-private field; the other routes take no
	// RSQL and no stance key, so they refuse the selection's shape alike
	// for the owner.
	selects := []struct {
		name, method, path string
		body               any
		code, param        string
		viewerOnly         bool
	}{
		{"search ==", http.MethodGet, "/search?q=stance==agree", nil, "INVALID_REQUEST", "", true},
		{"search =in=", http.MethodGet, "/search?q=" + url.QueryEscape("stance=in=(agree,disagree)"), nil, "INVALID_REQUEST", "", true},
		{"find filter fts", http.MethodPost, "/find", map[string]any{"query": "body", "mode": "fts", "filter": map[string]any{"stance": "agree"}}, "INVALID_REQUEST", "", false},
		{"find filter hybrid", http.MethodPost, "/find", map[string]any{"query": "body", "filter": map[string]any{"stance": "agree"}}, "INVALID_REQUEST", "", false},
		{"objects q", http.MethodGet, "/objects?q=stance==agree", nil, httpserver.CodeInvalidParam, "q", false},
		{"objects stance", http.MethodGet, "/objects?stance=agree", nil, httpserver.CodeInvalidParam, "stance", false},
		{"facets q", http.MethodGet, "/objects/facets?q=stance==agree", nil, httpserver.CodeInvalidParam, "q", false},
		{"facets stance", http.MethodGet, "/objects/facets?stance=agree", nil, httpserver.CodeInvalidParam, "stance", false},
	}
	for _, c := range selects {
		t.Run("viewer select "+c.name, func(t *testing.T) {
			r, err := f.HTTP(ctx, p, c.method, c.path, c.body)
			require.NoError(t, err)
			assert.Equal(t, http.StatusBadRequest, r.Status, "%s", excerpt(r.Body))
			var env httpserver.ErrorEnvelope
			require.NoError(t, json.Unmarshal(r.Body, &env), "%s", r.Body)
			assert.Equal(t, c.code, env.Error.Code)
			if c.param != "" {
				assert.Equal(t, c.param, env.Error.Details["param"])
			}
			if c.viewerOnly {
				assert.Contains(t, env.Error.Message, "owner-private")
			}
			assert.NotContains(t, string(r.Body), perObjectShared)
		})
		if c.viewerOnly {
			continue
		}
		t.Run("owner select "+c.name, func(t *testing.T) {
			r, err := f.HTTP(ctx, owner, c.method, c.path, c.body)
			require.NoError(t, err)
			assert.Equal(t, http.StatusBadRequest, r.Status, "%s", excerpt(r.Body))
			var env httpserver.ErrorEnvelope
			require.NoError(t, json.Unmarshal(r.Body, &env), "%s", r.Body)
			assert.Equal(t, c.code, env.Error.Code)
		})
	}

	r, err := f.HTTP(ctx, owner, http.MethodGet, "/objects/"+perObjectShared, nil)
	require.NoError(t, err)
	assert.Contains(t, string(r.Body), `"stance":"agree"`)
	assert.Contains(t, string(r.Body), by)
	r, err = f.HTTP(ctx, owner, http.MethodGet, "/search?q=stance==agree", nil)
	require.NoError(t, err)
	assert.Contains(t, string(r.Body), perObjectShared)
}

// Stance facets and the stance order are the owner's alone: a viewer's
// facets carry no stance counts, a viewer's list sorted by stance is
// refused (400 OWNER_ONLY_SORT, no rows), and a viewer's reads carry no
// version or ETag. The owner gets counts over its own objects and the
// order.
func TestStanceFacetAndSortAreOwnerPrivate(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	p := perObjectPrincipal(t, f)
	_, err := f.Server.Driver.Objects().SetStance(context.Background(), perObjectShared, storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceDisagree), At: time.Date(2026, 10, 16, 10, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()

	facets := []struct {
		name, method, path string
		body               any
	}{
		{"objects facets", http.MethodGet, "/objects/facets", nil},
		{"find facets fts", http.MethodPost, "/find", map[string]any{"query": "body", "mode": "fts", "facets": true}},
		{"find facets hybrid", http.MethodPost, "/find", map[string]any{"query": "body", "facets": true}},
	}
	for _, c := range facets {
		t.Run("viewer "+c.name, func(t *testing.T) {
			r, err := f.HTTP(ctx, p, c.method, c.path, c.body)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
			assert.NotContains(t, string(r.Body), "stance", "a viewer's facets name the stance")
			assert.NotContains(t, string(r.Body), "disagree")
		})
		t.Run("owner "+c.name, func(t *testing.T) {
			r, err := f.HTTP(ctx, f.Principal(NameOwner), c.method, c.path, c.body)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
			// This object's and the fixture's (the contact's lean-disagree).
			assert.Contains(t, string(r.Body), `"disagree":1`)
			assert.Contains(t, string(r.Body), `"lean-disagree":1`)
		})
	}

	t.Run("viewer sort by stance", func(t *testing.T) {
		for _, path := range []string{"/objects?sort=stance", "/objects?sort=stance&dir=desc"} {
			r, err := f.HTTP(ctx, p, http.MethodGet, path, nil)
			require.NoError(t, err)
			assert.Equal(t, http.StatusBadRequest, r.Status, "%s: %s", path, excerpt(r.Body))
			assert.Contains(t, string(r.Body), `"OWNER_ONLY_SORT"`)
			assert.NotContains(t, string(r.Body), perObjectShared)
		}
		r, err := f.HTTP(ctx, p, http.MethodGet, "/objects?sort=updated_at", nil)
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
	})

	t.Run("owner sort by stance", func(t *testing.T) {
		r, err := f.HTTP(ctx, f.Principal(NameOwner), http.MethodGet, "/objects?sort=stance&dir=desc&limit=1", nil)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
		assert.Contains(t, string(r.Body), perObjectShared, "disagree comes first, descending")
	})

	t.Run("viewer reads carry no version", func(t *testing.T) {
		r, err := f.HTTP(ctx, p, http.MethodGet, "/objects/"+perObjectShared, nil)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
		assert.NotContains(t, string(r.Body), `"version"`)
		assert.Empty(t, r.Header.Get("ETag"))
		r, err = f.HTTP(ctx, p, http.MethodGet, "/objects", nil)
		require.NoError(t, err)
		assert.NotContains(t, string(r.Body), `"version"`)
	})
}

// Over gRPC the RSQL searches refuse a restricted viewer's stance
// selection as GET /search does: InvalidArgument (HTTP 400) naming the
// owner-private field, and no object. The owner's selection runs.
func TestStanceSelectRefusedOverGRPC(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	p := perObjectPrincipal(t, f)
	_, err := f.Server.Driver.Objects().SetStance(context.Background(), perObjectShared, storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceAgree), At: time.Date(2026, 10, 16, 10, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)

	type call func(ctx context.Context, f *Fixture, p Principal, q string) (Result, error)
	rpcs := []struct {
		name string
		call call
	}{
		{"Search", func(ctx context.Context, f *Fixture, p Principal, q string) (Result, error) {
			return rpc(pb.NewQueryServiceClient(f.Conn).Search(f.RPCContext(ctx, p), &pb.SearchRequest{Query: q}))
		}},
		{"NodeAwareSearch", func(ctx context.Context, f *Fixture, p Principal, q string) (Result, error) {
			return rpc(pb.NewQueryServiceClient(f.Conn).NodeAwareSearch(f.RPCContext(ctx, p), &pb.NodeAwareSearchRequest{Query: q}))
		}},
		{"NodeAwareSearch node filter", func(ctx context.Context, f *Fixture, p Principal, q string) (Result, error) {
			return rpc(pb.NewQueryServiceClient(f.Conn).NodeAwareSearch(f.RPCContext(ctx, p), &pb.NodeAwareSearchRequest{
				Query: q, Filter: &pb.NodeAwareFilter{NodeTypes: []string{"paragraph"}},
			}))
		}},
	}
	for _, r := range rpcs {
		for _, q := range []string{"stance==agree", "stance=in=(agree,disagree)"} {
			t.Run(r.name+" "+q, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
				defer cancel()
				res, err := r.call(ctx, f, p, q)
				require.NoError(t, err)
				assert.Equal(t, codes.InvalidArgument, res.Code, "%s", excerpt(res.Body))
				assert.Contains(t, string(res.Body), "owner-private")
				assert.NotContains(t, string(res.Body), perObjectShared)
			})
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	res, err := rpcs[1].call(ctx, f, f.Principal(NameOwner), "stance==agree")
	require.NoError(t, err)
	require.Equal(t, codes.OK, res.Code, "%s", excerpt(res.Body))
	assert.Contains(t, string(res.Body), perObjectShared)
}

// The gRPC object carries no stance, stance history or version: its
// message declares no such field, so no read RPC can project one, and
// the read RPCs answer a viewer none of the three, the history's
// principal included.
func TestGRPCObjectCarriesNoStance(t *testing.T) {
	for _, m := range []proto.Message{&pb.KnowledgeObject{}, &pb.NodeAwareResult{}, &pb.DocumentProjection{}} {
		fields := m.ProtoReflect().Descriptor().Fields()
		for i := 0; i < fields.Len(); i++ {
			name := string(fields.Get(i).Name())
			assert.NotContains(t, name, "stance", "%T declares %s", m, name)
			assert.NotContains(t, name, "version", "%T declares %s", m, name)
			assert.NotContains(t, name, "history", "%T declares %s", m, name)
		}
	}

	f := Start(t, storageutil.NewTestDriver(t))
	p := perObjectPrincipal(t, f)
	const by = "POB-GRPC-STANCE-HISTORY-CANARY"
	_, err := f.Server.Driver.Objects().SetStance(context.Background(), perObjectShared, storage.StanceUpdate{
		Next: storage.StancePtr(storage.StanceAgree), By: by, At: time.Date(2026, 10, 16, 10, 0, 0, 0, time.UTC),
	})
	require.NoError(t, err)
	for _, read := range perObjectReads() {
		if read.titled {
			continue // the HTTP reads: TestStanceIsOwnerPrivate
		}
		t.Run(read.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
			defer cancel()
			r, err := read.call(ctx, f, p)
			require.NoError(t, err)
			require.Equal(t, codes.OK, r.Code, "%s", excerpt(r.Body))
			for _, s := range []string{"stance", "version", "history", "agree", by} {
				assert.NotContains(t, string(r.Body), s)
			}
		})
	}
}

// The stance spread is the owner's alone: it counts only the owner's own
// objects, and every restricted principal is refused (403
// OWNER_ONLY_FIELD, no counts) whether the entity is one it sees, one
// only the owner sees or none at all, so the refusal tells nothing
// either.
func TestStanceSpreadIsOwnerPrivate(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()

	r, err := f.HTTP(ctx, f.Principal(NameOwner), http.MethodGet, "/entities/"+EntitySarah+"/stance", nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
	// The fixture's one stance: the owner's lean-disagree on the contact.
	assert.Contains(t, string(r.Body), `"lean-disagree":1`)

	for _, name := range []string{NameColleague, NamePartner, NameAgent, NameBoth} {
		for _, slug := range []string{EntitySarah, EntitySecret, none} {
			t.Run(name+" "+slug, func(t *testing.T) {
				r, err := f.HTTP(ctx, f.Principal(name), http.MethodGet, "/entities/"+slug+"/stance", nil)
				require.NoError(t, err)
				assert.Equal(t, http.StatusForbidden, r.Status, "%s", excerpt(r.Body))
				var env httpserver.ErrorEnvelope
				require.NoError(t, json.Unmarshal(r.Body, &env), "%s", r.Body)
				assert.Equal(t, httpserver.CodeOwnerOnlyField, env.Error.Code)
				assert.Equal(t, "stance", env.Error.Details["field"])
				for _, s := range []string{"total", "by_stance", "disagree", ContactSarah} {
					assert.NotContains(t, string(r.Body), s)
				}
			})
		}
	}
}
