package topics

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestPolicyOfTopic(t *testing.T) {
	p := Policy(config.TopicConfig{Slug: "llm-notes"})
	assert.Equal(t, "topic-llm-notes", p.Name)
	assert.Equal(t, `tag==llm-notes`, p.Data)
	assert.Equal(t, []string{sharing.FieldAll}, p.Fields[sharing.FieldAll])
	assert.Equal(t, []string{sharing.SearchFTS, sharing.SearchVector}, p.Capabilities.Search)
	require.NoError(t, p.Validate())

	p = Policy(config.TopicConfig{Slug: "x", Fields: map[string][]string{"*": {"title", "content"}}, Search: []string{"fts"}, MCP: true})
	assert.Equal(t, []string{"title", "content"}, p.Fields["*"])
	assert.True(t, p.Capabilities.MCP)
	require.NoError(t, p.Validate())
}

func TestPolicyExcludesProfilesSourcesTagsClasses(t *testing.T) {
	p := Policy(config.TopicConfig{Slug: "a", Exclude: config.TopicExclude{
		Profiles: []string{"client"}, Sources: []string{"watch:generic:x.md"}, Tags: []string{"school:gulli"}, Classes: []string{"personal"},
	}})
	assert.Equal(t, `tag==a;profile!="client";source!="watch:generic:x.md";tag!="school:gulli"`, p.Data)
	assert.Equal(t, []string{"personal"}, p.ExcludeClasses)
	require.NoError(t, p.Validate())
	_, err := p.DataNode()
	require.NoError(t, err)
}

func TestPolicyRequiresTags(t *testing.T) {
	p := Policy(config.TopicConfig{Slug: "a", RequireTags: []string{"shareable", "reviewed"}, Exclude: config.TopicExclude{Profiles: []string{"p"}}})
	assert.Equal(t, `tag==a;tag=="shareable";tag=="reviewed";profile!="p"`, p.Data)
	require.NoError(t, p.Validate())
}

func reconcile(t *testing.T, st storage.SharingStore, items ...config.TopicConfig) {
	t.Helper()
	require.NoError(t, Reconcile(context.Background(), st, items))
}

func TestReconcileCreatesAudiencePolicyGrantOnce(t *testing.T) {
	d := storageutil.NewTestDriver(t)
	st := d.Sharing()
	ctx := context.Background()
	reconcile(t, st, config.TopicConfig{Slug: "a"}, config.TopicConfig{Slug: "b"})
	reconcile(t, st, config.TopicConfig{Slug: "a"}, config.TopicConfig{Slug: "b"}) // idempotent

	auds, err := st.Audiences().List(ctx)
	require.NoError(t, err)
	assert.Len(t, auds, 2)
	for _, a := range auds {
		grants, err := st.Grants().List(ctx, storage.GrantFilter{AudienceID: a.ID})
		require.NoError(t, err)
		assert.Len(t, grants, 1, a.Name)
	}
	id, err := AudienceID(ctx, st, "a")
	require.NoError(t, err)
	assert.NotEmpty(t, id)
	_, err = AudienceID(ctx, st, "nope")
	assert.ErrorIs(t, err, storage.ErrNotFound)
}

func TestReconcileUpdatesPolicyAndRevokesRemovedTopics(t *testing.T) {
	d := storageutil.NewTestDriver(t)
	st := d.Sharing()
	ctx := context.Background()
	reconcile(t, st, config.TopicConfig{Slug: "a"}, config.TopicConfig{Slug: "b"})
	reconcile(t, st, config.TopicConfig{Slug: "a", Fields: map[string][]string{"*": {"title"}}})

	row, err := st.Policies().GetByName(ctx, "topic-a")
	require.NoError(t, err)
	assert.Equal(t, 2, row.Version)
	pol, err := sharing.PolicyFromSpec(row)
	require.NoError(t, err)
	assert.Equal(t, []string{"title"}, pol.Fields["*"])

	// b is gone from config: its grant is revoked, audience kept.
	bid, err := AudienceID(ctx, st, "b")
	require.NoError(t, err)
	active, err := st.Grants().List(ctx, storage.GrantFilter{AudienceID: bid})
	require.NoError(t, err)
	assert.Empty(t, active)

	// A third pass changes nothing: no version bump.
	reconcile(t, st, config.TopicConfig{Slug: "a", Fields: map[string][]string{"*": {"title"}}})
	row, err = st.Policies().GetByName(ctx, "topic-a")
	require.NoError(t, err)
	assert.Equal(t, 2, row.Version)

	// b returns: a fresh grant.
	reconcile(t, st, config.TopicConfig{Slug: "a", Fields: map[string][]string{"*": {"title"}}}, config.TopicConfig{Slug: "b"})
	active, err = st.Grants().List(ctx, storage.GrantFilter{AudienceID: bid})
	require.NoError(t, err)
	assert.Len(t, active, 1)
}

func TestReconcileLeavesOwnerAudiencesAlone(t *testing.T) {
	d := storageutil.NewTestDriver(t)
	st := d.Sharing()
	ctx := context.Background()
	require.NoError(t, st.Audiences().Create(ctx, &storage.Audience{Name: "colleagues"}))
	reconcile(t, st)
	_, err := st.Audiences().GetByName(ctx, "colleagues")
	require.NoError(t, err)
}
