package http

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/signup"
)

// outbox is a mailer that keeps what it was asked to send.
type outbox struct {
	mu   sync.Mutex
	sent []sentMail
	fail bool
}

type sentMail struct{ to, subject, body string }

func (o *outbox) Send(_ context.Context, to, subject, body string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.fail {
		return errors.New("relay down")
	}
	o.sent = append(o.sent, sentMail{to, subject, body})
	return nil
}

func (o *outbox) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.sent)
}

func (o *outbox) last() sentMail {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.sent[len(o.sent)-1]
}

// challengeFn adapts a func to signup.Challenge.
type challengeFn func(token string) error

func (c challengeFn) Verify(_ context.Context, token, _ string) error { return c(token) }

// signupFx is a topic fixture whose router serves the signup route over
// an outbox.
type signupFx struct {
	*topicFixture
	mail   *outbox
	svc    *signup.Service
	secret string // the blog group's auto-approval ticket
}

type signupOpt func(*signup.Service)

func newSignupFx(t *testing.T, opts ...signupOpt) *signupFx {
	t.Helper()
	tf := newTopicFixture(t)
	fx := &signupFx{topicFixture: tf, mail: &outbox{}}
	tf.signupOrigins = []string{"https://blog.example.net"}
	tf.signupFn = func(tickets *authn.Tickets) *signup.Service {
		fx.svc = &signup.Service{
			Tickets: tf.signupTickets, Invites: tickets, Sharing: tf.bundle.svc.Store(ownerCtx()).Sharing(),
			Mailer: fx.mail, Challenge: signup.Disabled{}, PublicURL: publicURL, VerifyTTL: 24 * time.Hour,
			DefaultApproval: config.ApprovalManual, Now: tf.clock.now,
		}
		for _, o := range opts {
			o(fx.svc)
		}
		return fx.svc
	}
	tf.startCeremonies(config.AuthSignInInvite, config.AuthSignInLink)
	var err error
	fx.secret, _, err = tf.signupTickets.Mint(context.Background(), authn.SignupMint{
		Group: "blog", Topics: []string{"a", "b"}, Approval: "auto",
	})
	require.NoError(t, err)
	return fx
}

func (f *signupFx) signup(body map[string]any, opts ...reqOpt) *http.Response {
	f.t.Helper()
	return f.do(http.MethodPost, SignupPath, body, opts...)
}

var linkRe = regexp.MustCompile(`#t=([A-Za-z0-9_-]+)`)

// verify follows the link in the last mail and returns the session.
func (f *signupFx) verify() *http.Cookie {
	f.t.Helper()
	m := linkRe.FindStringSubmatch(f.mail.last().body)
	require.Len(f.t, m, 2, f.mail.last().body)
	resp := f.redeemInvite(m[1])
	require.Equal(f.t, http.StatusOK, resp.StatusCode, errBody(f.t, resp))
	return sessionCookieOf(f.t, resp)
}

func TestSignupAutoApprovalEndsInTopicView(t *testing.T) {
	f := newSignupFx(t)
	resp := f.signup(map[string]any{"email": "Ann@Example.org", "ticket": f.secret, "topics": []string{"a"}})
	require.Equal(t, http.StatusAccepted, resp.StatusCode, errBody(t, resp))
	require.Equal(t, 1, f.mail.count())
	assert.Equal(t, "ann@example.org", f.mail.last().to)
	assert.Contains(t, f.mail.last().body, publicURL+"/ui/invite#t=")

	c := f.verify()
	assert.Equal(t, []string{f.a}, f.visible(c), "only the topic asked for")
}

func TestSignupAllTicketTopicsByDefault(t *testing.T) {
	f := newSignupFx(t)
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "a@example.org", "ticket": f.secret}).StatusCode)
	assert.ElementsMatch(t, []string{f.a, f.b}, f.visible(f.verify()))
}

func TestSignupManualApprovalVerifiesIntoNothing(t *testing.T) {
	f := newSignupFx(t)
	secret, _, err := f.signupTickets.Mint(context.Background(), authn.SignupMint{Group: "customers", Topics: []string{"b"}, Approval: "manual"})
	require.NoError(t, err)
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "c@example.org", "ticket": secret}).StatusCode)
	c := f.verify()
	assert.Empty(t, f.visible(c), "not approved: nothing shared")
	resp := f.do(http.MethodGet, "/api/v1/self/subscriptions", nil, withCookie(c), fromUI)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Empty(t, decodeBody[struct {
		Topics []string `json:"topics"`
	}](t, resp).Topics)
}

func TestSignupAnswersAlikeAndSendsNothingWhenRefused(t *testing.T) {
	f := newSignupFx(t)
	revoked, rtk, err := f.signupTickets.Mint(context.Background(), authn.SignupMint{Group: "blog", Topics: []string{"a"}})
	require.NoError(t, err)
	require.NoError(t, f.signupTickets.Revoke(context.Background(), rtk.ID))

	good := f.signup(map[string]any{"email": "ok@example.org", "ticket": f.secret})
	require.Equal(t, http.StatusAccepted, good.StatusCode)
	goodBody := readBody(t, good)
	require.Equal(t, 1, f.mail.count())

	cases := map[string]map[string]any{
		"unknown ticket":    {"email": "x1@example.org", "ticket": "nope"},
		"revoked ticket":    {"email": "x2@example.org", "ticket": revoked},
		"topic not on it":   {"email": "x3@example.org", "ticket": f.secret, "topics": []string{"zzz"}},
		"same email again":  {"email": "ok@example.org", "ticket": f.secret},
		"empty ticket":      {"email": "x4@example.org", "ticket": ""},
		"no ticket at all":  {"email": "x5@example.org"},
		"mixed-case repeat": {"email": "OK@example.org", "ticket": f.secret},
	}
	for name, body := range cases {
		resp := f.signup(body)
		assert.Equal(t, http.StatusAccepted, resp.StatusCode, name)
		assert.Equal(t, goodBody, readBody(t, resp), name+": same body")
	}
	assert.Equal(t, 1, f.mail.count(), "no mail for any refusal")
}

func TestSignupMalformedIsBadRequest(t *testing.T) {
	f := newSignupFx(t)
	for _, email := range []string{"", "not-an-email", "a@b.c\r\nBcc: x@y.z", "Name <a@example.org>"} {
		resp := f.signup(map[string]any{"email": email, "ticket": f.secret})
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode, email)
	}
	assert.Zero(t, f.mail.count())
}

func TestSignupGlobalMailBudget(t *testing.T) {
	f := newSignupFx(t, func(s *signup.Service) { s.MailBudget = 2 })
	for i, e := range []string{"a@example.org", "b@example.org", "c@example.org"} {
		require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": e, "ticket": f.secret}).StatusCode, i)
	}
	assert.Equal(t, 2, f.mail.count(), "the third is over the hour's budget")
	f.clock.t = f.clock.t.Add(61 * time.Minute)
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "c@example.org", "ticket": f.secret}).StatusCode)
	assert.Equal(t, 3, f.mail.count(), "the budget refills")
}

func TestSignupPendingCapPerTicket(t *testing.T) {
	f := newSignupFx(t)
	secret, _, err := f.signupTickets.Mint(context.Background(), authn.SignupMint{Group: "blog", Topics: []string{"a"}, Approval: "auto", MaxPending: 2})
	require.NoError(t, err)
	for _, e := range []string{"a@example.org", "b@example.org", "c@example.org"} {
		require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": e, "ticket": secret}).StatusCode)
	}
	assert.Equal(t, 2, f.mail.count())
}

func TestSignupMailFailureFreesTheSlot(t *testing.T) {
	f := newSignupFx(t)
	secret, _, err := f.signupTickets.Mint(context.Background(), authn.SignupMint{Group: "blog", Topics: []string{"a"}, Approval: "auto", MaxPending: 1})
	require.NoError(t, err)
	f.mail.fail = true
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "a@example.org", "ticket": secret}).StatusCode)
	f.mail.fail = false
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "a@example.org", "ticket": secret}).StatusCode)
	assert.Equal(t, 1, f.mail.count(), "the failed attempt kept neither the slot nor the cooldown")
}

func TestSignupChallenge(t *testing.T) {
	f := newSignupFx(t, func(s *signup.Service) {
		s.Challenge = challengeFn(func(token string) error {
			if token != "human" {
				return signup.ErrChallengeFailed
			}
			return nil
		})
	})
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "a@example.org", "ticket": f.secret}).StatusCode)
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "a@example.org", "ticket": f.secret, "challenge_token": "bot"}).StatusCode)
	assert.Zero(t, f.mail.count(), "no token, wrong token: same 202, no mail")
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "a@example.org", "ticket": f.secret, "challenge_token": "human"}).StatusCode)
	assert.Equal(t, 1, f.mail.count())
}

func TestSignupCrossOrigin(t *testing.T) {
	f := newSignupFx(t)
	body := map[string]any{"email": "a@example.org", "ticket": f.secret}

	resp := f.signup(body, withHeader("Origin", "https://evil.example"))
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Zero(t, f.mail.count())

	resp = f.signup(body, withHeader("Origin", "https://blog.example.net"))
	assert.Equal(t, http.StatusAccepted, resp.StatusCode)
	assert.Equal(t, "https://blog.example.net", resp.Header.Get("Access-Control-Allow-Origin"))

	resp = f.do(http.MethodOptions, SignupPath, nil, withHeader("Origin", "https://blog.example.net"))
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Access-Control-Allow-Methods"), "POST")
	resp = f.do(http.MethodOptions, SignupPath, nil, withHeader("Origin", "https://evil.example"))
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestSignupRateLimitedPerAddress(t *testing.T) {
	f := newSignupFx(t)
	var last int
	for i := 0; i < ceremonyAttempts+2; i++ {
		last = f.signup(map[string]any{"email": "nope", "ticket": "x"}).StatusCode
	}
	assert.Equal(t, http.StatusTooManyRequests, last)
}

func TestSignupRouteAbsentUnlessConfigured(t *testing.T) {
	f := newTopicFixture(t)
	resp := f.do(http.MethodPost, SignupPath, map[string]any{"email": "a@example.org", "ticket": "x"})
	assert.NotEqual(t, http.StatusAccepted, resp.StatusCode)
	assert.Contains(t, []int{http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusUnauthorized}, resp.StatusCode)
}

// A verified signup of one topic never reads another topic's objects
// or the untagged one, through any read route that returns objects.
func TestSignupSubscriberIsolation(t *testing.T) {
	f := newSignupFx(t)
	require.Equal(t, http.StatusAccepted, f.signup(map[string]any{"email": "a@example.org", "ticket": f.secret, "topics": []string{"a"}}).StatusCode)
	c := f.verify()
	for _, id := range []string{f.b, f.priv} {
		resp := f.do(http.MethodGet, "/api/v1/objects/"+id, nil, withCookie(c), fromUI)
		assert.Equal(t, http.StatusNotFound, resp.StatusCode, id)
	}
	resp := f.do(http.MethodPost, "/api/v1/find", map[string]any{"query": "zebrafinch", "mode": "fts"}, withCookie(c), fromUI)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body := readBody(t, resp)
	assert.Contains(t, body, f.a)
	assert.NotContains(t, body, f.b)
	assert.NotContains(t, body, f.priv)
}

func readBody(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(b)
}
