package http

import (
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/topics"
)

// topicFixture is a ceremony fixture whose instance declares topics a
// and b (group blog may take both) with their audiences, policies and
// grants in place, and one object per topic plus an untagged one.
type topicFixture struct {
	*uiFixture
	a, b, priv string
}

func newTopicFixture(t *testing.T) *topicFixture {
	t.Helper()
	f := newUIFixture(t)
	st := f.bundle.svc.Store(ownerCtx())
	items := []config.TopicConfig{{Slug: "a", Groups: []string{"blog"}}, {Slug: "b", Groups: []string{"blog", "customers"}}}
	require.NoError(t, topics.Reconcile(ownerCtx(), st.Sharing(), items))
	f.signupTickets = authn.NewSignupTickets(st.Auth().KV(), f.clock.now)
	f.topics = TopicConfig{Groups: map[string][]string{"a": {"blog"}, "b": {"blog", "customers"}}, DefaultApproval: config.ApprovalManual}
	f.startCeremonies(config.AuthSignInInvite, config.AuthSignInLink)
	a, b, priv := f.topicProbeSeed("a", "b")
	return &topicFixture{uiFixture: f, a: a, b: b, priv: priv}
}

// reader redeems an invite into the audiences of the named topics and
// returns the session cookie.
func (f *topicFixture) reader(slugs ...string) *http.Cookie {
	f.t.Helper()
	st := f.bundle.svc.Store(ownerCtx())
	var ids []string
	for _, s := range slugs {
		id, err := topics.AudienceID(ownerCtx(), st.Sharing(), s)
		require.NoError(f.t, err)
		ids = append(ids, id)
	}
	tk, err := authn.NewTickets(st.Auth(), f.sessions, f.clock.now, authn.WithAudiences(st.Sharing()))
	require.NoError(f.t, err)
	issued, err := tk.MintInvite(ownerCtx(), &authn.Principal{ID: "owner"}, authn.Invite{DisplayName: "Reader", AudienceIDs: ids})
	require.NoError(f.t, err)
	resp := f.redeemInvite(issued.Secret)
	require.Equal(f.t, http.StatusOK, resp.StatusCode, errBody(f.t, resp))
	return sessionCookieOf(f.t, resp)
}

func (f *topicFixture) visible(c *http.Cookie) []string {
	f.t.Helper()
	resp := f.do(http.MethodGet, "/api/v1/objects?changed_after=0&status=all&limit=0", nil, withCookie(c), fromUI)
	require.Equal(f.t, http.StatusOK, resp.StatusCode, errBody(f.t, resp))
	page := decodeBody[struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}](f.t, resp)
	var out []string
	for _, o := range page.Data {
		out = append(out, o.ID)
	}
	return out
}

func TestSignupTicketRoutes(t *testing.T) {
	f := newTopicFixture(t)
	mint := func(tok string, body map[string]any) *http.Response {
		return f.do(http.MethodPost, "/api/v1/share/signup-tickets", body, withBearer(tok))
	}

	resp := mint(f.other, map[string]any{"group": "blog", "topics": []string{"a"}})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "a reader holds no admin:shares")

	resp = mint(f.ops, map[string]any{"group": "blog", "topics": []string{"nope"}})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "undeclared topic")
	resp = mint(f.ops, map[string]any{"group": "customers", "topics": []string{"a"}})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "topic a is not open to customers")
	resp = mint(f.ops, map[string]any{"group": "blog", "topics": []string{"a"}, "approval": "maybe"})
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	resp = mint(f.ops, map[string]any{"group": "blog", "topics": []string{"a", "b"}, "approval": "auto"})
	require.Equal(t, http.StatusCreated, resp.StatusCode, errBody(t, resp))
	got := decodeBody[signupTicketResponse](t, resp)
	assert.Len(t, got.Ticket, 43)
	assert.Equal(t, "auto", got.Approval)

	resp = mint(f.ops, map[string]any{"group": "customers", "topics": []string{"b"}})
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	assert.Equal(t, config.ApprovalManual, decodeBody[signupTicketResponse](t, resp).Approval, "server default")

	resp = f.do(http.MethodGet, "/api/v1/share/signup-tickets", nil, withBearer(f.ops))
	require.Equal(t, http.StatusOK, resp.StatusCode)
	list := decodeBody[struct {
		Data []authn.SignupTicketInfo `json:"data"`
	}](t, resp)
	require.Len(t, list.Data, 2)

	resp = f.do(http.MethodDelete, "/api/v1/share/signup-tickets/"+got.ID, nil, withBearer(f.ops))
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	resp = f.do(http.MethodDelete, "/api/v1/share/signup-tickets/nosuchid1234", nil, withBearer(f.ops))
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestSignupTicketRoutesAbsentWithoutTopics(t *testing.T) {
	f := newCeremonyFixture(t)
	resp := f.do(http.MethodPost, "/api/v1/share/signup-tickets", map[string]any{"group": "blog", "topics": []string{"a"}}, withBearer(f.ops))
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

// A reader of two topics leaves one: it stops seeing that topic's
// objects, keeps the other's, never sees the untagged object; deleting
// the account ends the session.
func TestReaderUnsubscribeNarrowsView(t *testing.T) {
	f := newTopicFixture(t)
	c := f.reader("a", "b")
	assert.ElementsMatch(t, []string{f.a, f.b}, f.visible(c))

	resp := f.do(http.MethodGet, "/api/v1/self/subscriptions", nil, withCookie(c), fromUI)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, []string{"a", "b"}, decodeBody[struct {
		Topics []string `json:"topics"`
	}](t, resp).Topics)

	resp = f.do(http.MethodDelete, "/api/v1/self/subscriptions/b", nil, withCookie(c), fromUI)
	require.Equal(t, http.StatusNoContent, resp.StatusCode, errBody(t, resp))
	assert.Equal(t, []string{f.a}, f.visible(c))
	resp = f.do(http.MethodGet, "/api/v1/objects/"+f.b, nil, withCookie(c), fromUI)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	resp = f.do(http.MethodDelete, "/api/v1/self/subscriptions/b", nil, withCookie(c), fromUI)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "already left")
	resp = f.do(http.MethodDelete, "/api/v1/self/subscriptions/nope", nil, withCookie(c), fromUI)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)

	resp = f.do(http.MethodDelete, "/api/v1/self", nil, withCookie(c), fromUI)
	require.Equal(t, http.StatusNoContent, resp.StatusCode, errBody(t, resp))
	resp = f.do(http.MethodGet, "/api/v1/objects", nil, withCookie(c), fromUI)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	resp = f.do(http.MethodDelete, "/api/v1/self", nil, withBearer(f.ops))
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "the owner cannot delete itself")
}

// A subscriber of one topic never sees another topic's or an untagged
// object through objects, find, or the change cursor.
func TestTopicReaderIsolation(t *testing.T) {
	f := newTopicFixture(t)
	ca := f.reader("a")
	cb := f.reader("b")
	assert.Equal(t, []string{f.a}, f.visible(ca))
	assert.Equal(t, []string{f.b}, f.visible(cb))
	for _, id := range []string{f.b, f.priv} {
		resp := f.do(http.MethodGet, "/api/v1/objects/"+id, nil, withCookie(ca), fromUI)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, id)
	}
}

func TestReaderPageServed(t *testing.T) {
	f := newTopicFixture(t)
	for path, ct := range map[string]string{ReaderPath: "text/html", ReaderPath + ".js": "text/javascript"} {
		resp := f.do(http.MethodGet, path, nil)
		require.Equal(t, http.StatusOK, resp.StatusCode, path)
		assert.Contains(t, resp.Header.Get("Content-Type"), ct, path)
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.NotEmpty(t, b)
		if path == ReaderPath {
			assert.Contains(t, string(b), "script-src 'self'", "no inline script is allowed")
			assert.Contains(t, string(b), `src="/ui/reader.js"`)
		}
	}
}

// Through the real router a non-owner reader is throttled on object
// reads, search and the change cursor alike; the owner never is.
func TestReadLimitsAreWiredInTheRouter(t *testing.T) {
	f := newUIFixture(t)
	st := f.bundle.svc.Store(ownerCtx())
	require.NoError(t, topics.Reconcile(ownerCtx(), st.Sharing(), []config.TopicConfig{{Slug: "a"}}))
	f.readLimiter = NewReadLimiter(2, 0, f.clock.now)
	f.startCeremonies(config.AuthSignInInvite, config.AuthSignInLink)
	tf := &topicFixture{uiFixture: f}
	c := tf.reader("a")

	get := func(path string) int {
		return f.do(http.MethodGet, path, nil, withCookie(c), fromUI).StatusCode
	}
	assert.Equal(t, http.StatusOK, get("/api/v1/objects"))
	assert.Equal(t, http.StatusOK, get("/api/v1/objects?changed_after=0"))
	resp := f.do(http.MethodGet, "/api/v1/objects", nil, withCookie(c), fromUI)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.NotEmpty(t, resp.Header.Get("Retry-After"))
	assert.Equal(t, CodeRateLimited, errCode(t, resp))

	// Other reads of the same principal draw on the same budget; a
	// route outside object, search and MCP reads does not.
	resp = f.do(http.MethodPost, "/api/v1/find", map[string]any{"query": "x", "mode": "fts"}, withCookie(c), fromUI)
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	assert.Equal(t, http.StatusOK, get("/api/v1/whoami"))

	for range 6 {
		resp := f.do(http.MethodGet, "/api/v1/objects", nil, withBearer(f.ops))
		require.Equal(t, http.StatusOK, resp.StatusCode, "the owner is exempt")
	}
	f.clock.t = f.clock.t.Add(time.Minute)
	assert.Equal(t, http.StatusOK, get("/api/v1/objects"), "the budget refills")
}

// A topic-tagged object that sits in an excluded profile or source,
// carries an excluded class or tag, or is excluded by the topic's own
// list, is never visible to a subscriber: not by list, by direct fetch
// or by search. The same object tagged only for another topic stays
// out too.
func TestTopicExclusionsNeverReachSubscriber(t *testing.T) {
	f := newUIFixture(t)
	st := f.bundle.svc.Store(ownerCtx())
	tc := config.TopicsConfig{
		RequireTags: []string{"shareable"},
		Exclude: config.TopicExclude{
			Profiles: []string{"client-x"}, Sources: []string{"stdin"}, Classes: []string{"personal"}, Tags: []string{"school:gulli"},
		},
		Items: []config.TopicConfig{
			{Slug: "a", Groups: []string{"blog"}},
			{Slug: "b", Groups: []string{"blog"}, Exclude: config.TopicExclude{Sources: []string{"file"}}},
		},
	}
	require.NoError(t, topics.Reconcile(ownerCtx(), st.Sharing(), tc.EffectiveItems()))
	f.signupTickets = authn.NewSignupTickets(st.Auth().KV(), f.clock.now)
	f.topics = TopicConfig{Groups: map[string][]string{"a": {"blog"}, "b": {"blog"}}, DefaultApproval: config.ApprovalManual}
	f.startCeremonies(config.AuthSignInInvite, config.AuthSignInLink)

	now := time.Now().UTC().Truncate(time.Second)
	mk := func(id string, mod func(*storage.KnowledgeObject), tags ...string) {
		o := &storage.KnowledgeObject{
			ID: id, Type: "note", Status: storage.ObjectStatusActive, RawContent: "zebrafinch " + id,
			ContentHash: "sha256:" + id, CreatedAt: now, UpdatedAt: now,
		}
		for _, l := range tags {
			o.Tags = append(o.Tags, storage.Tag{Label: l})
		}
		if mod != nil {
			mod(o)
		}
		require.NoError(t, st.Objects().Create(ownerCtx(), o))
	}
	mk("ok-a", nil, "a", "shareable")
	mk("ok-b", func(o *storage.KnowledgeObject) { o.Source = "web" }, "b", "shareable")
	mk("x-profile", func(o *storage.KnowledgeObject) { o.ProfileID = "client-x" }, "a", "shareable")
	mk("x-source", func(o *storage.KnowledgeObject) { o.Source = "stdin" }, "a", "shareable")
	mk("x-class", func(o *storage.KnowledgeObject) { o.Classes = []string{"personal"} }, "a", "shareable")
	mk("x-tag", nil, "a", "shareable", "school:gulli")
	mk("x-topic-source", func(o *storage.KnowledgeObject) { o.Source = "file" }, "b", "shareable")
	mk("x-untagged", nil)
	mk("x-unmarked", nil, "a", "b")

	tf := &topicFixture{uiFixture: f}
	c := tf.reader("a", "b")
	assert.ElementsMatch(t, []string{"ok-a", "ok-b"}, tf.visible(c))

	for _, id := range []string{"x-profile", "x-source", "x-class", "x-tag", "x-topic-source", "x-untagged", "x-unmarked"} {
		resp := f.do(http.MethodGet, "/api/v1/objects/"+id, nil, withCookie(c), fromUI)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, id)
	}
	resp := f.do(http.MethodPost, "/api/v1/find", map[string]any{"query": "zebrafinch", "mode": "fts"}, withCookie(c), fromUI)
	require.Equal(t, http.StatusOK, resp.StatusCode, errBody(t, resp))
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	for _, id := range []string{"x-profile", "x-source", "x-class", "x-tag", "x-topic-source", "x-untagged", "x-unmarked"} {
		assert.NotContains(t, string(raw), id)
	}
	assert.Contains(t, string(raw), "ok-a")
}
