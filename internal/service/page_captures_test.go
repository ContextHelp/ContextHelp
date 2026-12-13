package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	authn "github.com/ideacrafterslabs/ctxt/internal/auth"
	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/sharing/sharingtest"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	pcPage    = "https://example.com/post"
	pcViewer  = "prn_pc_viewer"
	pcHistory = "prn_pc_history"
)

// pcEnv stores, for pcPage: two highlights of notes (the viewer's grant
// shows every field of a note), one of a contact (hidden from the
// viewer), a note under the page without an anchor; and a highlight of
// another page.
func pcEnv(t *testing.T) (*Service, storage.StorageDriver) {
	t.Helper()
	svc := newTestService(t)
	driver := svc.store
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)
	mk := func(id, typ, source string, offset time.Duration, anchored bool) {
		t.Helper()
		o := &storage.KnowledgeObject{
			ID: id, Type: typ, RawContent: "quote " + id, Source: source, ContentHash: "sha256:" + id,
			Status: storage.ObjectStatusActive, InboxNote: "note on " + id,
			CreatedAt: at.Add(offset), UpdatedAt: at.Add(offset),
		}
		if anchored {
			storage.QuoteAnchor{Exact: "quote " + id, Prefix: "before ", Suffix: " after"}.SetOn(&o.Metadata)
		}
		require.NoError(t, driver.Objects().Create(ownerCtx(), o))
	}
	mk("pc-hl-2", "note", pcPage, 2*time.Minute, true)
	mk("pc-hl-1", "note", pcPage, time.Minute, true)
	mk("pc-hidden", "contact", pcPage, 3*time.Minute, true)
	mk("pc-plain", "note", pcPage, 4*time.Minute, false)
	mk("pc-other", "note", "https://example.com/other", 0, true)
	for _, s := range []storage.Stance{storage.StanceLeanAgree, storage.StanceDisagree} {
		_, err := driver.Objects().SetStance(ownerCtx(), "pc-hl-1", storage.StanceUpdate{Next: storage.StancePtr(s), By: pcHistory, At: at.Add(time.Hour)})
		require.NoError(t, err)
	}
	sharingtest.EnsurePrincipal(t, driver, pcViewer, storage.PrincipalKindPerson, authn.RoleReader)
	sharingtest.Grant(t, driver, sharing.Policy{Name: "pc-notes", Data: "type==note", Fields: map[string][]string{"note": {sharing.FieldAll}}}, pcViewer)
	return svc, driver
}

func pcIDs(hs []PageHighlight) []string {
	var ids []string
	for _, h := range hs {
		ids = append(ids, h.ObjectID)
	}
	return ids
}

// The owner gets every highlight of the page, oldest first, with anchor,
// note, stance and the stance history; nothing of another page and no
// capture without an anchor.
func TestPageHighlights_Owner(t *testing.T) {
	svc, _ := pcEnv(t)
	hs, truncated, err := svc.PageHighlights(ownerCtx(), pcPage)
	require.NoError(t, err)
	assert.False(t, truncated)
	require.Equal(t, []string{"pc-hl-1", "pc-hl-2", "pc-hidden"}, pcIDs(hs))
	h := hs[0]
	assert.True(t, h.Owner)
	assert.Equal(t, storage.QuoteAnchor{Exact: "quote pc-hl-1", Prefix: "before ", Suffix: " after"}, h.Anchor)
	assert.Equal(t, "note on pc-hl-1", h.Note)
	require.NotNil(t, h.Stance)
	assert.Equal(t, storage.StanceDisagree, *h.Stance)
	require.Len(t, h.StanceHistory, 2)
	assert.Equal(t, storage.StanceLeanAgree, *h.StanceHistory[1].Previous)
	assert.Equal(t, pcHistory, h.StanceHistory[1].Principal)
	assert.Nil(t, hs[1].Stance)
	assert.Empty(t, hs[1].StanceHistory)
}

// A restricted viewer gets only the highlights it sees, never a stance or
// its history, even under a grant that shows every field.
func TestPageHighlights_RestrictedViewer(t *testing.T) {
	svc, driver := pcEnv(t)
	v, err := sharing.CompileFor(context.Background(), driver.Sharing(), pcViewer, "", time.Now())
	require.NoError(t, err)
	hs, _, err := svc.PageHighlights(sharing.WithViewer(context.Background(), v), pcPage)
	require.NoError(t, err)
	require.Equal(t, []string{"pc-hl-1", "pc-hl-2"}, pcIDs(hs))
	for _, h := range hs {
		assert.False(t, h.Owner)
		assert.Nil(t, h.Stance)
		assert.Nil(t, h.StanceHistory)
		assert.Empty(t, h.Note, "the note is the owner's")
		assert.NotEmpty(t, h.Anchor.Exact)
	}
}

// Past the cap the answer is cut, oldest kept, and says so.
func TestPageHighlights_Truncated(t *testing.T) {
	svc, _ := pcEnv(t)
	hs, truncated, err := svc.pageHighlights(ownerCtx(), pcPage, 2)
	require.NoError(t, err)
	assert.True(t, truncated)
	assert.Equal(t, []string{"pc-hl-1", "pc-hl-2"}, pcIDs(hs))
}

// A context no transport attached a viewer to reads nothing.
func TestPageHighlights_NoViewerFailsClosed(t *testing.T) {
	svc, _ := pcEnv(t)
	_, _, err := svc.PageHighlights(context.Background(), pcPage)
	require.Error(t, err)
}
