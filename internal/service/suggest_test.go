package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// suggestLLM answers every prompt with reply, or blocks until ctx ends
// when hang is set.
type suggestLLM struct {
	reply string
	hang  bool
	calls int
}

func (l *suggestLLM) Generate(ctx context.Context, _ string) (string, error) {
	l.calls++
	if l.hang {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return l.reply, nil
}

func (l *suggestLLM) Name() string { return "suggest-test" }

// seedSuggest stores tagged objects and entities, with mention edges, so
// tags "go" (3 objects), "concurrency" (1), "machine-learning" (1) and
// "rust" (2) exist, and entities person/rob-pike (2 mentions) and
// org/acme exist.
func seedSuggest(t *testing.T, svc *Service) {
	t.Helper()
	ctx := ownerCtx()
	now := time.Now().UTC()
	obj := func(id string, tags ...string) {
		ts := make([]storage.Tag, len(tags))
		for i, l := range tags {
			ts[i] = storage.Tag{Label: l, Source: "user"}
		}
		require.NoError(t, svc.store.Objects().Create(ctx, &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "seed " + id, ContentHash: "sha256:" + id,
			Tags: ts, CreatedAt: now, UpdatedAt: now,
		}))
	}
	obj("o1", "go", "concurrency")
	obj("o2", "go", "rust")
	obj("o3", "go", "machine-learning")
	obj("o4", "rust")

	for _, e := range []*storage.Entity{
		{Slug: "person/rob-pike", Title: "Rob Pike", Namespace: "person", Aliases: []string{"commander"}},
		{Slug: "org/acme", Title: "Acme Corporation", Namespace: "org"},
	} {
		e.CreatedAt, e.UpdatedAt = now, now
		require.NoError(t, svc.store.Entities().Upsert(ctx, e))
	}
	u, ok := mentions.Parse("@person.rob-pike")
	require.True(t, ok)
	for _, from := range []string{"o1", "o2"} {
		require.NoError(t, svc.store.Edges().Create(ctx, &storage.Edge{
			ID: "e-" + from, FromType: storage.EdgeEndpointObject, FromID: from,
			ToType: storage.EdgeEndpointEntity, ToID: storage.MentionTarget(u), EdgeType: "mentions", CreatedAt: now,
		}))
	}
}

// suggestRows is Suggest's rows.
func suggestRows(ctx context.Context, svc *Service, req SuggestRequest) ([]Suggestion, error) {
	res, err := svc.Suggest(ctx, req)
	return res.Rows, err
}

func values(rows []Suggestion) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Value
	}
	return out
}

func find(rows []Suggestion, value string) (Suggestion, bool) {
	for _, r := range rows {
		if r.Value == value {
			return r, true
		}
	}
	return Suggestion{}, false
}

const suggestArticle = "Goroutines make concurrency in Go cheap. This post compares Go " +
	"and Rust for Machine Learning workloads, and what Rob Pike said about it."

func TestSuggestTagsFromContentRanksExistingTags(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{
		Kind: SuggestKindTag, Content: suggestArticle, Title: "Go vs Rust", URL: "https://example.com/go-concurrency",
	})
	require.NoError(t, err)

	require.NotEmpty(t, rows)
	assert.ElementsMatch(t, []string{"go", "concurrency", "rust", "machine-learning"}, values(rows),
		"every existing tag the text names, joiners and case ignored; nothing new without a model")
	assert.Equal(t, "go", rows[0].Value, "most evidence and most used first")
	for _, r := range rows {
		assert.True(t, r.Existing, r.Value)
		assert.Equal(t, SuggestKindTag, r.Kind)
		assert.Greater(t, r.Score, 0.0)
		assert.LessOrEqual(t, r.Score, 1.0)
	}
	goRow, _ := find(rows, "go")
	assert.Equal(t, 3, goRow.Count)
	ml, _ := find(rows, "machine-learning")
	assert.Equal(t, 1, ml.Count)
}

func TestSuggestTagsWithoutModelIsMatchOnly(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	stub := providers.NewStubLLMProvider()
	WithSuggestModel(stub, false)(svc)

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Content: "Nothing here names a stored tag at all."})
	require.NoError(t, err)
	assert.Empty(t, rows, "no provider, no match: empty, not an error")
}

func TestSuggestTagsModelValueUnknownIsNew(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	llm := &suggestLLM{reply: "Go, goroutine leaks, scheduling"}
	WithSuggestModel(llm, false)(svc)

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle})
	require.NoError(t, err)
	require.Equal(t, 1, llm.calls)

	leaks, ok := find(rows, "goroutine leaks")
	require.True(t, ok, "model value kept: %v", values(rows))
	assert.False(t, leaks.Existing)
	assert.Equal(t, 0, leaks.Count)
	_, dup := find(rows, "Go")
	assert.False(t, dup, "a model value equal to an existing tag is that tag, not a new one")

	seenNew := false
	for _, r := range rows {
		if !r.Existing {
			seenNew = true
			continue
		}
		assert.False(t, seenNew, "existing row %q after a new one: %v", r.Value, values(rows))
	}
}

func TestSuggestModelTimeoutFallsBackToMatches(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	WithSuggestModel(&suggestLLM{hang: true}, false)(svc)
	WithSuggestModelTimeout(20 * time.Millisecond)(svc)

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle})
	require.NoError(t, err)
	assert.Contains(t, values(rows), "go")
	for _, r := range rows {
		assert.True(t, r.Existing)
	}
}

func TestSuggestTagsQueryIsPrefixOverExistingTags(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	llm := &suggestLLM{reply: "never asked"}
	WithSuggestModel(llm, false)(svc)

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Query: "RU"})
	require.NoError(t, err)
	assert.Equal(t, []string{"rust"}, values(rows))
	assert.Equal(t, 2, rows[0].Count)
	assert.Zero(t, llm.calls, "query-only lookups never ask the model")
}

func TestSuggestTagsProfileVocabularyRanksHigher(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	svc.Cfg.Profile.Profiles = map[string]config.FocusProfile{
		"ml": {Tags: []string{"machine-learning"}, Schema: config.ProfileSchema{TopicVocabulary: []string{"workloads"}}},
	}
	req := SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle}

	plain, err := suggestRows(ownerCtx(), svc, req)
	require.NoError(t, err)
	req.Profile = "ml"
	withProfile, err := suggestRows(ownerCtx(), svc, req)
	require.NoError(t, err)

	before, _ := find(plain, "machine-learning")
	after, _ := find(withProfile, "machine-learning")
	assert.Greater(t, after.Score, before.Score)
	w, ok := find(withProfile, "workloads")
	require.True(t, ok, "profile vocabulary is vocabulary: %v", values(withProfile))
	assert.True(t, w.Existing)
	assert.Equal(t, 0, w.Count)

	req.Profile = "nope"
	_, err = suggestRows(ownerCtx(), svc, req)
	assert.ErrorIs(t, err, ErrInvalidSuggest)
}

// A namespaced profile name selects its profile's vocabulary like a
// plain one; a name that breaks the profile name rule is refused,
// stating the rule, for any caller.
func TestSuggestProfileName(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	svc.Cfg.Profile.Profiles = map[string]config.FocusProfile{
		"acme:ml": {Schema: config.ProfileSchema{TopicVocabulary: []string{"workloads"}}},
	}
	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle, Profile: "acme:ml"})
	require.NoError(t, err)
	_, ok := find(rows, "workloads")
	assert.True(t, ok, "namespaced profile vocabulary: %v", values(rows))

	for _, ctx := range []context.Context{ownerCtx(), entityShareCtx(t)} {
		for _, name := range []string{":ml", "acme:", "acme::ml", "a:b:c", "acme/ml", "Acme:ml"} {
			_, err := suggestRows(ctx, svc, SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle, Profile: name})
			if assert.ErrorIs(t, err, ErrInvalidSuggest, "%q", name) {
				assert.Contains(t, err.Error(), config.ProfileNameRule, "%q", name)
			}
		}
	}
}

func TestSuggestMentionsFromContent(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{
		Kind: SuggestKindMention, Content: suggestArticle + " Also see @org.acme.",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"@org.acme", "@person.rob-pike"}, values(rows),
		"a literal mention is the strongest evidence")
	assert.Equal(t, 2, rows[1].Count)
	for _, r := range rows {
		assert.Equal(t, SuggestKindMention, r.Kind)
		assert.True(t, r.Existing)
	}
}

func TestSuggestMentionsHonourVisibilityAndProfileNamespaces(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	content := suggestArticle + " Acme Corporation too."

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{
		Kind: SuggestKindMention, Content: content,
		Visible: func(ns string) bool { return ns == "org" },
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"@org.acme"}, values(rows))

	svc.Cfg.Profile.Profiles = map[string]config.FocusProfile{"people": {MentionNamespaces: []string{"person"}}}
	rows, err = suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindMention, Content: content, Profile: "people"})
	require.NoError(t, err)
	assert.Equal(t, []string{"@person.rob-pike"}, values(rows))
}

func TestSuggestMentionsModelUnknownIsNew(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	WithSuggestModel(&suggestLLM{reply: "@person.rob-pike, @project.gopher-net"}, false)(svc)

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindMention, Content: suggestArticle})
	require.NoError(t, err)
	assert.Equal(t, []string{"@person.rob-pike", "@project.gopher-net"}, values(rows))
	assert.True(t, rows[0].Existing)
	assert.False(t, rows[1].Existing)
}

func TestSuggestMentionsQuery(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)

	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindMention, Query: "rob"})
	require.NoError(t, err)
	assert.Equal(t, []string{"@person.rob-pike"}, values(rows))

	rows, err = suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindMention, Query: "@person.rob"})
	require.NoError(t, err)
	assert.Equal(t, []string{"@person.rob-pike"}, values(rows), "mention form matches the slug")
}

func TestSuggestFeedbackShiftsRanking(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	req := SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle}

	before, err := suggestRows(ownerCtx(), svc, req)
	require.NoError(t, err)
	for range 3 {
		require.NoError(t, svc.RecordSuggestionsFeedback(ownerCtx(), []SuggestionFeedback{
			{Kind: SuggestKindTag, Value: "Machine_Learning", Accepted: true},
			{Kind: SuggestKindTag, Value: "go", Accepted: false},
		}))
	}
	after, err := suggestRows(ownerCtx(), svc, req)
	require.NoError(t, err)

	b, _ := find(before, "machine-learning")
	a, _ := find(after, "machine-learning")
	assert.Greater(t, a.Score, b.Score, "accepted (compared as tags are) ranks higher")
	bg, _ := find(before, "go")
	ag, _ := find(after, "go")
	assert.Less(t, ag.Score, bg.Score, "dismissed ranks lower")

	fp := svc.store.(storage.SuggestFeedbackProvider).SuggestFeedback()
	got, err := fp.Tallies(context.Background(), "", SuggestKindTag, []string{"machine learning", "go"})
	require.NoError(t, err)
	assert.Equal(t, storage.SuggestTally{Accepted: 3}, got["machine learning"])
	assert.Equal(t, storage.SuggestTally{Dismissed: 3}, got["go"])
}

func TestSuggestFeedbackValidates(t *testing.T) {
	svc := newTestService(t)
	for name, c := range map[string]struct{ kind, value string }{
		"unknown kind":    {"topic", "go"},
		"empty tag":       {SuggestKindTag, "  "},
		"bad mention":     {SuggestKindMention, "rob pike"},
		"tag with comma":  {SuggestKindTag, "a,b"},
		"empty mention":   {SuggestKindMention, ""},
		"mention no dots": {SuggestKindMention, "@rob"},
	} {
		t.Run(name, func(t *testing.T) {
			fb := []SuggestionFeedback{
				{Kind: SuggestKindTag, Value: "valid", Accepted: true},
				{Kind: c.kind, Value: c.value, Accepted: true},
			}
			assert.ErrorIs(t, CheckSuggestionsFeedback(ownerCtx(), fb), ErrInvalidSuggest)
			assert.ErrorIs(t, svc.RecordSuggestionsFeedback(ownerCtx(), fb), ErrInvalidSuggest)
			got, err := svc.store.(storage.SuggestFeedbackProvider).SuggestFeedback().
				Tallies(context.Background(), "", SuggestKindTag, []string{"valid"})
			require.NoError(t, err)
			assert.Empty(t, got, "one bad item records none")
		})
	}
	tooMany := make([]SuggestionFeedback, SuggestFeedbackMax+1)
	for i := range tooMany {
		tooMany[i] = SuggestionFeedback{Kind: SuggestKindTag, Value: "go", Accepted: true}
	}
	assert.ErrorIs(t, CheckSuggestionsFeedback(ownerCtx(), tooMany), ErrInvalidSuggest)
	require.NoError(t, svc.RecordSuggestionsFeedback(ownerCtx(), []SuggestionFeedback{
		{Kind: SuggestKindMention, Value: "person.rob-pike", Accepted: true},
	}), "the @ is optional")
	require.NoError(t, svc.RecordSuggestionsFeedback(context.Background(), nil), "nothing to record needs no viewer")
}

// Capture feedback is the owner's: the check refuses any from another
// caller, and accepts an empty list from anyone.
func TestCheckSuggestionsFeedbackIsOwnerOnly(t *testing.T) {
	fb := []SuggestionFeedback{{Kind: SuggestKindTag, Value: "go", Accepted: true}}
	require.NoError(t, CheckSuggestionsFeedback(ownerCtx(), fb))
	for name, ctx := range map[string]context.Context{
		"restricted":  restrictedCtx(),
		"zero viewer": sharing.WithViewer(context.Background(), sharing.Viewer{}),
	} {
		err := CheckSuggestionsFeedback(ctx, fb)
		assert.True(t, errors.Is(err, storage.ErrRestrictedViewer), "%s: %v", name, err)
		assert.False(t, errors.Is(err, ErrInvalidSuggest), "%s: refused as invalid: %v", name, err)
		assert.NoError(t, CheckSuggestionsFeedback(ctx, nil), "%s: empty feedback", name)
	}
	assert.True(t, errors.Is(CheckSuggestionsFeedback(context.Background(), fb), storage.ErrNoViewer))
}

func TestSuggestFeedbackRefusesCallerWithoutPrincipal(t *testing.T) {
	svc := newTestService(t)
	fb := []SuggestionFeedback{{Kind: SuggestKindTag, Value: "go", Accepted: true}}
	err := svc.RecordSuggestionsFeedback(sharing.WithViewer(context.Background(), sharing.Viewer{}), fb)
	assert.True(t, errors.Is(err, storage.ErrRestrictedViewer), "zero viewer must not write as the owner: %v", err)
	err = svc.RecordSuggestionsFeedback(context.Background(), fb)
	assert.True(t, errors.Is(err, storage.ErrNoViewer), "no viewer: %v", err)
}

func TestSuggestDoesNotPersistContent(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	WithSuggestModel(&suggestLLM{reply: "Go, zebrafish"}, false)(svc)
	ctx := ownerCtx()
	const marker = "qxzvmarker"

	_, beforeObjs, err := svc.store.Objects().List(ctx, storage.ObjectFilter{Status: storage.ObjectStatusAll})
	require.NoError(t, err)
	_, beforeJobs, err := svc.ListJobs(ctx, storage.JobFilter{})
	require.NoError(t, err)

	for _, kind := range []string{SuggestKindTag, SuggestKindMention} {
		_, err := suggestRows(ctx, svc, SuggestRequest{Kind: kind, Content: suggestArticle + " " + marker, Title: marker})
		require.NoError(t, err)
	}

	objs, afterObjs, err := svc.store.Objects().List(ctx, storage.ObjectFilter{Status: storage.ObjectStatusAll})
	require.NoError(t, err)
	_, afterJobs, err := svc.ListJobs(ctx, storage.JobFilter{})
	require.NoError(t, err)
	assert.Equal(t, beforeObjs, afterObjs, "no object created")
	assert.Equal(t, beforeJobs, afterJobs, "no job queued")
	for _, o := range objs {
		assert.NotContains(t, o.RawContent, marker)
	}
	ents, err := svc.store.Entities().List(ctx, storage.EntityFilter{})
	require.NoError(t, err)
	for _, e := range ents {
		assert.False(t, strings.Contains(e.Slug, "zebrafish") || strings.Contains(e.Title, marker))
	}
}

func TestSuggestValidates(t *testing.T) {
	svc := newTestService(t)
	for name, req := range map[string]SuggestRequest{
		"unknown kind":     {Kind: "topic", Query: "go"},
		"nothing to match": {Kind: SuggestKindTag},
		"limit too high":   {Kind: SuggestKindTag, Query: "go", Limit: SuggestMaxLimit + 1},
		"negative limit":   {Kind: SuggestKindTag, Query: "go", Limit: -1},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := suggestRows(ownerCtx(), svc, req)
			assert.ErrorIs(t, err, ErrInvalidSuggest)
		})
	}
}

func TestSuggestLimit(t *testing.T) {
	svc := newTestService(t)
	seedSuggest(t, svc)
	rows, err := suggestRows(ownerCtx(), svc, SuggestRequest{Kind: SuggestKindTag, Content: suggestArticle, Limit: 2})
	require.NoError(t, err)
	assert.Len(t, rows, 2)
}
