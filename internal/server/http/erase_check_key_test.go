package http

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/keys"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// unreachableKeys is a key provider that is configured but unreachable:
// every key operation fails with keys.ErrUnavailable.
type unreachableKeys struct{ keys.Provider }

func (unreachableKeys) Current(context.Context) (string, error) { return "", keys.ErrUnavailable }
func (unreachableKeys) Wrap(context.Context, string, []byte, []byte) ([]byte, string, error) {
	return nil, "", keys.ErrUnavailable
}
func (unreachableKeys) Unwrap(context.Context, string, []byte, []byte) ([]byte, error) {
	return nil, keys.ErrUnavailable
}

// With the key unavailable and a sealed set note stored, the erasure
// check of a page's capture answers what the erasure answers, 503
// KEY_UNAVAILABLE, not erasable, though nothing is held; nothing is
// erased.
func TestEraseCheckKeyDownAnswersTheErasure(t *testing.T) {
	kp, err := keys.NewMemory("k1")
	require.NoError(t, err)
	driver := storageutil.NewTestDriver(t)
	newSvc := func(p keys.Provider) *service.Service {
		return service.NewWithOptions(driver, jobs.NewQueue(driver.Jobs()), builtins.Registry(), search.NewEngine(driver), "", nil,
			[]service.Option{service.WithKeyProvider(p)})
	}
	keyed := newSvc(kp)
	now := time.Now().UTC().Truncate(time.Second)
	highlight := func(page, id string, enc bool) {
		o := storage.KnowledgeObject{ID: id, Type: "note", RawContent: "quote " + id, Source: page,
			SourceKey: page + storage.SelectionKeyMark + id, Status: storage.ObjectStatusActive, CreatedAt: now, UpdatedAt: now}
		storage.QuoteAnchor{Exact: "quote " + id}.SetOn(&o.Metadata)
		if enc {
			require.NoError(t, service.EncryptObject(ownerCtx(), kp, &o, "", nil))
		}
		require.NoError(t, driver.Objects().Create(ownerCtx(), &o))
	}
	const sealedPage = "https://example.com/rest-sealed-elsewhere"
	highlight(sealedPage, "rk-enc", true)
	_, err = keyed.SetPageNote(ownerCtx(), sealedPage, "REST-SEALED-CANARY", 0)
	require.NoError(t, err)
	const page = "https://example.com/rest-unheld"
	highlight(page, "rk-1", false)
	key := page + storage.SelectionKeyMark + "rk-1"

	srv := httptest.NewServer(NewRouter(newSvc(unreachableKeys{kp}), false, nil))
	t.Cleanup(srv.Close)
	send := func(method, path string) (int, string) {
		req, err := http.NewRequest(method, srv.URL+path, nil)
		require.NoError(t, err)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(body)
	}
	q := "source_key=" + url.QueryEscape(key)
	for path, method := range map[string]string{
		"/api/v1/objects/by-source/check?" + q: http.MethodGet,
		"/api/v1/objects/by-source?" + q:       http.MethodDelete,
	} {
		code, body := send(method, path)
		assert.Equal(t, http.StatusServiceUnavailable, code, "%s %s: %s", method, path, body)
		assert.Contains(t, body, "KEY_UNAVAILABLE", path)
		assert.NotContains(t, body, "erasable", path)
		assert.NotContains(t, body, "CANARY", path)
		assert.NotContains(t, body, "example.com", path)
	}
	_, err = driver.Objects().Get(ownerCtx(), "rk-1")
	require.NoError(t, err, "nothing is erased")
}
