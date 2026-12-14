package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmstest"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// focusProfiles is an instance focus profile whose tags and topic
// vocabulary only it supplies, and whose mention namespaces leave out
// people.
var focusProfiles = config.ProfileConfig{Profiles: map[string]config.FocusProfile{
	"focus": {
		Tags:              []string{"secret-launch"},
		Schema:            config.ProfileSchema{TopicVocabulary: []string{"secret-codename"}},
		MentionNamespaces: []string{"org"},
	},
}}

// profileDraftText names the profile's terms, a person and an org.
const profileDraftText = suggestDraftText + " Acme Corporation ships it. secret-launch and secret-codename."

// suggestProfileCase is one suggest form: a prefix lookup or a draft,
// for tags or mentions.
type suggestProfileCase struct {
	name, kind, prefix string
	draft              bool
}

var suggestProfileCases = []suggestProfileCase{
	{name: "tags query", kind: "tags", prefix: "secret"},
	{name: "mentions query", kind: "mentions", prefix: "a"},
	{name: "tags draft", kind: "tags", draft: true},
	{name: "mentions draft", kind: "mentions", draft: true},
}

// newProfileSuggestFixture is the suggest fixture with API keys, the
// focus profile and an org entity besides the person.
func newProfileSuggestFixture(t *testing.T) *suggestFixture {
	t.Helper()
	f := newSuggestFixture(t, dpkmstest.WithKeys(), dpkmstest.WithProfiles(focusProfiles))
	at := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	require.NoError(t, f.Driver.Entities().Upsert(sharing.WithViewer(context.Background(), sharing.Unrestricted), &storage.Entity{
		Slug: "org/acme", Title: "Acme Corporation", Namespace: "org", CreatedAt: at, UpdatedAt: at,
	}))
	return f
}

// cli runs c through ctxt suggest with extra global flags, and returns
// the served body and the request the command sent.
func (f *suggestFixture) cli(t *testing.T, c suggestProfileCase, global ...string) (string, dpkmstest.Exchange) {
	t.Helper()
	f.tr.Reset()
	args := append([]string{"--offline"}, global...)
	args = append(args, "suggest", c.kind, "--format", "json")
	if c.draft {
		args = append(args, "--draft", "--content-file", tempText(t, "draft.txt", profileDraftText))
	} else {
		args = append(args, "--q-file", tempText(t, "q.txt", c.prefix))
	}
	out, stderr, err := f.execIO(t, "", args...)
	require.NoError(t, err, "%s %v: %s%s", c.name, global, out, stderr)
	ex := f.tr.Exchanges()
	require.Len(t, ex, 1, "%s: one request: %v", c.name, ex)
	return out, ex[0]
}

// rest sends c straight to the REST route as role, with profile when
// not empty, and returns the body.
func (f *suggestFixture) rest(t *testing.T, role string, c suggestProfileCase, profile string) string {
	t.Helper()
	var resp *http.Response
	if c.draft {
		w := service.SuggestDraftWire{Content: profileDraftText, Profile: profile, NoHostedModel: true}
		b, err := json.Marshal(w)
		require.NoError(t, err)
		resp = f.Server.Request(t, http.MethodPost, "/api/v1/suggest/"+c.kind, role, bytes.NewReader(b))
	} else {
		v := url.Values{"q": {c.prefix}}
		if profile != "" {
			v.Set("profile", profile)
		}
		resp = f.Server.Request(t, http.MethodGet, "/api/v1/suggest/"+c.kind+"?"+v.Encode(), role, nil)
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s: %s", c.name, body)
	return string(body)
}

// sentProfile is the profile the command put on its request.
func sentProfile(t *testing.T, c suggestProfileCase, ex dpkmstest.Exchange) string {
	t.Helper()
	if c.draft {
		p, _ := bodyFields(t, ex.Body)["profile"].(string)
		return p
	}
	v, err := url.ParseQuery(ex.Query)
	require.NoError(t, err)
	return v.Get("profile")
}

// The owner's global --profile reaches the suggest capability through
// ctxt suggest: the command sends it (query parameter or draft field),
// the answer changes (the profile's tags and vocabulary are rows, its
// namespaces narrow mentions), and it is the answer REST gives for the
// same call with profile=, for both forms and both kinds.
func TestSuggestCmd_OwnerProfileChangesTheAnswer(t *testing.T) {
	f := newProfileSuggestFixture(t)
	f.useRole(t, dpkmstest.RoleAdmin)
	for _, c := range suggestProfileCases {
		plain, ex := f.cli(t, c)
		assert.Empty(t, sentProfile(t, c, ex), "%s: no profile sent without the flag", c.name)
		focused, ex := f.cli(t, c, "--profile", "focus")
		assert.Equal(t, "focus", sentProfile(t, c, ex), "%s: the command sends --profile", c.name)

		assert.NotEqual(t, canonicalJSON(t, []byte(plain)), canonicalJSON(t, []byte(focused)), "%s: the profile changes the answer", c.name)
		assert.Equal(t, canonicalJSON(t, []byte(f.rest(t, dpkmstest.RoleAdmin, c, "focus"))), canonicalJSON(t, []byte(focused)),
			"%s: CLI with --profile equals REST with profile=", c.name)
		assert.Equal(t, canonicalJSON(t, []byte(f.rest(t, dpkmstest.RoleAdmin, c, ""))), canonicalJSON(t, []byte(plain)),
			"%s: CLI without --profile equals REST without profile", c.name)

		switch c.kind {
		case "tags":
			assert.Contains(t, focused, "secret-launch", c.name)
			assert.NotContains(t, plain, "secret-launch", c.name)
		case "mentions":
			assert.Contains(t, plain, "@person.ada", c.name)
			assert.NotContains(t, focused, "@person.ada", "%s: the profile's namespaces narrow mentions", c.name)
			assert.Contains(t, focused, "@org.acme", c.name)
		}
	}
	assert.Zero(t, f.model.calls.Load(), "no hosted model was asked")
}

// For a restricted principal the command still sends --profile, and the
// server ignores it: the answer is the one without a profile, exit 0,
// for the focus profile and for a name no profile has.
func TestSuggestCmd_RestrictedProfileIgnored(t *testing.T) {
	f := newProfileSuggestFixture(t)
	for _, role := range []string{dpkmstest.RoleReader, dpkmstest.RoleWriter} {
		f.useRole(t, role)
		for _, c := range suggestProfileCases {
			plain, _ := f.cli(t, c)
			for _, name := range []string{"focus", "no-such-profile"} {
				got, ex := f.cli(t, c, "--profile", name)
				assert.Equal(t, name, sentProfile(t, c, ex), "%s %s: the command sends --profile", role, c.name)
				assert.Equal(t, canonicalJSON(t, []byte(plain)), canonicalJSON(t, []byte(got)),
					"%s %s --profile %s: same answer as no profile", role, c.name, name)
				assert.NotContains(t, got, "secret-launch", "%s %s", role, c.name)
				assert.NotContains(t, got, "secret-codename", "%s %s", role, c.name)
			}
		}
	}
	assert.Zero(t, f.model.calls.Load(), "no hosted model was asked")
}
