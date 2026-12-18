package storageutil

import (
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/mentions"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
	"github.com/ideacrafterslabs/ctxt/internal/taglabel/taglabeltest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubmissionApplyReplacesNoteAndData(t *testing.T) {
	obj := &storage.KnowledgeObject{
		InboxNote: "captions transcript",
		Metadata:  map[string]any{"final_url": "https://x", "data": map[string]any{"title": "old"}},
	}
	sub := Submission{
		Note: "whisper transcript",
		Data: map[string]any{"title": "new", "channel": "c"},
	}

	fields := sub.Apply(obj)

	assert.Equal(t, "whisper transcript", obj.InboxNote)
	assert.Equal(t, map[string]any{"title": "new", "channel": "c"}, obj.Metadata["data"])
	assert.Equal(t, "https://x", obj.Metadata["final_url"], "other metadata keys stay")
	assert.ElementsMatch(t, []string{"inbox_note", "metadata"}, fields)
}

func TestSubmissionApplyEmptyKeepsStored(t *testing.T) {
	obj := &storage.KnowledgeObject{
		InboxNote: "keep me",
		Metadata:  map[string]any{"data": map[string]any{"a": 1}},
	}

	fields := Submission{}.Apply(obj)

	assert.Equal(t, "keep me", obj.InboxNote)
	assert.Equal(t, map[string]any{"a": 1}, obj.Metadata["data"])
	assert.Empty(t, fields)
}

func TestSubmissionApplyUnionsTagsAndMentions(t *testing.T) {
	obj := &storage.KnowledgeObject{
		Tags:     []storage.Tag{{Label: "go", Source: "auto", Weight: 0.4}},
		Mentions: mentions.ParseSlice([]string{"@creator.fireship"}),
	}
	sub := Submission{
		Hints:    []storage.Tag{{Label: "go", Source: "user", Weight: 1}, {Label: "tools", Source: "user", Weight: 1}},
		Mentions: mentions.ParseSlice([]string{"@creator.fireship", "@guest.ada"}),
	}

	fields := sub.Apply(obj)

	require.Len(t, obj.Tags, 2, "tag labels are unique")
	assert.Equal(t, "auto", obj.Tags[0].Source, "stored tag wins on a shared label")
	assert.Equal(t, "tools", obj.Tags[1].Label)
	require.Len(t, obj.Mentions, 2)
	assert.ElementsMatch(t, []string{"tags", "mentions"}, fields)
}

func TestSubmissionApplyNoChangeReportsNothing(t *testing.T) {
	obj := &storage.KnowledgeObject{
		InboxNote: "n",
		Metadata:  map[string]any{"data": map[string]any{"a": "b"}},
		Tags:      []storage.Tag{{Label: "x"}},
	}
	sub := Submission{Note: "n", Data: map[string]any{"a": "b"}, Hints: []storage.Tag{{Label: "x", Source: "user"}}}

	assert.Empty(t, sub.Apply(obj))
}

// A hint that matches a stored tag except for case adds nothing; the
// stored spelling stays.
func TestSubmissionApplyUnionIgnoresCase(t *testing.T) {
	obj := &storage.KnowledgeObject{
		Tags: []storage.Tag{{Label: "Design", Source: "user", Weight: 1}, {Label: "Écriture", Source: "auto"}},
	}
	sub := Submission{Hints: []storage.Tag{
		{Label: "design", Source: "user", Weight: 1},
		{Label: "écriture", Source: "user", Weight: 1},
		{Label: "UX", Source: "user", Weight: 1},
		{Label: "ux", Source: "user", Weight: 1},
	}}

	fields := sub.Apply(obj)

	labels := make([]string, len(obj.Tags))
	for i, tg := range obj.Tags {
		labels[i] = tg.Label
	}
	assert.Equal(t, []string{"Design", "Écriture", "UX"}, labels)
	assert.Equal(t, []string{"tags"}, fields)

	assert.Empty(t, Submission{Hints: []storage.Tag{{Label: "DESIGN", Source: "user"}}}.Apply(obj),
		"a case-only variant of a stored tag changes nothing")
}

// The shared table through the re-submission union: a resubmitted hint
// adds its tags to an object without them, and nothing to an object
// carrying them in another case.
func TestSubmissionApplySharedCases(t *testing.T) {
	hints := func(in string) []storage.Tag {
		var out []storage.Tag
		for _, l := range taglabel.Split([]string{in}) {
			out = append(out, storage.Tag{Label: l, Source: "user"})
		}
		return out
	}
	for _, tc := range taglabeltest.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			fresh := &storage.KnowledgeObject{}
			Submission{Hints: hints(tc.In)}.Apply(fresh)
			var got []string
			for _, tg := range fresh.Tags {
				got = append(got, tg.Label)
			}
			if !slices.Equal(got, tc.Want) {
				t.Errorf("union into none = %q, want %q", got, tc.Want)
			}
			upper := &storage.KnowledgeObject{}
			for _, l := range tc.Want {
				upper.Tags = append(upper.Tags, storage.Tag{Label: strings.ToUpper(l), Source: "auto"})
			}
			before := slices.Clone(upper.Tags)
			if fields := (Submission{Hints: hints(tc.In)}).Apply(upper); len(fields) != 0 || !slices.Equal(upper.Tags, before) {
				t.Errorf("union into the upper-cased tags changed %v: %+v", fields, upper.Tags)
			}
		})
	}
}

// The sitting a re-submission was taken in replaces the stored one.
func TestSubmission_SittingIDApplied(t *testing.T) {
	obj := &storage.KnowledgeObject{Metadata: map[string]any{storage.MetadataSittingID: "old"}}
	fields := Submission{SittingID: "new"}.Apply(obj)
	assert.Equal(t, "new", obj.Metadata[storage.MetadataSittingID])
	assert.Equal(t, []string{"metadata"}, fields)
	assert.Empty(t, Submission{SittingID: "new"}.Apply(obj), "the same sitting changed nothing")
	assert.Empty(t, Submission{}.Apply(obj), "no sitting changed the stored one")
	assert.Equal(t, "new", obj.Metadata[storage.MetadataSittingID])
}

// A selection's anchor replaces the stored one; none keeps it.
func TestSubmission_AnchorApplied(t *testing.T) {
	obj := &storage.KnowledgeObject{}
	a := storage.QuoteAnchor{Exact: "quote", Prefix: "p", Suffix: "s"}
	assert.Equal(t, []string{"metadata"}, Submission{Anchor: a}.Apply(obj))
	got, ok := storage.AnchorOf(obj.Metadata)
	require.True(t, ok)
	assert.Equal(t, a, got)
	assert.Empty(t, Submission{Anchor: a}.Apply(obj), "the same anchor changed nothing")
	assert.Empty(t, Submission{}.Apply(obj), "no anchor kept the stored one")

	b := storage.QuoteAnchor{Exact: "other"}
	assert.Equal(t, []string{"metadata"}, Submission{Anchor: b, SittingID: "s-1"}.Apply(obj), "metadata named once")
	got, _ = storage.AnchorOf(obj.Metadata)
	assert.Equal(t, b, got)
}

// An anchor is never written onto an encrypted object: it quotes the
// sealed content in clear. The rest of the submission still lands.
func TestSubmission_AnchorDroppedOnEncrypted(t *testing.T) {
	obj := &storage.KnowledgeObject{ID: "enc", Encrypted: true}
	a := storage.QuoteAnchor{Exact: "sealed quote", Prefix: "p", Suffix: "s"}
	assert.Empty(t, Submission{Anchor: a}.Apply(obj))
	_, has := obj.Metadata[storage.MetadataAnchor]
	assert.False(t, has, "metadata %v", obj.Metadata)

	assert.Equal(t, []string{"metadata"}, Submission{Anchor: a, SittingID: "s-1"}.Apply(obj))
	assert.Equal(t, "s-1", obj.Metadata[storage.MetadataSittingID])
	_, has = obj.Metadata[storage.MetadataAnchor]
	assert.False(t, has, "metadata %v", obj.Metadata)
}

// An element capture's parts replace the stored ones whole, in the new
// order; none keeps them.
func TestSubmission_ElementsApplied(t *testing.T) {
	obj := &storage.KnowledgeObject{}
	e := storage.ElementRefs{{Selector: "#b", Heading: "Bee"}, {Selector: "#a"}}
	assert.Equal(t, []string{"metadata"}, Submission{Elements: e}.Apply(obj))
	got, ok := storage.ElementsOf(obj.Metadata)
	require.True(t, ok)
	assert.Equal(t, e, got)
	assert.Empty(t, Submission{Elements: e}.Apply(obj), "the same parts changed nothing")
	assert.Empty(t, Submission{}.Apply(obj), "no parts kept the stored ones")

	next := storage.ElementRefs{{Selector: "#c"}}
	assert.Equal(t, []string{"metadata"}, Submission{Elements: next, SittingID: "s-1"}.Apply(obj), "metadata named once")
	got, _ = storage.ElementsOf(obj.Metadata)
	assert.Equal(t, next, got)
}

// Parts are never written onto an encrypted object: the capture keeps
// no selectors or headings. The rest of the submission still lands.
func TestSubmission_ElementsDroppedOnEncrypted(t *testing.T) {
	obj := &storage.KnowledgeObject{ID: "enc", Encrypted: true}
	e := storage.ElementRefs{{Selector: "#secret-sel", Heading: "secret heading"}}
	assert.Empty(t, Submission{Elements: e}.Apply(obj))
	assert.Equal(t, []string{"metadata"}, Submission{Elements: e, SittingID: "s-1"}.Apply(obj))
	_, has := obj.Metadata[storage.MetadataElements]
	assert.False(t, has, "metadata %v", obj.Metadata)
}

// A submission changing every part reports each field once, in a fixed
// order: note, metadata (data, sitting, anchor and elements together),
// tags, mentions.
func TestSubmissionApplyEveryPartNamesEachFieldOnceInOrder(t *testing.T) {
	obj := &storage.KnowledgeObject{InboxNote: "old"}
	sub := Submission{
		Note:      "new",
		Data:      map[string]any{"k": "v"},
		SittingID: "s-1",
		Anchor:    storage.QuoteAnchor{Exact: "quote"},
		Elements:  storage.ElementRefs{{Selector: "#a"}},
		Hints:     []storage.Tag{{Label: "go", Source: "user"}},
		Mentions:  mentions.ParseSlice([]string{"@creator.fireship"}),
	}
	assert.Equal(t, []string{"inbox_note", "metadata", "tags", "mentions"}, sub.Apply(obj))
	assert.Equal(t, map[string]any{"k": "v"}, obj.Metadata[MetadataDataKey])
	assert.Equal(t, "s-1", obj.Metadata[storage.MetadataSittingID])
	_, hasAnchor := storage.AnchorOf(obj.Metadata)
	_, hasElements := storage.ElementsOf(obj.Metadata)
	assert.True(t, hasAnchor && hasElements, "metadata %v", obj.Metadata)

	// Data alone, then sitting alone, each still names metadata.
	assert.Equal(t, []string{"metadata"}, Submission{Data: map[string]any{"k": "w"}}.Apply(obj))
	assert.Equal(t, []string{"metadata"}, Submission{SittingID: "s-2", Data: map[string]any{"k": "w"}}.Apply(obj))
}
