package http

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/auth/authtest"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	replayOwnerToken  = "tok-replay-owner-fixture-0123456789abcdef0123"
	replayWriterToken = "tok-replay-writer-fixture-0123456789abcdef012"
	replayWriter      = "replay-writer"
	// replaySecret is what the owner adds to the note after capture:
	// a replay that leaks the stored object carries it.
	replaySecret = "owner-only enrichment"
)

// replayEnv is the full router (authentication, capability check,
// visibility middleware, strict backstop) with a restricted writer
// granted policy.
type replayEnv struct {
	router http.Handler
	driver storage.StorageDriver
}

func newReplayEnv(t *testing.T, policy sharing.Policy) *replayEnv {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	svc := service.New(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil)
	sharingtest.EnsurePrincipal(t, driver, replayWriter, storage.PrincipalKindDevice, authn.RoleWriter)
	sharingtest.Grant(t, driver, policy, replayWriter)
	provider := authtest.TokenChain(
		authtest.Token{Token: replayOwnerToken, Principal: storage.OwnerPrincipal, Roles: []string{authn.RoleAdmin}},
		authtest.Token{Token: replayWriterToken, Principal: replayWriter, Kind: storage.PrincipalKindDevice, Roles: []string{authn.RoleWriter}},
	)
	return &replayEnv{
		router: NewRouterWithConfig(svc, RouterConfig{Auth: provider, StrictSharing: true}),
		driver: driver,
	}
}

// post sends body to POST /api/v1/inbox with token.
func (e *replayEnv) post(t *testing.T, token string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/inbox", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	e.router.ServeHTTP(rr, req)
	return rr
}

// get reads GET /api/v1/objects/{id} with token.
func (e *replayEnv) get(t *testing.T, token, id string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/objects/"+id, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	e.router.ServeHTTP(rr, req)
	return rr
}

// enrich has the owner triage note id and add replaySecret to it, as
// the pipeline would, and apply change to it.
func (e *replayEnv) enrich(t *testing.T, id string, change func(*storage.KnowledgeObject)) {
	t.Helper()
	obj, err := e.driver.Objects().Get(ownerCtx(), id)
	require.NoError(t, err)
	obj.Status = storage.ObjectStatusActive
	obj.Tags = append(obj.Tags, storage.Tag{Label: replaySecret})
	if change != nil {
		change(obj)
	}
	require.NoError(t, e.driver.Objects().Update(ownerCtx(), obj))
}

// sourcedPolicy shows the writer every field of the objects whose
// source is "ext".
func sourcedPolicy() sharing.Policy {
	return sharing.Policy{
		Name: "replay-ext", Data: "source==ext",
		Fields: map[string][]string{"*": {sharing.FieldAll}},
	}
}

// A restricted principal that cannot see the note it stored (still in
// the inbox, which no restricted viewer reads; moved out of its grant's
// scope; grant revoked; deleted) replays its key and is answered as for
// a deleted note: 409, nothing of the note.
func TestCaptureInbox_ReplayAfterVisibilityNarrowedLeaksNothing(t *testing.T) {
	for name, narrow := range map[string]func(t *testing.T, e *replayEnv, id string){
		"still in the inbox": func(t *testing.T, e *replayEnv, id string) {},
		"moved out of scope": func(t *testing.T, e *replayEnv, id string) {
			e.enrich(t, id, func(o *storage.KnowledgeObject) { o.Source = "private" })
		},
		"grant revoked": func(t *testing.T, e *replayEnv, id string) {
			e.enrich(t, id, nil)
			aud, err := e.driver.Sharing().Audiences().GetByName(ownerCtx(), sourcedPolicy().Name)
			require.NoError(t, err)
			require.NoError(t, e.driver.Sharing().Audiences().RemoveMember(ownerCtx(), aud.ID, replayWriter))
		},
		"deleted": func(t *testing.T, e *replayEnv, id string) {
			require.NoError(t, e.driver.Objects().Delete(ownerCtx(), id))
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newReplayEnv(t, sourcedPolicy())
			body := map[string]any{"content": "writer's note", "source": "ext", "idempotency_key": "k-narrow"}
			id := inboxID(t, e.post(t, replayWriterToken, body))

			narrow(t, e, id)

			rr := e.post(t, replayWriterToken, body)
			require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
			got := rr.Body.String()
			for _, leak := range []string{id, replaySecret, "writer's note"} {
				assert.NotContains(t, got, leak)
			}
		})
	}
}

// The deleted and the no-longer-visible note answer one message: the
// 409 does not tell a restricted principal which happened.
func TestCaptureInbox_ReplayConflictIsOneAnswer(t *testing.T) {
	answer := func(narrow func(e *replayEnv, id string)) string {
		e := newReplayEnv(t, sourcedPolicy())
		body := map[string]any{"content": "writer's note", "source": "ext", "idempotency_key": "k-one"}
		id := inboxID(t, e.post(t, replayWriterToken, body))
		narrow(e, id)
		rr := e.post(t, replayWriterToken, body)
		require.Equal(t, http.StatusConflict, rr.Code, rr.Body.String())
		return rr.Body.String()
	}
	deleted := answer(func(e *replayEnv, id string) {
		require.NoError(t, e.driver.Objects().Delete(ownerCtx(), id))
	})
	hidden := answer(func(e *replayEnv, id string) {
		e.enrich(t, id, func(o *storage.KnowledgeObject) { o.Source = "private" })
	})
	assert.JSONEq(t, deleted, hidden)
}

// A restricted principal still allowed the note gets it as a GET
// answers it: rendered through its grant, never the stored object.
func TestCaptureInbox_RestrictedReplayIsRendered(t *testing.T) {
	e := newReplayEnv(t, sharing.Policy{
		Name: "replay-source-only", Data: "source==ext",
		Fields: map[string][]string{"*": {sharing.FieldSource}},
	})
	body := map[string]any{"content": "writer's note", "source": "ext", "idempotency_key": "k-render"}
	id := inboxID(t, e.post(t, replayWriterToken, body))
	e.enrich(t, id, nil)

	rr := e.post(t, replayWriterToken, body)
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	assert.Equal(t, id, inboxID(t, rr))
	assert.NotContains(t, rr.Body.String(), replaySecret)
	assert.NotContains(t, rr.Body.String(), "writer's note")

	viaGet := e.get(t, replayWriterToken, id)
	require.Equal(t, http.StatusOK, viaGet.Code, viaGet.Body.String())
	assert.JSONEq(t, viaGet.Body.String(), rr.Body.String())
}

// The owner's replay answers the note as stored now, enrichment and all.
func TestCaptureInbox_OwnerReplayIsStoredNote(t *testing.T) {
	e := newReplayEnv(t, sourcedPolicy())
	body := map[string]any{"content": "owner's note", "idempotency_key": "k-owner"}
	id := inboxID(t, e.post(t, replayOwnerToken, body))
	e.enrich(t, id, nil)

	rr := e.post(t, replayOwnerToken, body)
	require.Equal(t, http.StatusCreated, rr.Code, rr.Body.String())
	var got storage.KnowledgeObject
	raw, err := io.ReadAll(rr.Body)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &got))
	assert.Equal(t, id, got.ID)
	assert.Equal(t, "owner's note", got.RawContent)
	require.NotEmpty(t, got.Tags)
	assert.Equal(t, replaySecret, got.Tags[len(got.Tags)-1].Label)
	assert.True(t, strings.Contains(string(raw), replaySecret))
}
