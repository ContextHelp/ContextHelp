package leaktest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// The page captures lookup is owner-private on the stance and the note:
// a viewer whose grant shows every field of a highlight gets the
// highlight, its anchor included, with no stance, no stance history and
// no note key; a highlight whose content its grant hides comes back not
// at all (the anchor quotes the content). The owner gets both highlights
// with stance, history and note.
func TestPageCapturesStanceIsOwnerPrivate(t *testing.T) {
	f := Start(t, storageutil.NewTestDriver(t))
	p := perObjectPrincipal(t, f)
	const (
		page       = "https://example.com/highlighted"
		by         = "POB-PAGE-STANCE-CANARY"
		hiddenText = "POB-HIDDEN-ANCHOR-CANARY"
		noteText   = "POB-PAGE-NOTE-CANARY"
	)
	ctx := context.Background()
	objs := f.Server.Driver.Objects()
	// Each highlight has its own context: the hidden one's anchor is
	// withheld as content, and its text must not occur in the shown one.
	for id, a := range map[string]storage.QuoteAnchor{
		perObjectShared:  {Exact: perObjectShown, Prefix: "before ", Suffix: " after"},
		perObjectPrivate: {Exact: hiddenText, Prefix: "hidden-before ", Suffix: " hidden-after"},
	} {
		o, err := objs.Get(ctx, id)
		require.NoError(t, err)
		o.Source = page
		o.InboxNote = noteText
		a.SetOn(&o.Metadata)
		require.NoError(t, objs.Update(ctx, o))
		_, err = objs.SetStance(ctx, id, storage.StanceUpdate{
			Next: storage.StancePtr(storage.StanceLeanDisagree), By: by, At: time.Date(2026, 10, 16, 10, 0, 0, 0, time.UTC),
		})
		require.NoError(t, err)
	}
	path := "/captures?kind=selection&history=false&source=" + url.QueryEscape(page)
	type answer struct {
		Data []map[string]json.RawMessage `json:"data"`
	}

	cctx, cancel := context.WithTimeout(ctx, CallTimeout)
	defer cancel()
	r, err := f.HTTP(cctx, p, http.MethodGet, path, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
	var got answer
	require.NoError(t, json.Unmarshal(r.Body, &got), "%s", r.Body)
	require.Len(t, got.Data, 1, "%s", r.Body)
	h := got.Data[0]
	assert.JSONEq(t, `"`+perObjectShared+`"`, string(h["object_id"]))
	assert.Contains(t, string(h["anchor"]), perObjectShown)
	assert.NotContains(t, h, "stance")
	assert.NotContains(t, h, "stance_history")
	assert.NotContains(t, h, "note")
	assert.NotContains(t, string(r.Body), noteText)
	assert.NotContains(t, string(r.Body), `"stance`)
	assert.NotContains(t, string(r.Body), by)
	assert.NotContains(t, string(r.Body), hiddenText)
	assert.NotContains(t, string(r.Body), perObjectPrivate)

	r, err = f.HTTP(cctx, f.Principal(NameOwner), http.MethodGet, path, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, r.Status, "%s", excerpt(r.Body))
	got = answer{}
	require.NoError(t, json.Unmarshal(r.Body, &got), "%s", r.Body)
	require.Len(t, got.Data, 2, "%s", r.Body)
	for _, h := range got.Data {
		assert.JSONEq(t, `"lean-disagree"`, string(h["stance"]))
		assert.Contains(t, string(h["stance_history"]), by)
		assert.JSONEq(t, `"`+noteText+`"`, string(h["note"]))
	}
}
