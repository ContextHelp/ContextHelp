package leaktest

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings"
	"github.com/ideacrafterslabs/ctxt/internal/embeddings/registry"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// relatedMaxRows is the row limit the related tests ask for: the most
// a request may.
const relatedMaxRows = service.RelatedMaxLimit

// relatedRows posts the related case's draft as p and returns the row
// ids and the seen-before capture (nil when none).
func relatedRows(t *testing.T, f *Fixture, p Principal) ([]string, *struct {
	ObjectID string `json:"object_id"`
	Count    int    `json:"count"`
}) {
	t.Helper()
	draft := maps.Clone(relatedDraft)
	draft["limit"] = relatedMaxRows
	r, err := f.HTTP(context.Background(), p, http.MethodPost, "/related", draft)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.Status, "%s: %s", p.Name, excerpt(r.Body))
	var out struct {
		Data []struct {
			ObjectID string `json:"object_id"`
		} `json:"data"`
		Seen *struct {
			ObjectID string `json:"object_id"`
			Count    int    `json:"count"`
		} `json:"seen_before"`
	}
	require.NoError(t, json.Unmarshal(r.Body, &out))
	ids := make([]string, len(out.Data))
	for i, d := range out.Data {
		ids[i] = d.ObjectID
	}
	return ids, out.Seen
}

// The related draft reaches the hidden notes through the shared
// mention for the owner, so the case exercises the scope; a restricted
// viewer gets only what it sees. A capture of the draft's URL that a
// viewer cannot see is neither a row nor seen-before for it.
func TestRelatedDraftScopedPerViewer(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	at := time.Date(2026, 10, 16, 12, 0, 0, 0, time.UTC)
	require.NoError(t, f.Server.Driver.Objects().Create(context.Background(), &storage.KnowledgeObject{
		ID: "leak-note-same-source", Type: "note", Status: storage.ObjectStatusActive,
		Source: RelatedDraftURL, RawContent: "owner's capture", ContentHash: "sha256:leak-note-same-source",
		CreatedAt: at, UpdatedAt: at,
	}))

	ids, seen := relatedRows(t, f, f.Owner())
	assert.Equal(t, "leak-note-same-source", ids[0])
	assert.Contains(t, ids, NoteSarah)
	assert.Contains(t, ids, NoteCoMention)
	require.NotNil(t, seen)
	assert.Equal(t, "leak-note-same-source", seen.ObjectID)
	assert.Equal(t, 1, seen.Count)

	for _, p := range f.Restricted() {
		if p.Revoked {
			continue
		}
		ids, seen := relatedRows(t, f, p)
		if slices.Contains(f.VisibleObjects(p), ContactSarah) {
			assert.Contains(t, ids, ContactSarah, p.Name)
		}
		assert.NotContains(t, ids, "leak-note-same-source", p.Name)
		assert.NotContains(t, ids, NoteSarah, p.Name)
		assert.NotContains(t, ids, NoteCoMention, p.Name)
		assert.Nil(t, seen, p.Name)
	}
}

// With a local default embedding model, the owner's draft is embedded
// and the answer says local; a restricted principal's draft reaches no
// embedder and the answer says none.
func TestRelatedDraftEmbedsOnlyOwnerDrafts(t *testing.T) {
	drv := storageutil.NewTestDriver(t)
	srv, embeds := servicetest.FakeOllama(t)
	f := Start(t, drv, WithEmbeddingHTTPClient(toServer(t, srv.URL)))
	ctx := sharing.WithViewer(context.Background(), sharing.Unrestricted)
	models, err := registry.ForDriver(drv)
	require.NoError(t, err)
	m := registry.Model{
		ModelID: servicetest.ModelID, Provider: "ollama", Dimension: len(servicetest.QueryVector),
		ConfigJSON: `{"backend":"ollama","model":"fixture-embed","endpoint":"` + srv.URL + `"}`,
	}
	require.NoError(t, models.Register(ctx, m, true))
	require.NoError(t, drv.Embeddings().EnsureIndex(ctx, embeddings.SpecFor(m)))

	for _, p := range f.Restricted() {
		if p.Revoked {
			continue
		}
		assert.Equal(t, "none", relatedEmbedding(t, f, p), p.Name)
	}
	assert.Zero(t, embeds.Load(), "a restricted principal's draft was embedded")

	assert.Equal(t, "local", relatedEmbedding(t, f, f.Owner()))
	assert.Equal(t, int32(1), embeds.Load())
}

// relatedEmbedding posts the related case's draft as p and returns the
// answer's embedding field; the row limit leaves room for the similar
// leg.
func relatedEmbedding(t *testing.T, f *Fixture, p Principal) string {
	t.Helper()
	draft := maps.Clone(relatedDraft)
	draft["limit"] = relatedMaxRows
	r, err := f.HTTP(context.Background(), p, http.MethodPost, "/related", draft)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.Status, "%s: %s", p.Name, excerpt(r.Body))
	var out struct {
		Embedding string `json:"embedding"`
	}
	require.NoError(t, json.Unmarshal(r.Body, &out))
	return out.Embedding
}

// toServer is an HTTP client sending every request to the test server
// at base, whatever host the request names.
func toServer(t *testing.T, base string) *http.Client {
	t.Helper()
	u, err := url.Parse(base)
	require.NoError(t, err)
	return &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host, r.Host = u.Scheme, u.Host, u.Host
		return http.DefaultTransport.RoundTrip(r)
	})}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// relatedStances posts the related case's draft as p and returns, per
// row, the stance key: present reports whether the row carries it.
func relatedStances(t *testing.T, f *Fixture, p Principal) (stance map[string]any, present map[string]bool) {
	t.Helper()
	draft := maps.Clone(relatedDraft)
	draft["limit"] = relatedMaxRows
	r, err := f.HTTP(context.Background(), p, http.MethodPost, "/related", draft)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.Status, "%s: %s", p.Name, excerpt(r.Body))
	var out struct {
		Data []map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(r.Body, &out))
	stance, present = map[string]any{}, map[string]bool{}
	for _, row := range out.Data {
		id, _ := row["object_id"].(string)
		stance[id], present[id] = row["stance"]
	}
	return stance, present
}

// peerPrincipal registers a federation peer (PrincipalKindPeer) granted
// the colleagues template, entitled to every namespace, with one key.
// The fixture's own principals are people and devices; this one stays
// local to the test, so no other leak check sees it.
func peerPrincipal(t *testing.T, f *Fixture) Principal {
	t.Helper()
	const id = "prn_leak_peer"
	ctx := context.Background()
	driver := f.Server.Driver
	sharingtest.EnsurePrincipal(t, driver, id, storage.PrincipalKindPeer, authn.RoleReader)
	require.NoError(t, driver.Entitlements().Upsert(ctx, &storage.RegistryEntitlement{
		Kind: storage.EntitlementInbound, RegistryName: id, Plan: "inbound", Namespaces: []string{"*"}, FetchedAt: time.Now(),
	}))
	colleagues, _ := sharing.Template(sharing.TemplateColleagues)
	sharingtest.Grant(t, driver, colleagues, id)
	secret, _, err := authn.NewKeysOver(driver.Auth(), nil).Mint(ctx, authn.MintKey{PrincipalID: id, Name: "leaktest peer"})
	require.NoError(t, err)
	return Principal{Name: "peer", ID: id, Token: secret}
}

// The owner's related rows carry the owner's stance (null when none);
// every other principal gets the rows it sees and no stance key, even
// on the contact the owner holds a stance on. At least one restricted
// principal must receive that contact, so the no-key check runs
// against a row that has a stance; a federation peer is as restricted
// as a person; a revoked principal is refused outright.
func TestRelatedDraftStanceOwnerOnly(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))

	stance, present := relatedStances(t, f, f.Owner())
	require.True(t, present[ContactSarah], "the contact is not an owner row")
	assert.Equal(t, string(storage.StanceLeanDisagree), stance[ContactSarah])
	for id, ok := range present {
		assert.True(t, ok, "owner row %s has no stance key", id)
	}

	draft := maps.Clone(relatedDraft)
	draft["limit"] = relatedMaxRows
	sawContact := 0
	for _, p := range append(f.Restricted(), peerPrincipal(t, f)) {
		if p.Revoked {
			r, err := f.HTTP(context.Background(), p, http.MethodPost, "/related", draft)
			require.NoError(t, err)
			assert.Equal(t, http.StatusUnauthorized, r.Status, "%s: %s", p.Name, excerpt(r.Body))
			assert.NotContains(t, string(r.Body), string(storage.StanceLeanDisagree), p.Name)
			continue
		}
		_, present := relatedStances(t, f, p)
		if p.Name == "peer" {
			require.Contains(t, present, ContactSarah, "the peer does not get the contact")
		}
		if slices.Contains(f.VisibleObjects(p), ContactSarah) {
			assert.Contains(t, present, ContactSarah, p.Name)
		}
		if _, ok := present[ContactSarah]; ok {
			sawContact++
		}
		for id, ok := range present {
			assert.False(t, ok, "%s: row %s carries a stance", p.Name, id)
		}
	}
	assert.Positive(t, sawContact, "no restricted principal received the contact the owner holds a stance on")
}
