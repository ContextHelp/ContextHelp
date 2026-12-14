package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/service/servicetest"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const relatedURL = "https://example.test/articles/orbital"

var relatedBase = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

// relatedFixture seeds objects for the related tests on a hybrid fixture.
type relatedFixture struct {
	*servicetest.HybridFixture
	t   *testing.T
	ctx context.Context
}

// newRelatedFixture builds the fixture; withModel also reports the
// fixture's loopback model as a local draft embedder, as dpkms serve
// judges it.
func newRelatedFixture(t *testing.T, withModel bool) *relatedFixture {
	t.Helper()
	f := &relatedFixture{
		HybridFixture: servicetest.NewHybridFixture(t, storageutil.NewTestDriver(t), withModel),
		t:             t,
		ctx:           sharing.WithViewer(context.Background(), sharing.Unrestricted),
	}
	if withModel {
		f.embedder(false)
	}
	return f
}

// embedder reports the fixture's model as the draft embedder, hosted
// or local.
func (f *relatedFixture) embedder(hosted bool) {
	service.WithSuggestEmbedder(func(context.Context) (bool, bool) { return true, hosted })(f.Svc)
}

// object stores an object created hoursAgo before relatedBase, with
// source (may be empty), the entities it mentions and, with a model, a
// vector.
func (f *relatedFixture) object(id, source string, hoursAgo int, mentions []string, vec []float32) {
	f.t.Helper()
	at := relatedBase.Add(-time.Duration(hoursAgo) * time.Hour)
	o := &storage.KnowledgeObject{
		ID: id, Type: "note", Status: storage.ObjectStatusActive, Source: source,
		RawContent: "content of " + id, ContentHash: "sha256:" + id,
		Metadata:  map[string]any{"title": "Title " + id},
		CreatedAt: at, UpdatedAt: at,
	}
	require.NoError(f.t, f.Drv.Objects().Create(f.ctx, o))
	for _, m := range mentions {
		require.NoError(f.t, f.Drv.Edges().Create(f.ctx, &storage.Edge{
			ID: "m-" + id + "-" + m, FromType: "object", FromID: id, ToType: "entity",
			ToID: "ctxt://entity/" + m, EdgeType: storage.EdgeTypeMentions, Weight: 1, CreatedAt: at,
		}))
	}
	if vec != nil && f.Embeds != nil {
		require.NoError(f.t, f.Drv.Embeddings().Put(f.ctx, id, []storage.ObjectVector{{ModelID: servicetest.ModelID, Vector: vec}}))
	}
}

func (f *relatedFixture) related(req service.RelatedRequest) *service.RelatedResult {
	f.t.Helper()
	res, err := f.Svc.RelatedToDraft(f.ctx, req, f.Sem)
	require.NoError(f.t, err)
	return res
}

type hit struct{ id, reason string }

func hits(res *service.RelatedResult) []hit {
	out := make([]hit, len(res.Hits))
	for i, h := range res.Hits {
		out[i] = hit{h.Object.ID, h.Reason}
	}
	return out
}

// Same source comes first, newest first; shared mentions follow; an
// object both legs find is listed once, as same source. Seen-before
// names the newest same-source capture and counts every one of them.
func TestRelatedToDraft_SameSourceThenSharedMentions(t *testing.T) {
	f := newRelatedFixture(t, false)
	f.object("src-old", relatedURL, 30, nil, nil)
	f.object("src-new", relatedURL, 2, []string{"person/ada"}, nil)
	f.object("men-a", "", 1, []string{"person/ada"}, nil)
	f.object("men-b", "", 5, []string{"org/acme"}, nil)
	f.object("other-url", "https://example.test/else", 1, nil, nil)
	f.object("unrelated", "", 1, []string{"person/bob"}, nil)

	res := f.related(service.RelatedRequest{
		URL: relatedURL, Title: "Orbital", Mentions: []string{"@person.ada", "ctxt://entity/org/acme"},
	})
	assert.Equal(t, []hit{
		{"src-new", service.RelatedSameSource},
		{"src-old", service.RelatedSameSource},
		{"men-a", service.RelatedSharedMention},
		{"men-b", service.RelatedSharedMention},
	}, hits(res))
	require.NotNil(t, res.SeenBefore)
	assert.Equal(t, "src-new", res.SeenBefore.ObjectID)
	assert.True(t, res.SeenBefore.CapturedAt.Equal(relatedBase.Add(-2*time.Hour)), res.SeenBefore.CapturedAt)
	assert.Equal(t, 2, res.SeenBefore.Count)
}

// Seen-before counts every same-source capture even when the row limit
// shows fewer; an unknown URL has no seen-before.
func TestRelatedToDraft_SeenBeforeCountsPastTheLimit(t *testing.T) {
	f := newRelatedFixture(t, false)
	for i, id := range []string{"s1", "s2", "s3", "s4", "s5", "s6", "s7"} {
		f.object(id, relatedURL, i+1, nil, nil)
	}
	res := f.related(service.RelatedRequest{URL: relatedURL})
	assert.Len(t, res.Hits, service.RelatedDefaultLimit)
	require.NotNil(t, res.SeenBefore)
	assert.Equal(t, "s1", res.SeenBefore.ObjectID)
	assert.Equal(t, 7, res.SeenBefore.Count)

	res = f.related(service.RelatedRequest{URL: relatedURL, Limit: 2})
	assert.Equal(t, []hit{{"s1", service.RelatedSameSource}, {"s2", service.RelatedSameSource}}, hits(res))

	res = f.related(service.RelatedRequest{URL: "https://example.test/never"})
	assert.Nil(t, res.SeenBefore)
	assert.Empty(t, res.Hits)
}

// Without an embedding model the similar leg is skipped silently: no
// similar rows, no error, the other legs still answer.
func TestRelatedToDraft_NoEmbeddingsNoSimilar(t *testing.T) {
	f := newRelatedFixture(t, false)
	f.object("src", relatedURL, 1, nil, nil)
	f.object("lookalike", "", 1, nil, nil)

	res := f.related(service.RelatedRequest{URL: relatedURL, Title: "Orbital", Content: "content of lookalike"})
	assert.Equal(t, []hit{{"src", service.RelatedSameSource}}, hits(res))
}

// With an embedding model the similar leg fills the rows left after
// the other two, closest first, skipping objects already listed.
func TestRelatedToDraft_SimilarAfterTheOtherLegs(t *testing.T) {
	f := newRelatedFixture(t, true)
	f.object("src", relatedURL, 1, nil, servicetest.QueryVector)
	f.object("men", "", 1, []string{"person/ada"}, servicetest.QueryVector)
	f.object("near", "", 1, nil, servicetest.NearVector)
	f.object("exact", "", 1, nil, servicetest.QueryVector)

	res := f.related(service.RelatedRequest{
		URL: relatedURL, Title: "Orbital", Content: "zephyr", Mentions: []string{"@person.ada"}, Limit: 3,
	})
	assert.Equal(t, []hit{
		{"src", service.RelatedSameSource},
		{"men", service.RelatedSharedMention},
		{"exact", service.RelatedSimilar},
	}, hits(res))
	assert.Equal(t, service.SuggestModelLocal, res.Embedding)
}

// The server redacts secret shapes from the draft before the embedder
// sees it, whatever the client did; the other legs still answer.
func TestRelatedToDraft_RedactsBeforeEmbedding(t *testing.T) {
	const (
		awsKey = "AKIAIOSFODNN7EXAMPLE"
		ghPAT  = "ghp_abcdefghijklmnopqrstuvwxyz0123456789" // gitleaks:allow
	)
	f := newRelatedFixture(t, true)
	f.object("src", relatedURL, 1, nil, servicetest.QueryVector)
	f.object("men", "", 1, []string{"person/ada"}, servicetest.QueryVector)
	f.object("exact", "", 1, nil, servicetest.QueryVector)

	res := f.related(service.RelatedRequest{
		URL: relatedURL, Title: "creds " + awsKey, Content: "zephyr token " + ghPAT,
		Mentions: []string{"@person.ada"},
	})
	assert.Equal(t, []hit{
		{"src", service.RelatedSameSource},
		{"men", service.RelatedSharedMention},
		{"exact", service.RelatedSimilar},
	}, hits(res))
	bodies := f.EmbedLog.Bodies()
	require.Len(t, bodies, 1)
	assert.NotContains(t, bodies[0], awsKey)
	assert.NotContains(t, bodies[0], ghPAT)
	assert.Contains(t, bodies[0], "AWS_ACCESS_KEY_REDACTED")
	assert.Contains(t, bodies[0], "zephyr")
}

// A draft with no title or content asks no embedding; the answer still
// names the server's embedder, so a client that stopped sending text
// keeps the kind it learned.
func TestRelatedToDraft_NoTextNoEmbedding(t *testing.T) {
	for name, hosted := range map[string]bool{"local": false, "hosted allowed": true} {
		t.Run(name, func(t *testing.T) {
			f := newRelatedFixture(t, true)
			f.embedder(hosted)
			f.Svc.Cfg.Providers.Suggest.AllowHosted = true
			f.object("exact", "", 1, nil, servicetest.QueryVector)
			res := f.related(service.RelatedRequest{URL: relatedURL})
			assert.Empty(t, res.Hits)
			assert.Zero(t, f.Embeds.Load())
			want := service.SuggestModelLocal
			if hosted {
				want = service.SuggestModelHosted
			}
			assert.Equal(t, want, res.Embedding)
		})
	}
}

// no_hosted_embedding with a hosted embedder the operator allows: no
// embed call, no similar rows, and the answer names the server's
// embedder, hosted. A local embedder still embeds the draft.
func TestRelatedToDraft_NoHostedEmbedding(t *testing.T) {
	for name, tc := range map[string]struct {
		hosted bool
		want   string
		embeds int32
		hits   []hit
	}{
		"hosted": {true, service.SuggestModelHosted, 0, []hit{{"src", service.RelatedSameSource}}},
		"local": {false, service.SuggestModelLocal, 1,
			[]hit{{"src", service.RelatedSameSource}, {"exact", service.RelatedSimilar}}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRelatedFixture(t, true)
			f.embedder(tc.hosted)
			f.Svc.Cfg.Providers.Suggest.AllowHosted = true
			f.object("src", relatedURL, 1, nil, servicetest.QueryVector)
			f.object("exact", "", 1, nil, servicetest.QueryVector)
			res := f.related(service.RelatedRequest{
				URL: relatedURL, Title: "Orbital", Content: "zephyr", NoHostedEmbedding: true,
			})
			assert.Equal(t, tc.hits, hits(res))
			assert.Equal(t, tc.embeds, f.Embeds.Load())
			assert.Equal(t, tc.want, res.Embedding)
		})
	}
}

// Draft content reaches a hosted embedder only with
// providers.suggest.allow_hosted: without it the similar leg is
// skipped, no embed call is made and the answer says none; the other
// legs still answer.
func TestRelatedToDraft_HostedEmbedderNeedsAllowHosted(t *testing.T) {
	f := newRelatedFixture(t, true)
	f.embedder(true)
	f.object("src", relatedURL, 1, nil, servicetest.QueryVector)
	f.object("exact", "", 1, nil, servicetest.QueryVector)
	req := service.RelatedRequest{URL: relatedURL, Title: "Orbital", Content: "zephyr"}

	res := f.related(req)
	assert.Equal(t, []hit{{"src", service.RelatedSameSource}}, hits(res))
	assert.Zero(t, f.Embeds.Load(), "hosted embedder called without allow_hosted")
	assert.Equal(t, service.SuggestModelNone, res.Embedding)

	f.Svc.Cfg.Providers.Suggest.AllowHosted = true
	res = f.related(req)
	assert.Equal(t, []hit{{"src", service.RelatedSameSource}, {"exact", service.RelatedSimilar}}, hits(res))
	assert.Equal(t, int32(1), f.Embeds.Load())
	assert.Equal(t, service.SuggestModelHosted, res.Embedding)
}

// A restricted caller's draft is never embedded, even by a local
// embedder or a hosted one allowed for the owner.
func TestRelatedToDraft_RestrictedCallerNotEmbedded(t *testing.T) {
	for name, hosted := range map[string]bool{"local": false, "hosted allowed": true} {
		t.Run(name, func(t *testing.T) {
			f := newRelatedFixture(t, true)
			f.embedder(hosted)
			f.Svc.Cfg.Providers.Suggest.AllowHosted = true
			f.object("exact", "", 1, nil, servicetest.QueryVector)

			ctx := sharing.WithViewer(context.Background(), sharing.Viewer{})
			res, err := f.Svc.RelatedToDraft(ctx, service.RelatedRequest{
				URL: relatedURL, Title: "Orbital", Content: "zephyr",
			}, f.Sem)
			require.NoError(t, err)
			assert.Zero(t, f.Embeds.Load(), "restricted caller's draft embedded")
			assert.Equal(t, service.SuggestModelNone, res.Embedding)
		})
	}
}

// With no embedder report (none configured) the draft is not embedded,
// even when the semantic leg has a model.
func TestRelatedToDraft_NoEmbedderReportNoEmbedding(t *testing.T) {
	f := newRelatedFixture(t, true)
	service.WithSuggestEmbedder(nil)(f.Svc)
	f.object("exact", "", 1, nil, servicetest.QueryVector)
	res := f.related(service.RelatedRequest{URL: relatedURL, Title: "Orbital", Content: "zephyr"})
	assert.Empty(t, res.Hits)
	assert.Zero(t, f.Embeds.Load())
	assert.Equal(t, service.SuggestModelNone, res.Embedding)
}

// A profile is a lens, as on search: it narrows nothing.
func TestRelatedToDraft_ProfileIsALens(t *testing.T) {
	f := newRelatedFixture(t, false)
	f.object("src", relatedURL, 1, nil, nil)
	require.NoError(t, f.Drv.Objects().Create(f.ctx, &storage.KnowledgeObject{
		ID: "src-alpha", Type: "note", Status: storage.ObjectStatusActive, Source: relatedURL,
		ProfileID: "alpha", ContentHash: "sha256:src-alpha", CreatedAt: relatedBase, UpdatedAt: relatedBase,
	}))
	res := f.related(service.RelatedRequest{URL: relatedURL, Profile: "beta"})
	assert.ElementsMatch(t, []hit{{"src-alpha", service.RelatedSameSource}, {"src", service.RelatedSameSource}}, hits(res))
}

// A namespaced profile name is a lens like a plain one; a name that
// breaks the profile name rule is refused, stating the rule.
func TestRelatedToDraft_ProfileName(t *testing.T) {
	f := newRelatedFixture(t, false)
	f.object("src", relatedURL, 1, nil, nil)
	res := f.related(service.RelatedRequest{URL: relatedURL, Profile: "acme:writer"})
	assert.Equal(t, []hit{{"src", service.RelatedSameSource}}, hits(res))
	for _, name := range []string{":writer", "acme:", "acme::writer", "a:b:c", "acme/writer", "Acme:writer"} {
		_, err := f.Svc.RelatedToDraft(f.ctx, service.RelatedRequest{URL: relatedURL, Profile: name}, f.Sem)
		if assert.ErrorIs(t, err, service.ErrInvalidRelated, "%q", name) {
			assert.Contains(t, err.Error(), config.ProfileNameRule, "%q", name)
		}
	}
}

// A missing URL and a limit out of range are refused as invalid.
func TestRelatedToDraft_Invalid(t *testing.T) {
	f := newRelatedFixture(t, false)
	for name, req := range map[string]service.RelatedRequest{
		"no url":        {Title: "x"},
		"blank url":     {URL: "  "},
		"negative":      {URL: relatedURL, Limit: -1},
		"over max":      {URL: relatedURL, Limit: service.RelatedMaxLimit + 1},
		"many mentions": {URL: relatedURL, Mentions: make([]string, service.RelatedMaxMentions+1)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := f.Svc.RelatedToDraft(f.ctx, req, f.Sem)
			assert.True(t, errors.Is(err, service.ErrInvalidRelated), "%v", err)
		})
	}
}

// Asking for related objects records no search history: the draft is
// read and dropped.
func TestRelatedToDraft_RecordsNoHistory(t *testing.T) {
	f := newRelatedFixture(t, false)
	f.object("src", relatedURL, 1, nil, nil)
	f.related(service.RelatedRequest{URL: relatedURL, Title: "Orbital", Content: "secret draft", Profile: "work"})
	got, err := f.Svc.ListSearchHistory(f.ctx, storage.SearchHistoryFilter{Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, got)
}
