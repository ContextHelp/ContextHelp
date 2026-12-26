package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	pb "github.com/ideacrafterslabs/ctxt/internal/server/grpc/pb"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

var storedModes = map[string][]Option{"strict": nil, "loose": {WithLooseSharing()}}

func TestStoredContentHTTP(t *testing.T) { storedContentHTTP(t, storageutil.NewTestDriver) }

func storedContentHTTP(t *testing.T, open openStore) {
	for mode, opts := range storedModes {
		t.Run(mode, func(t *testing.T) {
			f := seedStored(t, open, opts...)
			for _, id := range []string{storedTail, storedHead, storedSplit} {
				t.Run("get "+id, func(t *testing.T) {
					body := f.ok(t, f.call(t, f.reader, http.MethodGet, "/objects/"+id, nil), id)
					assert.Contains(t, body, "[email]", "the whole content, masked")
				})
			}
			t.Run("get apart", func(t *testing.T) {
				body := f.ok(t, f.call(t, f.reader, http.MethodGet, "/objects/"+storedApart, nil), storedApart)
				assert.Contains(t, body, "cleaned text without addresses")
				assert.Contains(t, body, "tailmarker")
			})
			t.Run("get binary", func(t *testing.T) {
				body := f.ok(t, f.call(t, f.reader, http.MethodGet, "/objects/"+storedBinary, nil), storedBinary)
				assert.Contains(t, body, "[binary]")
			})
			for name, c := range map[string]struct {
				method, path string
				body         any
			}{
				"list":          {http.MethodGet, "/objects?limit=100", nil},
				"changed after": {http.MethodGet, "/objects?changed_after=0", nil},
				"find":          {http.MethodPost, "/find", map[string]any{"query": "kickoff", "mode": "fts"}},
				"rsql":          {http.MethodGet, "/search?q=type%3D%3Dnote", nil},
				"graph":         {http.MethodGet, "/search/graph?q=kickoff", nil},
				"mcp":           {http.MethodPost, "/mcp/", mcpSearch("kickoff", "fts")},
			} {
				t.Run(name, func(t *testing.T) {
					f.ok(t, f.call(t, f.reader, c.method, c.path, c.body), storedHead)
				})
			}
			t.Run("patch", func(t *testing.T) {
				for _, id := range []string{storedHead, storedApart, storedBinary} {
					f.ok(t, f.call(t, f.writer, http.MethodPatch, "/objects/"+id, map[string]any{"tags": []string{maskTag, "seen"}}), id)
				}
			})
		})
	}
}

func TestStoredContentGRPCAndEvents(t *testing.T) { storedContentRPC(t, storageutil.NewTestDriver) }

func storedContentRPC(t *testing.T, open openStore) {
	for mode, opts := range storedModes {
		t.Run(mode, func(t *testing.T) {
			f := seedStored(t, open, opts...)
			q := pb.NewQueryServiceClient(f.Conn)
			ctx, cancel := context.WithTimeout(context.Background(), CallTimeout)
			defer cancel()
			rc := f.RPCContext(ctx, f.reader)
			for _, id := range []string{storedHead, storedApart, storedBinary} {
				t.Run("get "+id, func(t *testing.T) {
					o, err := q.GetObject(rc, &pb.GetObjectRequest{Id: id})
					require.NoError(t, err)
					f.ok(t, Result{Status: http.StatusOK, Body: RPCResult([]proto.Message{o}, nil).Body}, id)
				})
				t.Run("event "+id, func(t *testing.T) {
					r, err := (&maskFixture{Fixture: f.Fixture}).rawStoredEvent(ctx, f.reader, id)
					require.NoError(t, err)
					f.ok(t, r, id)
				})
			}
			t.Run("list", func(t *testing.T) {
				res, err := q.ListObjects(rc, &pb.ListObjectsRequest{Limit: 100})
				require.NoError(t, err)
				f.ok(t, Result{Status: http.StatusOK, Body: RPCResult([]proto.Message{res}, nil).Body}, storedHead)
			})
		})
	}
}

// A blob that cannot be read yields no content for a restricted viewer.
func TestStoredContentUnreadable(t *testing.T) { storedContentUnreadable(t, storageutil.NewTestDriver) }

func storedContentUnreadable(t *testing.T, open openStore) {
	f := seedStored(t, open)
	require.NoError(t, f.Server.Driver.Blobs().Delete(context.Background(), f.keys[1]))
	for _, path := range []string{"/objects/" + storedHead, "/objects?limit=100"} {
		body := f.ok(t, f.call(t, f.reader, http.MethodGet, path, nil), storedHead)
		assert.Contains(t, body, "content_withheld")
	}
}

// The owner and an unmasked restricted viewer read the content as stored.
func TestStoredContentUnmasked(t *testing.T) { storedContentUnmasked(t, storageutil.NewTestDriver) }

func storedContentUnmasked(t *testing.T, open openStore) {
	f := seedStored(t, open)
	unmasked := maskPolicy("stored-open", sharing.RedactCategory)
	unmasked.Redact = sharing.Redact{}
	p := storedPrincipal(t, f.Fixture, "prn_leak_stored_open", authn.RoleReader, unmasked)
	for _, who := range []Principal{f.Owner(), p} {
		r := f.call(t, who, http.MethodGet, "/objects/"+storedApart, nil)
		var got struct {
			Raw  string `json:"raw_content"`
			Text string `json:"text_content"`
		}
		require.NoError(t, json.NewDecoder(strings.NewReader(string(r.Body))).Decode(&got), "%.300s", r.Body)
		assert.Equal(t, storedBody(storedHeadMail, storedTailMail)+"apart\n", got.Raw, who.Name)
		assert.Equal(t, "kickoff cleaned text without addresses", got.Text, who.Name)
	}
}
