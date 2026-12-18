package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// whoamiBody decodes a whoami answer field by field.
func whoamiBody(t *testing.T, r Result) map[string]json.RawMessage {
	t.Helper()
	require.Equal(t, http.StatusOK, r.Status, "%s", r.Body)
	var body map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(r.Body, &body), "%s", r.Body)
	return body
}

// A key narrowed to read:objects, the owner's or a restricted shared
// viewer's, learns who it is from whoami: the same answer its
// principal's full key gets, scopes aside. The viewer's banner is
// today's (owner and policies) and nothing more; the narrow key still
// reaches nothing its scopes do not open.
func TestWhoamiForANarrowKey(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	whoami := WhoamiCase()

	for _, full := range []Principal{f.Owner(), f.Colleague()} {
		narrow := f.NarrowKey(t, full, full.Name+"-narrow", authn.ScopeReadObjects)
		t.Run(narrow.Name, func(t *testing.T) {
			want := whoamiBody(t, Run(t, f, full, whoami))
			got := whoamiBody(t, Run(t, f, narrow, whoami))

			assert.JSONEq(t, `["read:objects"]`, string(got["scopes"]))
			delete(want, "scopes")
			delete(got, "scopes")
			assert.Equal(t, want, got, "a narrow key's whoami differs from its principal's beyond the scopes")

			if full.Restricted() {
				var shared struct {
					Owner    string   `json:"owner"`
					Policies []string `json:"policies"`
				}
				require.NoError(t, json.Unmarshal(got["shared"], &shared))
				assert.NotEmpty(t, shared.Owner)
				assert.Equal(t, []string{sharing.TemplateColleagues}, shared.Policies)
			} else {
				assert.NotContains(t, got, "shared")
			}

			r := fetch(t, f, narrow, "/system/reminders")
			assert.Equal(t, http.StatusForbidden, r.Status, "%s", r.Body)
			assert.Contains(t, string(r.Body), httpserver.CodeInsufficientScope)
		})
	}
}

// A shared viewer's key that may only write learns who it is, not who
// shares with it: the banner names the owner and the policies, which
// only a key that may read is told. The same viewer's read key keeps
// the banner.
func TestWhoamiWriteOnlySharedKeyCarriesNoBanner(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	driver := f.Server.Driver
	const id = "prn_leaktest_writer"
	sharingtest.EnsurePrincipal(t, driver, id, storage.PrincipalKindPerson, authn.RoleWriter)
	colleagues, ok := sharing.Template(sharing.TemplateColleagues)
	require.True(t, ok)
	sharingtest.Grant(t, driver, colleagues, id)
	viewer, err := sharing.CompileFor(context.Background(), driver.Sharing(), id, "", time.Now())
	require.NoError(t, err)
	writer := Principal{Name: "writer", ID: id, viewer: viewer}
	whoami := WhoamiCase()

	writeOnly := f.NarrowKey(t, writer, "writer-write-only", authn.ScopeWriteObjects)
	got := whoamiBody(t, Run(t, f, writeOnly, whoami))
	assert.JSONEq(t, `["write:objects"]`, string(got["scopes"]))
	assert.NotContains(t, got, "shared", "a write-only key learns who shares with it")
	assert.Equal(t, `"`+id+`"`, string(got["principal"]))

	reader := f.NarrowKey(t, writer, "writer-read", authn.ScopeReadObjects, authn.ScopeWriteObjects)
	got = whoamiBody(t, Run(t, f, reader, whoami))
	require.Contains(t, got, "shared")
	var shared struct {
		Policies []string `json:"policies"`
	}
	require.NoError(t, json.Unmarshal(got["shared"], &shared))
	assert.Equal(t, []string{sharing.TemplateColleagues}, shared.Policies)
}
