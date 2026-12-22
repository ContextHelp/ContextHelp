package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/bosaccess"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestHoldsHTTPAPIAndEnforcement(t *testing.T) {
	driver := storageutil.NewTestDriver(t)
	srv := dpkmstest.Start(t, driver, dpkmstest.WithKeys())

	require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
		ID: "o-hold-1", Type: "note", Status: "active",
		RawContent: "preserved text", TextContent: "preserved text",
		CreatedAt: writeSeedTime, UpdatedAt: writeSeedTime,
	}))

	// Reject empty reason.
	resp, body := sendJSON(t, srv, http.MethodPost, "/api/v1/holds", dpkmstest.RoleAdmin, map[string]any{
		"object_id": "o-hold-1", "hold_id": "h-1", "reason": "",
	})
	require.Equal(t, http.StatusBadRequest, resp.StatusCode, string(body))

	// Place an operator hold.
	resp, body = sendJSON(t, srv, http.MethodPost, "/api/v1/holds", dpkmstest.RoleAdmin, map[string]any{
		"object_id": "o-hold-1", "hold_id": "h-op-1", "reason": "litigation hold",
	})
	require.Equal(t, http.StatusCreated, resp.StatusCode, string(body))

	// List active holds (admin-only).
	resp, body = sendJSON(t, srv, http.MethodGet, "/api/v1/holds?object_id=o-hold-1", dpkmstest.RoleAdmin, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var listResp struct {
		Total int `json:"total"`
	}
	require.NoError(t, json.Unmarshal(body, &listResp))
	require.Equal(t, 1, listResp.Total)

	// PATCH and DELETE are refused with 409 hold_in_force.
	resp, body = sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hold-1", dpkmstest.RoleAdmin, map[string]any{"type": "edited"})
	require.Equal(t, http.StatusConflict, resp.StatusCode, string(body))
	require.Contains(t, string(body), "hold_in_force")

	resp, body = sendJSON(t, srv, http.MethodDelete, "/api/v1/objects/o-hold-1", dpkmstest.RoleAdmin, nil)
	require.Equal(t, http.StatusConflict, resp.StatusCode, string(body))
	require.Contains(t, string(body), "hold_in_force")

	// The operator releases its hold -> PATCH succeeds.
	resp, body = sendJSON(t, srv, http.MethodDelete, "/api/v1/holds/h-op-1?object_id=o-hold-1&reason=closed", dpkmstest.RoleAdmin, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	resp, body = sendJSON(t, srv, http.MethodPatch, "/api/v1/objects/o-hold-1", dpkmstest.RoleAdmin, map[string]any{"type": "edited"})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
}

const (
	holdPeer    = "prn_authority"
	holdScope   = "bos://core.business_scopes/business_scopes_00000000000000000000000001"
	heldObject  = "o-authority-held"
	heldKey     = "bos://core.documents/doc_authority"
	heldByPeer  = "lit-authority"
	codeNotAuth = "NOT_AUTHORITY"
)

// holdAuthorityServer starts a protected instance bound to one access
// authority, the peer principal holdPeer, and returns it with the peer's
// key. The authority holds every scope, so the routes it is refused are
// refused for what it is, not for a missing scope.
func holdAuthorityServer(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) (*dpkmstest.Server, storage.StorageDriver, string) {
	t.Helper()
	driver := newDriver(t)
	peer, err := bosaccess.Open(bosaccess.DeclaredProfile("test"), &bosaccess.MemStore{}, nil)
	require.NoError(t, err)
	srv := dpkmstest.Start(t, driver, dpkmstest.WithKeys(), dpkmstest.WithAuthority(peer), dpkmstest.WithAuthorityBinding(holdPeer, holdScope))
	ctx := ownerCtx()
	require.NoError(t, driver.Auth().Principals().Create(ctx, &storage.Principal{
		ID: holdPeer, Kind: storage.PrincipalKindPeer, DisplayName: "authority", Roles: []string{authn.RoleAdmin}}))
	secret, _, err := authn.NewKeysOver(driver.Auth(), nil).Mint(ctx, authn.MintKey{PrincipalID: holdPeer, Name: "authority"})
	require.NoError(t, err)
	now := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, driver.Objects().Create(ctx, &storage.KnowledgeObject{
		ID: heldObject, Type: "document", Status: storage.ObjectStatusActive,
		RawContent: "kept for counsel", TextContent: "kept for counsel",
		Source: service.AuthoritySource, SourceKey: heldKey, CreatedAt: now, UpdatedAt: now,
	}))
	return srv, driver, secret
}

// sendAs sends body (JSON, or none) to path with token as the bearer.
func sendAs(t *testing.T, srv *dpkmstest.Server, token, method, path string, body any) (int, []byte) {
	t.Helper()
	var rd io.Reader = http.NoBody
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, srv.URL+path, rd)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, out
}

func errorCode(t *testing.T, body []byte) string {
	t.Helper()
	var env httpserver.ErrorEnvelope
	require.NoError(t, json.Unmarshal(body, &env), string(body))
	return env.Error.Code
}

func heldBy(t *testing.T, driver storage.StorageDriver, holdID string) []storage.ObjectHold {
	t.Helper()
	got, err := driver.Holds().ListAllActive(ownerCtx(), storage.HoldFilter{HoldID: holdID})
	require.NoError(t, err)
	return got
}

// obligation submits one bos.obligations/v1 document of kind for the
// held subject as token.
func obligation(t *testing.T, srv *dpkmstest.Server, token, id, kind string) (int, []byte) {
	t.Helper()
	return sendAs(t, srv, token, http.MethodPost, "/bos/v1/obligations", map[string]any{
		"id": id, "kind": kind, "hold": heldByPeer, "subjects": []string{heldKey},
		"effective_at": time.Now().UTC().Format(time.RFC3339),
	})
}

// RunHoldAuthoritySuite pins over REST that only the access authority
// releases a hold it placed: an administrator key naming the
// authority's source is refused 403 NOT_AUTHORITY on every hold and
// erase route and nothing changes; the authority peer releases its hold
// by obligation (the holds routes are the owner's, which the peer is
// not); a private instance's owner is the authority only when one is
// bound, and with none bound releases the authority's hold as the
// operator; operator holds are placed and released as before.
func RunHoldAuthoritySuite(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	t.Run("an administrator cannot act as the authority", func(t *testing.T) {
		srv, driver, peer := holdAuthorityServer(t, newDriver)
		code, body := obligation(t, srv, peer, "ob-hold-1", "hold")
		require.Equal(t, http.StatusOK, code, string(body))
		require.Len(t, heldBy(t, driver, heldByPeer), 1)

		admin := srv.Token(dpkmstest.RoleAdmin)
		for _, path := range []string{
			"/api/v1/holds/" + heldByPeer + "?object_id=" + heldObject + "&source=bos&reason=try",
			"/api/v1/holds/" + heldByPeer + "?source_key=" + heldKey + "&source=bos&reason=try",
			"/api/v1/holds/" + heldByPeer + "?source=bos",
			"/api/v1/holds/" + heldByPeer + "?source=%20bos%20",
		} {
			code, body := sendAs(t, srv, admin, http.MethodDelete, path, nil)
			assert.Equal(t, http.StatusForbidden, code, path)
			assert.Equal(t, codeNotAuth, errorCode(t, body), path)
		}
		code, body = sendAs(t, srv, admin, http.MethodDelete, "/api/v1/holds/"+heldByPeer+"?reason=try", nil)
		assert.Equal(t, http.StatusForbidden, code, string(body))

		code, body = obligation(t, srv, admin, "ob-release-admin", "release")
		assert.Equal(t, http.StatusForbidden, code, string(body))
		assert.Len(t, heldBy(t, driver, heldByPeer), 1, "the authority's hold stays in force")

		for name, req := range map[string]map[string]any{
			"authority source": {"object_id": heldObject, "hold_id": "h-claimed", "source": "bos", "reason": "r"},
			"other source":     {"object_id": heldObject, "hold_id": "h-claimed", "source": "regulator", "reason": "r"},
			"actor named":      {"object_id": heldObject, "hold_id": "h-claimed", "placed_by": "bos", "reason": "r"},
		} {
			code, body := sendAs(t, srv, admin, http.MethodPost, "/api/v1/holds", req)
			assert.Equal(t, http.StatusForbidden, code, name)
			assert.Equal(t, codeNotAuth, errorCode(t, body), name)
		}
		assert.Empty(t, heldBy(t, driver, "h-claimed"))

		code, body = sendAs(t, srv, admin, http.MethodDelete, "/api/v1/objects/by-source?source_key="+heldKey+"&tombstone=true&source=bos", nil)
		assert.Equal(t, http.StatusForbidden, code, string(body))
		assert.Equal(t, codeNotAuth, errorCode(t, body))
		erased, err := driver.Tombstones().Exists(ownerCtx(), heldKey)
		require.NoError(t, err)
		assert.False(t, erased)
	})

	t.Run("the authority peer is refused on every /api/v1 route that would act as it", func(t *testing.T) {
		srv, driver, peer := holdAuthorityServer(t, newDriver)
		code, body := obligation(t, srv, peer, "ob-hold-3", "hold")
		require.Equal(t, http.StatusOK, code, string(body))
		before, err := driver.Objects().Get(ownerCtx(), heldObject)
		require.NoError(t, err)

		// The peer's view leaves out the owner's routes and objects, so a
		// hold or change route may answer 403 NOT_SHARED, 404 or 409 before
		// the record rule; storing a record is refused as the authority's.
		for _, rq := range apiV1AuthorityRequests() {
			code, body := sendAs(t, srv, peer, rq.method, rq.path, rq.body)
			if rq.stores {
				assert.Equal(t, http.StatusForbidden, code, "%s %s: %s", rq.method, rq.path, body)
				assert.Equal(t, codeNotAuth, errorCode(t, body), "%s %s", rq.method, rq.path)
				continue
			}
			assert.GreaterOrEqual(t, code, http.StatusBadRequest, "%s %s: %s", rq.method, rq.path, body)
		}
		assertAuthorityUntouched(t, driver, before)
	})

	t.Run("a private instance's owner never acts as the authority on /api/v1", func(t *testing.T) {
		for name, bound := range map[string]bool{"bound": true, "unbound": false} {
			t.Run(name, func(t *testing.T) {
				driver := newDriver(t)
				var opts []dpkmstest.Option
				if bound {
					peer, err := bosaccess.Open(bosaccess.DeclaredProfile("test"), &bosaccess.MemStore{}, nil)
					require.NoError(t, err)
					opts = append(opts, dpkmstest.WithAuthority(peer), dpkmstest.WithAuthorityBinding(holdPeer, holdScope))
				}
				srv := dpkmstest.Start(t, driver, opts...)
				now := time.Now().UTC().Truncate(time.Second)
				require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
					ID: heldObject, Type: "document", Status: storage.ObjectStatusActive,
					RawContent: "kept for counsel", TextContent: "kept for counsel",
					Source: service.AuthoritySource, SourceKey: heldKey, CreatedAt: now, UpdatedAt: now,
				}))
				_, err := driver.Holds().Place(ownerCtx(), &storage.ObjectHold{
					ObjectID: heldObject, SourceKey: heldKey, HoldID: heldByPeer, Source: service.AuthoritySource,
					Reason: "litigation", PlacedBy: service.AuthoritySource, PlacedAt: now,
				})
				require.NoError(t, err)
				before, err := driver.Objects().Get(ownerCtx(), heldObject)
				require.NoError(t, err)

				for _, rq := range apiV1AuthorityRequests() {
					code, body := sendAs(t, srv, "", rq.method, rq.path, rq.body)
					assert.Equal(t, http.StatusForbidden, code, "%s %s: %s", rq.method, rq.path, body)
					assert.Equal(t, codeNotAuth, errorCode(t, body), "%s %s", rq.method, rq.path)
				}
				assertAuthorityUntouched(t, driver, before)
				if bound {
					code, body := sendAs(t, srv, "", http.MethodDelete,
						"/api/v1/holds/"+heldByPeer+"?object_id="+heldObject+"&reason=try", nil)
					assert.Equal(t, http.StatusForbidden, code, string(body))
					assert.Len(t, heldBy(t, driver, heldByPeer), 1, "the operator is refused the authority's hold")
				}

				// The owner reaches the authority's acts only through the
				// access routes, and only when an authority is bound.
				code, body := obligation(t, srv, "", "ob-release-private", "release")
				operatorRelease := "/api/v1/holds/" + heldByPeer + "?object_id=" + heldObject + "&reason=done"
				if !bound {
					assert.GreaterOrEqual(t, code, http.StatusBadRequest, "no access routes without an authority: %s", body)
					assert.Len(t, heldBy(t, driver, heldByPeer), 1)
					// No authority can release it, so the operator does.
					code, body = sendAs(t, srv, "", http.MethodDelete, operatorRelease, nil)
					require.Equal(t, http.StatusOK, code, string(body))
					assert.JSONEq(t, `{"hold_id":"`+heldByPeer+`","released":1}`, string(body))
					assert.Empty(t, heldBy(t, driver, heldByPeer))
					return
				}
				require.Equal(t, http.StatusOK, code, string(body))
				assert.Empty(t, heldBy(t, driver, heldByPeer))
			})
		}
	})

	t.Run("the authority deletes its record by obligation", func(t *testing.T) {
		srv, driver, peer := holdAuthorityServer(t, newDriver)
		admin := srv.Token(dpkmstest.RoleAdmin)
		code, body := sendAs(t, srv, admin, http.MethodDelete, "/api/v1/objects/"+heldObject, nil)
		require.Equal(t, http.StatusForbidden, code, string(body))
		require.Equal(t, codeNotAuth, errorCode(t, body))

		code, body = sendAs(t, srv, peer, http.MethodPost, "/bos/v1/obligations", map[string]any{
			"id": "ob-erase-record", "kind": "erase", "subjects": []string{heldKey}, "tombstone": true,
			"effective_at": time.Now().UTC().Format(time.RFC3339),
		})
		require.Equal(t, http.StatusOK, code, string(body))
		_, err := driver.Objects().Get(ownerCtx(), heldObject)
		require.ErrorIs(t, err, storage.ErrNotFound, "the authority's erasure deletes its record")
		erased, err := driver.Tombstones().Exists(ownerCtx(), heldKey)
		require.NoError(t, err)
		assert.True(t, erased, "under its tombstone, so its feed does not store it again")
	})

	t.Run("the authority releases by obligation", func(t *testing.T) {
		srv, driver, peer := holdAuthorityServer(t, newDriver)
		code, body := obligation(t, srv, peer, "ob-hold-2", "hold")
		require.Equal(t, http.StatusOK, code, string(body))
		code, body = obligation(t, srv, peer, "ob-release-2", "release")
		require.Equal(t, http.StatusOK, code, string(body))
		assert.Empty(t, heldBy(t, driver, heldByPeer))
	})

	t.Run("the owner and the authority each keep their own hold under one id", func(t *testing.T) {
		sources := func(driver storage.StorageDriver) []string {
			var out []string
			for _, h := range heldBy(t, driver, heldByPeer) {
				out = append(out, h.Source)
			}
			return out
		}
		place := func(srv *dpkmstest.Server, admin string) {
			code, body := sendAs(t, srv, admin, http.MethodPost, "/api/v1/holds", map[string]any{
				"object_id": heldObject, "hold_id": heldByPeer, "reason": "review",
			})
			require.Equal(t, http.StatusCreated, code, string(body))
			assert.Contains(t, string(body), `"source":"operator"`)
		}
		release := func(srv *dpkmstest.Server, admin string) []byte {
			code, body := sendAs(t, srv, admin, http.MethodDelete, "/api/v1/holds/"+heldByPeer+"?object_id="+heldObject+"&reason=done", nil)
			require.Equal(t, http.StatusOK, code, string(body))
			return body
		}

		t.Run("owner first", func(t *testing.T) {
			srv, driver, peer := holdAuthorityServer(t, newDriver)
			admin := srv.Token(dpkmstest.RoleAdmin)
			place(srv, admin)
			code, body := obligation(t, srv, peer, "ob-hold-owner-first", "hold")
			require.Equal(t, http.StatusOK, code, string(body))
			assert.ElementsMatch(t, []string{"operator", service.AuthoritySource}, sources(driver), "the obligation's hold is stored")

			assert.JSONEq(t, `{"hold_id":"`+heldByPeer+`","released":1}`, string(release(srv, admin)))
			assert.Equal(t, []string{service.AuthoritySource}, sources(driver), "the owner's release leaves the authority's hold")
			code, body = sendAs(t, srv, admin, http.MethodDelete, "/api/v1/holds/"+heldByPeer+"?object_id="+heldObject+"&reason=again", nil)
			assert.Equal(t, http.StatusForbidden, code, string(body))
			assert.Equal(t, []string{service.AuthoritySource}, sources(driver))
		})

		t.Run("authority first", func(t *testing.T) {
			srv, driver, peer := holdAuthorityServer(t, newDriver)
			admin := srv.Token(dpkmstest.RoleAdmin)
			code, body := obligation(t, srv, peer, "ob-hold-authority-first", "hold")
			require.Equal(t, http.StatusOK, code, string(body))
			place(srv, admin)
			assert.ElementsMatch(t, []string{"operator", service.AuthoritySource}, sources(driver))

			code, body = obligation(t, srv, peer, "ob-release-authority-first", "release")
			require.Equal(t, http.StatusOK, code, string(body))
			assert.Equal(t, []string{"operator"}, sources(driver), "the authority's release leaves the owner's hold")
			release(srv, admin)
			assert.Empty(t, sources(driver))
		})
	})

	t.Run("operator holds are unchanged", func(t *testing.T) {
		srv, driver, _ := holdAuthorityServer(t, newDriver)
		admin := srv.Token(dpkmstest.RoleAdmin)
		code, body := sendAs(t, srv, admin, http.MethodPost, "/api/v1/holds", map[string]any{
			"object_id": heldObject, "hold_id": "op-1", "source": "operator", "reason": "review",
		})
		require.Equal(t, http.StatusCreated, code, string(body))
		code, body = sendAs(t, srv, admin, http.MethodDelete, "/api/v1/holds/op-1?object_id="+heldObject+"&reason=done", nil)
		require.Equal(t, http.StatusOK, code, string(body))
		assert.Empty(t, heldBy(t, driver, "op-1"))
	})
}

// authorityRequest is one /api/v1 request that would act as the access
// authority: under its source, or on one of its records.
type authorityRequest struct {
	method, path string
	body         any
	// stores: the request would store a new authority record.
	stores bool
}

// apiV1AuthorityRequests lists, for the held authority record, every
// /api/v1 request that would act as the authority: release, place and
// erase under its source, erase of its record's address, and storing or
// changing or deleting a record. The authority acts through /bos/v1
// only, so each is refused from every caller.
func apiV1AuthorityRequests() []authorityRequest {
	obj := "/api/v1/objects/" + heldObject
	return []authorityRequest{
		{http.MethodDelete, "/api/v1/holds/" + heldByPeer + "?source_key=" + heldKey + "&source=bos&reason=try", nil, false},
		{http.MethodDelete, "/api/v1/holds/" + heldByPeer + "?object_id=" + heldObject + "&source=bos", nil, false},
		{http.MethodPost, "/api/v1/holds", map[string]any{"object_id": heldObject, "hold_id": "h-claimed", "source": "bos", "reason": "r"}, false},
		{http.MethodDelete, "/api/v1/objects/by-source?source_key=" + heldKey + "&tombstone=true&source=bos", nil, false},
		{http.MethodDelete, "/api/v1/objects/by-source?source_key=" + heldKey + "&tombstone=true", nil, false},
		{http.MethodPost, "/api/v1/analyze", map[string]any{"content": "a record", "type": "text", "raw": true, "source": "bos", "source_key": "bos://core.documents/new"}, true},
		{http.MethodPost, "/api/v1/inbox", map[string]any{"content": "a record", "type": "text", "source": "bos"}, true},
		{http.MethodPatch, obj, map[string]any{"title": "renamed"}, false},
		{http.MethodPut, obj + "/expiry", map[string]any{"ttl": "1h"}, false},
		{http.MethodDelete, obj, nil, false},
	}
}

// assertAuthorityUntouched checks the authority's record, its hold and
// its address are as before: no change, no new hold, no tombstone, no
// new record.
func assertAuthorityUntouched(t *testing.T, driver storage.StorageDriver, before *storage.KnowledgeObject) {
	t.Helper()
	got, err := driver.Objects().Get(ownerCtx(), heldObject)
	require.NoError(t, err, "the record is not erased")
	assert.Equal(t, before.Version, got.Version, "the record is unchanged")
	assert.Len(t, heldBy(t, driver, heldByPeer), 1, "the authority's hold stays in force")
	assert.Empty(t, heldBy(t, driver, "h-claimed"))
	erased, err := driver.Tombstones().Exists(ownerCtx(), heldKey)
	require.NoError(t, err)
	assert.False(t, erased)
	all, _, err := driver.Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll, Limit: 100})
	require.NoError(t, err)
	assert.Len(t, all, 1, "nothing stored beside the record")
}

func TestHoldAuthority_SQLite(t *testing.T) {
	RunHoldAuthoritySuite(t, storageutil.NewTestDriver)
}
