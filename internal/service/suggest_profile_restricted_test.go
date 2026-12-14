package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// entityShareCtx is a restricted viewer who sees notes and the entities
// they mention.
func entityShareCtx(t *testing.T) context.Context {
	t.Helper()
	p := sharing.Policy{
		Name: "p", Data: "type==note", Fields: map[string][]string{"*": {"content"}},
		Capabilities: sharing.Capabilities{Entities: true},
	}
	v, err := sharing.Compile(sharing.Input{PrincipalID: "prn", Grants: []sharing.Grant{{ID: "g", Audience: "p", Policy: p}}})
	require.NoError(t, err)
	return sharing.WithViewer(context.Background(), v)
}

// A focus profile is the owner's configuration. For a restricted
// caller the named profile is ignored, as if none were named: none of
// its tags or topic vocabulary reaches the rows, its mention
// namespaces narrow nothing, and a name that matches no profile is not
// an error (no existence oracle).
func TestSuggestIgnoresProfileForRestrictedCaller(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	svc.Cfg.Profile.Profiles = map[string]config.FocusProfile{
		"private": {
			Tags:              []string{"secret-launch", "rust"},
			Schema:            config.ProfileSchema{TopicVocabulary: []string{"secret-codename", "workloads"}},
			MentionNamespaces: []string{"org"},
		},
	}
	draft := suggestArticle + " Acme Corporation too. secret-launch secret-codename."
	all := func(string) bool { return true }

	t.Run("tag query", func(t *testing.T) {
		for _, name := range []string{"private", "nope"} {
			rows, err := suggestRows(restrictedCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Query: "secret", Profile: name})
			require.NoError(t, err, "profile %q", name)
			assert.Empty(t, rows, "profile %q: no profile term for a restricted caller", name)
		}
	})

	t.Run("tag draft", func(t *testing.T) {
		plain, err := suggestRows(restrictedCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Content: draft})
		require.NoError(t, err)
		for _, name := range []string{"private", "nope"} {
			rows, err := suggestRows(restrictedCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Content: draft, Profile: name})
			require.NoError(t, err, "profile %q", name)
			assert.Equal(t, plain, rows, "profile %q changes nothing for a restricted caller", name)
			for _, term := range []string{"secret-launch", "secret-codename", "workloads"} {
				_, ok := find(rows, term)
				assert.False(t, ok, "profile %q: term %q leaked", name, term)
			}
		}
	})

	t.Run("tag draft through the wire", func(t *testing.T) {
		res, err := svc.SuggestDraft(restrictedCtx(), SuggestKindTag, SuggestDraftWire{Content: draft, Profile: "private"}, nil)
		require.NoError(t, err)
		_, ok := find(res.Rows, "secret-launch")
		assert.False(t, ok, "profile tag leaked: %v", values(res.Rows))
		_, err = svc.SuggestDraft(restrictedCtx(), SuggestKindTag, SuggestDraftWire{Content: draft, Profile: "nope"}, nil)
		require.NoError(t, err)
	})

	t.Run("mention draft", func(t *testing.T) {
		ctx := entityShareCtx(t)
		plain, err := suggestRows(ctx, svc, SuggestRequest{Kind: SuggestKindMention, Content: draft, Visible: all})
		require.NoError(t, err)
		require.Contains(t, values(plain), "@person.rob-pike", "the viewer sees a mentioned entity without a profile")
		for _, name := range []string{"private", "nope"} {
			rows, err := suggestRows(ctx, svc, SuggestRequest{Kind: SuggestKindMention, Content: draft, Visible: all, Profile: name})
			require.NoError(t, err, "profile %q", name)
			assert.Equal(t, plain, rows, "profile %q: its namespaces narrow nothing", name)
		}
	})

	t.Run("mention query", func(t *testing.T) {
		ctx := entityShareCtx(t)
		plain, err := suggestRows(ctx, svc, SuggestRequest{Kind: SuggestKindMention, Query: "rob", Visible: all})
		require.NoError(t, err)
		require.Equal(t, []string{"@person.rob-pike"}, values(plain))
		for _, name := range []string{"private", "nope"} {
			rows, err := suggestRows(ctx, svc, SuggestRequest{Kind: SuggestKindMention, Query: "rob", Visible: all, Profile: name})
			require.NoError(t, err, "profile %q", name)
			assert.Equal(t, plain, rows, "profile %q: its namespaces narrow nothing", name)
		}
	})

	t.Run("owner still gets the profile", func(t *testing.T) {
		rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Query: "secret", Profile: "private"})
		require.NoError(t, err)
		assert.Contains(t, values(rows), "secret-launch")
		_, err = suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Query: "secret", Profile: "nope"})
		assert.ErrorIs(t, err, ErrInvalidSuggest, "the owner is told a profile does not exist")
	})
}

// A context with no viewer attached (an in-process caller that never
// said who it is) is not the owner. checkSuggest drops the profile
// name before any lookup, so neither the profile's terms nor the
// unknown-profile error are reachable; Suggest then refuses the call
// itself, as every read through Store(ctx) does without a viewer, with
// the same error whichever name is given. Every serving path attaches
// a viewer (the owner's is Unrestricted), so the owner's profile is
// never dropped there.
func TestSuggestIgnoresProfileWithoutViewer(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	svc.Cfg.Profile.Profiles = map[string]config.FocusProfile{
		"private": {
			Tags:              []string{"secret-launch"},
			Schema:            config.ProfileSchema{TopicVocabulary: []string{"secret-codename"}},
			MentionNamespaces: []string{"org"},
		},
	}
	bare := context.Background()
	all := func(string) bool { return true }
	reqs := map[string]SuggestRequest{
		"tag query":     {Kind: SuggestKindTag, Query: "secret"},
		"tag draft":     {Kind: SuggestKindTag, Content: suggestArticle + " secret-launch secret-codename."},
		"mention query": {Kind: SuggestKindMention, Query: "rob", Visible: all},
		"mention draft": {Kind: SuggestKindMention, Content: suggestArticle, Visible: all},
	}
	for label, req := range reqs {
		_, plainErr := svc.Suggest(bare, req)
		require.ErrorIs(t, plainErr, storage.ErrRestrictedViewer, "%s: no viewer is refused", label)
		for _, name := range []string{"private", "nope"} {
			r := req
			r.Profile = name
			prof, err := svc.checkSuggest(bare, &r)
			require.NoError(t, err, "%s %q: no unknown-profile error", label, name)
			assert.Empty(t, r.Profile, "%s %q: the name is dropped", label, name)
			assert.Zero(t, prof, "%s %q: no profile terms", label, name)

			r = req
			r.Profile = name
			res, err := svc.Suggest(bare, r)
			assert.Empty(t, res.Rows, "%s %q", label, name)
			require.ErrorIs(t, err, storage.ErrRestrictedViewer, "%s %q", label, name)
			assert.NotErrorIs(t, err, ErrInvalidSuggest, "%s %q: not the unknown-profile answer", label, name)
			assert.Equal(t, plainErr.Error(), err.Error(), "%s %q: the same refusal as no profile", label, name)
		}
	}
	for _, name := range []string{"private", "nope"} {
		_, err := svc.SuggestDraft(bare, SuggestKindTag, SuggestDraftWire{Content: suggestArticle, Profile: name}, nil)
		require.ErrorIs(t, err, storage.ErrRestrictedViewer, "wire %q", name)
		assert.NotErrorIs(t, err, ErrInvalidSuggest, "wire %q", name)
	}
}
