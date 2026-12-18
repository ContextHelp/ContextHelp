package service

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// A patch that cannot be applied is refused before anything is written:
// no field to set (a version condition alone sets none), title and
// summary together, a mention that does not parse (an empty one).
func TestPatchObject_UnappliablePatchRefused(t *testing.T) {
	svc, driver := pcEnv(t)
	before := regrGet(t, driver, "pc-plain")
	for name, tc := range map[string]struct {
		patch ObjectPatch
		is    error
		says  string
	}{
		"no field":          {ObjectPatch{}, ErrInvalidPatch, "no field to update"},
		"version alone":     {ObjectPatch{IfVersion: before.Version}, ErrInvalidPatch, "no field to update"},
		"title and summary": {ObjectPatch{Title: strPtr("t"), Summary: strPtr("s")}, ErrInvalidPatch, "send one"},
		"bad mention":       {ObjectPatch{Title: strPtr("t"), Mentions: &[]string{"@"}}, ErrInvalidMention, `"@"`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.PatchObject(ownerCtx(), "pc-plain", tc.patch)
			require.ErrorIs(t, err, tc.is)
			assert.Contains(t, err.Error(), tc.says)
			assert.Equal(t, before.Version, regrGet(t, driver, "pc-plain").Version, "a refused patch wrote")
		})
	}
}

// A patch whose row cannot be stored (a truncated preview with no blob
// key) fails with that error and writes nothing, not even the stance
// it also sets.
func TestPatchObject_UnstorableRowWritesNothing(t *testing.T) {
	svc, driver := pcEnv(t)
	obj := regrGet(t, driver, "pc-plain")
	if obj.Metadata == nil {
		obj.Metadata = map[string]any{}
	}
	obj.Metadata[MetaContentTruncated] = true
	require.NoError(t, driver.Objects().Update(ownerCtx(), obj))
	before := regrGet(t, driver, "pc-plain")

	up := storage.StanceAgree
	_, err := svc.PatchObject(ownerCtx(), "pc-plain", ObjectPatch{Title: strPtr("retitled"), Stance: storage.OptionalStance{Set: true, Value: &up}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "truncated preview")
	after := regrGet(t, driver, "pc-plain")
	assert.Equal(t, before.Version, after.Version, "a refused patch wrote")
	assert.Equal(t, before.Stance, after.Stance)
	assert.Equal(t, before.Summaries, after.Summaries)
}

// The object-updated event of a patch names the stance and the
// highlight colour it sets; a patch that also sets a field written with
// the row names none, as a whole-row update does.
func TestPatchObject_UpdatedEventNamesFields(t *testing.T) {
	svc, _ := pcEnv(t)
	agree, disagree, lean := storage.StanceAgree, storage.StanceDisagree, storage.StanceLeanAgree
	for _, tc := range []struct {
		name  string
		patch ObjectPatch
		want  []string
	}{
		{"stance", ObjectPatch{Stance: storage.OptionalStance{Set: true, Value: &agree}}, []string{"stance"}},
		{"colour", ObjectPatch{HighlightColor: hlColor(storage.HighlightYellow)}, []string{"highlight_color"}},
		{"stance and colour", ObjectPatch{Stance: storage.OptionalStance{Set: true, Value: &disagree}, HighlightColor: hlColor(storage.HighlightPink)},
			[]string{"stance", "highlight_color"}},
		{"row and stance", ObjectPatch{Title: strPtr("retitled"), Stance: storage.OptionalStance{Set: true, Value: &lean}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.PatchObject(ownerCtx(), "pc-hl-1", tc.patch)
			require.NoError(t, err)
			got := rows(t, svc)
			require.NotEmpty(t, got)
			last := got[len(got)-1]
			require.Equal(t, string(events.TopicObjectUpdated), last.Topic)
			var p events.ObjectUpdatedPayload
			require.NoError(t, json.Unmarshal(last.Payload, &p))
			assert.Equal(t, "pc-hl-1", p.ObjectID)
			assert.Equal(t, tc.want, p.Fields)
		})
	}
}
