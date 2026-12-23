package http_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// RunAuthorityLabelSuite pins over REST that only the access authority
// stores, changes or deletes an object labelled as one of its records
// (source "bos", a bos:// source key): an administrator key, and a peer
// that is not the authority, are refused 403 NOT_AUTHORITY on every
// create, change and delete route, with or without a hold, and nothing
// is stored, changed or deleted; a plain source is stored as before.
func RunAuthorityLabelSuite(t *testing.T, newDriver func(*testing.T) storage.StorageDriver) {
	srv, driver, _ := holdAuthorityServer(t, newDriver)
	admin := srv.Token(dpkmstest.RoleAdmin)
	before, err := driver.Objects().Get(ownerCtx(), heldObject)
	require.NoError(t, err)

	refused := func(t *testing.T, token, method, path string, body any) {
		t.Helper()
		code, out := sendAs(t, srv, token, method, path, body)
		assert.Equal(t, http.StatusForbidden, code, "%s %s: %s", method, path, out)
		assert.Equal(t, codeNotAuth, errorCode(t, out), "%s %s", method, path)
	}

	t.Run("create routes", func(t *testing.T) {
		for name, body := range map[string]map[string]any{
			"source":     {"content": "forged record", "type": "text", "raw": true, "source": "bos"},
			"source key": {"content": "forged record", "type": "text", "raw": true, "source_key": heldKey},
			"url":        {"content": "bos://core.documents/fetched", "type": "url"},
		} {
			t.Run(name, func(t *testing.T) { refused(t, admin, http.MethodPost, "/api/v1/analyze", body) })
		}
		refused(t, admin, http.MethodPost, "/api/v1/inbox", map[string]any{"content": "forged", "type": "text", "source": "bos"})
		refused(t, admin, http.MethodPost, "/api/v1/capture/page", map[string]any{
			"url": "https://example.com/a", "title": "a", "content": "forged", "source_key": heldKey,
		})
		refused(t, admin, http.MethodPost, "/api/v1/lateral/candidates", map[string]any{
			"parent_id": heldObject, "url": "bos://core.documents/cand", "identity_key": "cand-1",
		})

		// A peer that is not the authority pushes an authority record.
		const otherPeer = "prn_other_peer"
		require.NoError(t, driver.Auth().Principals().Create(ownerCtx(), &storage.Principal{
			ID: otherPeer, Kind: storage.PrincipalKindPeer, DisplayName: "another node", Roles: []string{authn.RoleAdmin}}))
		peerKey, _, err := authn.NewKeysOver(driver.Auth(), nil).Mint(ownerCtx(), authn.MintKey{PrincipalID: otherPeer, Name: "node"})
		require.NoError(t, err)
		now := time.Now().UTC()
		refused(t, peerKey, http.MethodPost, "/api/v1/federation/push", map[string]any{"objects": []storage.KnowledgeObject{
			{ID: "o-pushed", Type: "note", Status: storage.ObjectStatusActive, RawContent: "pushed", Source: "bos", CreatedAt: now, UpdatedAt: now},
		}})

		all, _, err := driver.Objects().List(ownerCtx(), storage.ObjectFilter{Status: storage.ObjectStatusAll, Limit: 100})
		require.NoError(t, err)
		require.Len(t, all, 1, "nothing stored beside the authority's record")
	})

	t.Run("change routes", func(t *testing.T) {
		obj := "/api/v1/objects/" + heldObject
		refused(t, admin, http.MethodPatch, obj, map[string]any{"title": "renamed"})
		refused(t, admin, http.MethodPut, obj+"/expiry", map[string]any{"ttl": "1h"})
		refused(t, admin, http.MethodDelete, obj+"/expiry", nil)
		refused(t, admin, http.MethodPost, obj+"/reprocess", map[string]any{"step": "entity_extractor"})
		refused(t, admin, http.MethodDelete, obj, nil)
		refused(t, admin, http.MethodGet, "/api/v1/objects/by-source/check?source_key="+heldKey, nil)
		refused(t, admin, http.MethodDelete, "/api/v1/objects/by-source?source_key="+heldKey+"&tombstone=true", nil)
		erased, err := driver.Tombstones().Exists(ownerCtx(), heldKey)
		require.NoError(t, err)
		assert.False(t, erased, "no tombstone on the record's address")
		got, err := driver.Objects().Get(ownerCtx(), heldObject)
		require.NoError(t, err)
		assert.Equal(t, before.Version, got.Version, "the record is unchanged")
	})

	t.Run("deleting a record is refused with or without a hold", func(t *testing.T) {
		obj := "/api/v1/objects/" + heldObject
		refused(t, admin, http.MethodDelete, obj, nil)
		code, out := sendAs(t, srv, admin, http.MethodPost, "/api/v1/holds", map[string]any{
			"object_id": heldObject, "hold_id": "op-review", "reason": "review",
		})
		require.Equal(t, http.StatusCreated, code, string(out))
		refused(t, admin, http.MethodDelete, obj, nil)
		_, err := driver.Objects().Get(ownerCtx(), heldObject)
		require.NoError(t, err, "the record is not deleted")
	})

	t.Run("a restricted caller whose view hides the source does not erase a record by its plain key", func(t *testing.T) {
		const plainKey, recordID, viewer = "https://example.com/filed-note", "o-record-plain-key", "prn_erase_viewer"
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: recordID, Type: "note", Status: storage.ObjectStatusActive, RawContent: "file note",
			TextContent: "file note", Source: service.AuthoritySource, SourceKey: plainKey, CreatedAt: now, UpdatedAt: now,
		}))
		sharingtest.EnsurePrincipal(t, driver, viewer, storage.PrincipalKindPerson, authn.RoleAdmin)
		sharingtest.Grant(t, driver, sharing.Policy{
			Name: "notes-no-source", Data: "type==note",
			Fields: map[string][]string{"*": {sharing.FieldTags, sharing.FieldContent}},
		}, viewer)
		key, _, err := authn.NewKeysOver(driver.Auth(), nil).Mint(ownerCtx(), authn.MintKey{
			PrincipalID: viewer, Name: "viewer", Scopes: []authn.Scope{authn.ScopeReadObjects, authn.ScopeDeleteObjects},
		})
		require.NoError(t, err)
		code, out := sendAs(t, srv, key, http.MethodGet, "/api/v1/objects/"+recordID, nil)
		require.Equal(t, http.StatusOK, code, string(out))
		require.NotContains(t, string(out), plainKey, "the viewer sees the record without its source fields")

		for path, method := range map[string]string{
			"/api/v1/objects/by-source/check?source_key=" + url.QueryEscape(plainKey):               http.MethodGet,
			"/api/v1/objects/by-source?source_key=" + url.QueryEscape(plainKey) + "&tombstone=true": http.MethodDelete,
		} {
			code, out = sendAs(t, srv, key, method, path, nil)
			assert.Equal(t, http.StatusForbidden, code, "%s: %s", path, out)
			assert.Equal(t, "NOT_SHARED", errorCode(t, out), path)
			for _, hidden := range []string{"authority", "bos", plainKey, recordID, "hold"} {
				assert.NotContains(t, strings.ToLower(string(out)), strings.ToLower(hidden), path)
			}
		}
		_, err = driver.Objects().Get(ownerCtx(), recordID)
		require.NoError(t, err, "the record is kept")
		erased, err := driver.Tombstones().Exists(ownerCtx(), plainKey)
		require.NoError(t, err)
		assert.False(t, erased, "no tombstone")
	})

	t.Run("an erasure that would delete an entity page labelled as an authority record erases nothing", func(t *testing.T) {
		const plainKey, plainID, pageID = "https://example.com/paged-post", "o-paged", "o-labelled-page"
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: plainID, Type: "note", Status: storage.ObjectStatusActive, RawContent: "a post",
			TextContent: "a post", Source: plainKey, SourceKey: plainKey, CreatedAt: now, UpdatedAt: now,
		}))
		require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: pageID, Type: service.EntityPageType, Status: storage.ObjectStatusActive, RawContent: "page",
			TextContent: "page", Source: service.AuthoritySource, SourceKey: "bos://core.pages/labelled",
			Metadata: map[string]any{"entity_page": map[string]any{
				"entity_slug": "ctxt://entity/person/labelled", "source_ids": []string{plainID}, "revision_count": 1,
			}},
			CreatedAt: now, UpdatedAt: now,
		}))
		refused(t, admin, http.MethodGet, "/api/v1/objects/by-source/check?source_key="+url.QueryEscape(plainKey), nil)
		refused(t, admin, http.MethodDelete, "/api/v1/objects/by-source?source_key="+url.QueryEscape(plainKey)+"&tombstone=true", nil)
		for _, id := range []string{plainID, pageID} {
			_, err := driver.Objects().Get(ownerCtx(), id)
			require.NoError(t, err, id+" is kept")
		}
		erased, err := driver.Tombstones().Exists(ownerCtx(), plainKey)
		require.NoError(t, err)
		assert.False(t, erased, "no tombstone")
	})

	t.Run("the erasure check erases nothing", func(t *testing.T) {
		const plainKey = "https://example.com/checked-post"
		now := time.Now().UTC().Truncate(time.Second)
		require.NoError(t, driver.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: "o-checked", Type: "note", Status: storage.ObjectStatusActive, RawContent: "a post",
			TextContent: "a post", Source: plainKey, SourceKey: plainKey, CreatedAt: now, UpdatedAt: now,
		}))
		check := "/api/v1/objects/by-source/check?source_key=" + url.QueryEscape(plainKey)
		code, out := sendAs(t, srv, admin, http.MethodGet, check, nil)
		require.Equal(t, http.StatusOK, code, string(out))
		assert.JSONEq(t, `{"source_key":"`+plainKey+`","erasable":true}`, string(out))
		code, out = sendAs(t, srv, admin, http.MethodGet, check+"&source=bos", nil)
		assert.Equal(t, http.StatusBadRequest, code, string(out))
		code, out = sendAs(t, srv, admin, http.MethodPost, check, nil)
		assert.Equal(t, http.StatusMethodNotAllowed, code, "the check is a read only: %s", out)
		// The erasure refuses a request that asks for a check, rather
		// than erase.
		for _, v := range []string{"true", "false", ""} {
			code, out = sendAs(t, srv, admin, http.MethodDelete, "/api/v1/objects/by-source?check="+v+"&source_key="+url.QueryEscape(plainKey), nil)
			assert.Equal(t, http.StatusBadRequest, code, "check=%q: %s", v, out)
		}
		_, err := driver.Objects().Get(ownerCtx(), "o-checked")
		require.NoError(t, err, "the check erases nothing")
	})

	t.Run("a plain source is stored as before", func(t *testing.T) {
		code, out := sendAs(t, srv, admin, http.MethodPost, "/api/v1/analyze", map[string]any{
			"content": "a plain note", "type": "text", "raw": true, "source": "https://example.com/bos",
		})
		assert.Less(t, code, 300, string(out))
	})
}

func TestAuthorityLabel_SQLite(t *testing.T) {
	RunAuthorityLabelSuite(t, storageutil.NewTestDriver)
}
