package http

import (
	"bufio"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// topicProbe seeds one object per topic and one untagged object, then
// returns the ids.
func (f *uiFixture) topicProbeSeed(tagA, tagB string) (a, b, untagged string) {
	f.t.Helper()
	now := time.Now().UTC().Truncate(time.Second)
	mk := func(id, content string, tags ...string) {
		o := &storage.KnowledgeObject{
			ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: content,
			ContentHash: "sha256:" + id, CreatedAt: now, UpdatedAt: now,
		}
		for _, l := range tags {
			o.Tags = append(o.Tags, storage.Tag{Label: l})
		}
		require.NoError(f.t, f.bundle.svc.Store(ownerCtx()).Objects().Create(ownerCtx(), o))
	}
	mk("obj-topic-a", "zebrafinch alpha reading list", tagA)
	mk("obj-topic-b", "zebrafinch beta reading list", tagB)
	mk("obj-private", "zebrafinch private journal")
	return "obj-topic-a", "obj-topic-b", "obj-private"
}

// A person who redeems an invite into an audience granted a policy
// `tag==topic-a` pulls only topic-a objects, by session cookie and by
// their own API key, through list, change cursor, search and events.
func TestTopicReaderPull(t *testing.T) {
	f := newCeremonyFixture(t)
	a, b, priv := f.topicProbeSeed("topic-a", "topic-b")

	require.Equal(t, http.StatusCreated, f.createAudience(f.ops, "topic-a").StatusCode)
	resp := f.doPolicy(http.MethodPost, "/api/v1/share/policies", "name: topic-a\ndata: \"tag==topic-a\"\nfields:\n  \"*\": [title, summary, tags, created_at]\ncapabilities:\n  search: [fts]\n", withBearer(f.ops))
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))
	resp = f.do(http.MethodPost, "/api/v1/share/grants", map[string]any{"audience": "topic-a", "policy": "topic-a"}, withBearer(f.ops))
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))

	resp = f.do(http.MethodPost, "/api/v1/share/invites", map[string]any{"display_name": "Reader", "audience": "topic-a"}, withBearer(f.ops))
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))
	resp = f.redeemInvite(secretOf(t, decodeBody[linkResponse](t, resp).URL))
	require.Equal(t, http.StatusOK, resp.StatusCode, errBody(t, resp))
	cookie := sessionCookieOf(t, resp)

	ids := func(resp *http.Response) []string {
		require.Equal(t, http.StatusOK, resp.StatusCode, errBody(t, resp))
		page := decodeBody[struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}](t, resp)
		var out []string
		for _, o := range page.Data {
			out = append(out, o.ID)
		}
		return out
	}

	// Session cookie, change-order pull.
	got := ids(f.do(http.MethodGet, "/api/v1/objects?changed_after=0&status=all&limit=0", nil, withCookie(cookie), fromUI))
	assert.Equal(t, []string{a}, got)

	// Direct fetch of the other topic and the untagged object.
	for _, id := range []string{b, priv} {
		resp = f.do(http.MethodGet, "/api/v1/objects/"+id, nil, withCookie(cookie), fromUI)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, id)
	}

	// GET /search is the RSQL mode: closed without search:rsql.
	resp = f.do(http.MethodGet, "/api/v1/search?q=zebrafinch", nil, withCookie(cookie), fromUI)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	// POST /find (fts) sees the shared object only.
	resp = f.do(http.MethodPost, "/api/v1/find", map[string]any{"query": "zebrafinch", "mode": "fts"}, withCookie(cookie), fromUI)
	require.Equal(t, http.StatusOK, resp.StatusCode, errBody(t, resp))
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	body := string(raw)
	t.Logf("find body: %s", body)
	assert.Contains(t, body, a)
	assert.NotContains(t, body, b)
	assert.NotContains(t, body, priv)

	// The reader mints its own API key and pulls with it.
	resp = f.do(http.MethodPost, "/api/v1/self/keys", map[string]any{"name": "pull"}, withCookie(cookie), fromUI)
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))
	key := decodeBody[createdKey](t, resp).Key
	got = ids(f.do(http.MethodGet, "/api/v1/objects?changed_after=0&status=all&limit=0", nil, withBearer(key)))
	assert.Equal(t, []string{a}, got)

	// Events: the stream carries no frame naming other topics.
	req, err := http.NewRequest(http.MethodGet, f.origin+"/api/v1/events", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+key)
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	if resp, err := client.Do(req); err == nil {
		sc := bufio.NewScanner(resp.Body)
		var all strings.Builder
		for sc.Scan() {
			all.WriteString(sc.Text() + "\n")
		}
		resp.Body.Close()
		t.Logf("events status=%d body=%q", resp.StatusCode, all.String())
		assert.NotContains(t, all.String(), b)
		assert.NotContains(t, all.String(), priv)
	}
}
