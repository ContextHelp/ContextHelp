package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	cjSelector = "#CJ-SELECTOR-MARKER"
	cjHeading  = "CJ-HEADING-MARKER"
)

// ownerSession signs the owner in to the web UI and returns that
// session as a principal: the owner's own UI session.
func ownerSession(t *testing.T, f *Fixture) Principal {
	t.Helper()
	ctx := context.Background()
	idn := &storage.Identity{PrincipalID: storage.OwnerPrincipal, Method: storage.IdentityMethodLink, Subject: "leaktest-owner-session", Name: "leaktest"}
	require.NoError(t, f.Server.Driver.Auth().Identities().Create(ctx, idn))
	require.NotNil(t, f.Server.Stack.UISessions, "the instance offers no browser sign-in")
	minted, err := f.Server.Stack.UISessions.MintFor(ctx, storage.OwnerPrincipal, idn.ID, authn.ClientInfo{UserAgent: "leaktest"})
	require.NoError(t, err)
	host := strings.TrimPrefix(f.Server.URL, "http://")
	return Principal{
		Name: "owner-session", ID: storage.OwnerPrincipal, HTTPOnly: true,
		Header: http.Header{
			"Cookie":              {httpserver.SessionCookieName(host) + "=" + minted.Secret},
			"Sec-Fetch-Site":      {"same-origin"},
			httpserver.HeaderCSRF: {"1"},
		},
	}
}

// An element capture's parts are on its job, and every surface that
// reads jobs serves them to the owner only: the owner's token and the
// owner's UI session get them on GET /jobs, /jobs/{id} and
// /capture/recent; a person holding read:jobs under no ownership, by
// key or by UI session, is refused (403 NOT_SHARED) and sees neither
// marker. The gRPC job message carries no user column at all: the
// owner's answers hold neither marker, and a non-owner is refused.
func TestCaptureElementJobReadsAreOwnerOnly(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
	defer cancel()
	owner := f.Owner()
	r, err := f.HTTP(ctx, owner, http.MethodPost, "/capture/element", map[string]any{
		"url": "https://example.com/report", "pipeline": "text.short",
		"elements": []map[string]any{{"selector": cjSelector, "content": "the element text", "heading": cjHeading}},
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, r.Status, "%s", r.Body)
	var accepted struct {
		JobID string `json:"job_id"`
	}
	require.NoError(t, json.Unmarshal(r.Body, &accepted))
	want := storage.ElementRefs{{Selector: cjSelector, Heading: cjHeading}}

	paths := []string{"/jobs", "/jobs/" + accepted.JobID, "/capture/recent"}
	for _, p := range []Principal{owner, ownerSession(t, f)} {
		for _, path := range paths {
			r, err := f.HTTP(ctx, p, http.MethodGet, path, nil)
			require.NoError(t, err)
			require.Equal(t, http.StatusOK, r.Status, "%s GET %s: %s", p.Name, path, excerpt(r.Body))
			assert.Equal(t, want, elementsOfJob(t, r.Body, accepted.JobID), "%s GET %s", p.Name, path)
		}
	}
	for _, p := range []Principal{f.Colleague(), f.Admin(NameAdminSession)} {
		for _, path := range paths {
			r, err := f.HTTP(ctx, p, http.MethodGet, path, nil)
			require.NoError(t, err)
			assert.Equal(t, http.StatusForbidden, r.Status, "%s GET %s: %s", p.Name, path, r.Body)
			assert.Contains(t, string(r.Body), httpserver.CodeNotShared, "%s GET %s", p.Name, path)
			assert.NotContains(t, string(r.Body), cjSelector, "%s GET %s", p.Name, path)
			assert.NotContains(t, string(r.Body), cjHeading, "%s GET %s", p.Name, path)
		}
	}

	jobs := pb.NewJobServiceClient(f.Conn)
	octx := f.RPCContext(ctx, owner)
	got, err := jobs.GetJob(octx, &pb.GetJobRequest{Id: accepted.JobID})
	require.NoError(t, err)
	list, err := jobs.ListJobs(octx, &pb.ListJobsRequest{})
	require.NoError(t, err)
	for _, m := range []proto.Message{got, list} {
		b, err := proto.Marshal(m)
		require.NoError(t, err)
		assert.NotContains(t, string(b), cjSelector)
		assert.NotContains(t, string(b), cjHeading)
	}
	fields := got.ProtoReflect().Descriptor().Fields()
	for i := range fields.Len() {
		assert.NotContains(t, string(fields.Get(i).Name()), "user_", "the gRPC job message gained a user column: %s", fields.Get(i).Name())
	}

	cctx := f.RPCContext(ctx, f.Colleague())
	_, err = jobs.GetJob(cctx, &pb.GetJobRequest{Id: accepted.JobID})
	assert.Contains(t, []codes.Code{codes.NotFound, codes.PermissionDenied}, codeOf(err), "%v", err)
	_, err = jobs.ListJobs(cctx, &pb.ListJobsRequest{})
	assert.Contains(t, []codes.Code{codes.NotFound, codes.PermissionDenied}, codeOf(err), "%v", err)
	watch, err := jobs.WatchJob(cctx, &pb.WatchJobRequest{Id: accepted.JobID})
	if err == nil {
		_, err = watch.Recv()
	}
	assert.Contains(t, []codes.Code{codes.NotFound, codes.PermissionDenied}, codeOf(err), "%v", err)
}

// elementsOfJob finds job id in a jobs answer (one job, or a list under
// data or items) and returns its user_elements.
func elementsOfJob(t *testing.T, body []byte, id string) storage.ElementRefs {
	t.Helper()
	type job struct {
		ID           string              `json:"id"`
		UserElements storage.ElementRefs `json:"user_elements"`
	}
	var one job
	if json.Unmarshal(body, &one) == nil && one.ID == id {
		return one.UserElements
	}
	var many struct {
		Data  []job `json:"data"`
		Items []job `json:"items"`
	}
	require.NoError(t, json.Unmarshal(body, &many), "%s", body)
	for _, j := range append(many.Data, many.Items...) {
		if j.ID == id {
			return j.UserElements
		}
	}
	t.Fatalf("job %s not in %s", id, excerpt(body))
	return nil
}
