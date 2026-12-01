package service

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel/taglabeltest"
)

func tagLabelsOf(tags []storage.Tag) []string {
	var out []string
	for _, t := range tags {
		out = append(out, t.Label)
	}
	return out
}

// The REST hints array: one element holding several tags resolves by the
// shared rule, on the raw path as on the pipeline path's job.
func TestAnalyzeHintsElementFollowsSharedRule(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			svc := newTestService(t)
			ctx := ownerCtx()
			id, err := svc.Analyze(ctx, AnalyzeRequest{
				Content: "raw " + tc.Name, Type: "text", Raw: true, Hints: []string{tc.In},
			})
			require.NoError(t, err)
			obj, err := svc.store.Objects().Get(ctx, id)
			require.NoError(t, err)
			if got := tagLabelsOf(obj.Tags); !slices.Equal(got, tc.Want) {
				t.Errorf("hints [%q] stored %q, want %q", tc.In, got, tc.Want)
			}
			for _, tag := range obj.Tags {
				assert.Equal(t, "user", tag.Source)
			}
		})
	}
}

// Re-submitting a source with a hint that differs from a stored tag only
// by case adds nothing: the stored spelling stays.
func TestResubmitHintMatchesStoredTagIgnoringCase(t *testing.T) {
	svc := newTestService(t)
	ctx := ownerCtx()
	submit := func(hints ...string) string {
		id, err := svc.Analyze(ctx, AnalyzeRequest{
			Content: "raw body", Type: "text", Raw: true, SourceKey: "k:case", Hints: hints,
		})
		require.NoError(t, err)
		return id
	}
	id := submit("Design", "Écriture")
	require.Equal(t, id, submit("design #DESIGN écriture"))
	obj, err := svc.store.Objects().Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, []string{"Design", "Écriture"}, tagLabelsOf(obj.Tags))
}

// edit --tags: the patch's tags resolve by the shared rule.
func TestPatchTagsFollowSharedRule(t *testing.T) {
	for _, tc := range taglabeltest.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			svc := newTestService(t)
			seedTaggedObject(t, svc, "obj-rule", []storage.Tag{{Label: "old", Source: "auto"}})
			in := []string{tc.In}
			got, err := svc.PatchObject(ownerCtx(), "obj-rule", ObjectPatch{Tags: &in})
			if tc.Want == nil {
				// Not empty, yet no tag: refused, never "clear every tag".
				require.ErrorIs(t, err, ErrInvalidPatch)
				return
			}
			require.NoError(t, err)
			if labels := tagLabelsOf(got.Tags); !slices.Equal(labels, tc.Want) {
				t.Errorf("tags [%q] stored %q, want %q", tc.In, labels, tc.Want)
			}
		})
	}
}

// A patched label that matches a stored one except for case keeps the
// stored tag, spelling and provenance alike.
func TestPatchTagsKeepStoredSpellingIgnoringCase(t *testing.T) {
	svc := newTestService(t)
	seedTaggedObject(t, svc, "obj-case", []storage.Tag{
		{Label: "Design", Weight: 1, Source: "user"},
		{Label: "écriture", Weight: 0.5, Source: "auto"},
	})
	in := []string{"design,ÉCRITURE", "fresh"}
	got, err := svc.PatchObject(ownerCtx(), "obj-case", ObjectPatch{Tags: &in})
	require.NoError(t, err)
	assert.Equal(t, []storage.Tag{
		{Label: "Design", Weight: 1, Source: "user"},
		{Label: "écriture", Weight: 0.5, Source: "auto"},
		{Label: "fresh", Source: "manual"},
	}, got.Tags)
}

// Under the default joiners (both), an edited tag written with a joiner
// keeps a stored tag spelled with spaces, and the reverse.
func TestPatchTagsJoinerMatchesStored(t *testing.T) {
	svc := newTestService(t)
	seedTaggedObject(t, svc, "obj-join", []storage.Tag{
		{Label: "machine learning", Weight: 0.5, Source: "llm"},
		{Label: "Snake_Case", Weight: 1, Source: "user"},
	})
	in := []string{"Machine-Learning snake-case fresh"}
	got, err := svc.PatchObject(ownerCtx(), "obj-join", ObjectPatch{Tags: &in})
	require.NoError(t, err)
	assert.Equal(t, []storage.Tag{
		{Label: "machine learning", Weight: 0.5, Source: "llm"},
		{Label: "Snake_Case", Weight: 1, Source: "user"},
		{Label: "fresh", Source: "manual"},
	}, got.Tags)
}

// Per joiner setting, through the raw analyze hints and PATCH tags: a
// plain tag is stored with its enabled joiners as spaces; a prefixed tag
// exactly as given.
func TestHintJoinerStorageFormPerSetting(t *testing.T) {
	for _, c := range []struct {
		joiner string
		want   []string
	}{
		{"hyphen", []string{"machine learning", "snake_case", "star-list:dev-tools", "lang:go"}},
		{"-", []string{"machine learning", "snake_case", "star-list:dev-tools", "lang:go"}},
		{"underscore", []string{"machine-learning", "snake case", "star-list:dev-tools", "lang:go"}},
		{"_", []string{"machine-learning", "snake case", "star-list:dev-tools", "lang:go"}},
		{"both", []string{"machine learning", "snake case", "star-list:dev-tools", "lang:go"}},
		{"-_", []string{"machine learning", "snake case", "star-list:dev-tools", "lang:go"}},
	} {
		t.Run(c.joiner, func(t *testing.T) {
			j, _ := taglabel.ParseJoiners(c.joiner)
			prev := taglabel.SetJoiners(j)
			t.Cleanup(func() { taglabel.SetJoiners(prev) })
			in := "machine-learning snake_case star-list:dev-tools #lang:go"
			svc := newTestService(t)
			ctx := ownerCtx()
			id, err := svc.Analyze(ctx, AnalyzeRequest{Content: "raw joiner " + c.joiner, Type: "text", Raw: true, Hints: []string{in}})
			require.NoError(t, err)
			obj, err := svc.store.Objects().Get(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, c.want, tagLabelsOf(obj.Tags), "hints")
			seedTaggedObject(t, svc, "obj-joiner", nil)
			patch := []string{in}
			got, err := svc.PatchObject(ctx, "obj-joiner", ObjectPatch{Tags: &patch})
			require.NoError(t, err)
			assert.Equal(t, c.want, tagLabelsOf(got.Tags), "PATCH tags")
		})
	}
}
