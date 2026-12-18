package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/sharing"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func jsonKeys(t *testing.T, b []byte) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(b, &m), "%s", b)
	return m
}

// A highlight built without the owner flag marshals with no note, stance,
// stance history or highlight colour key, whatever its fields hold: every consumer of the
// type gets the caller-other-than-owner shape unless the service set the
// flag from the viewer.
func TestPageHighlight_ZeroOwnerMarshalsNoOwnerKeys(t *testing.T) {
	at := time.Date(2026, 11, 3, 9, 0, 0, 0, time.FixedZone("x", 3600))
	h := PageHighlight{
		ObjectID: "hl", Anchor: storage.QuoteAnchor{Exact: "quoted"}, CreatedAt: at,
		Note: "OWNER-NOTE-CANARY", Stance: storage.StancePtr(storage.StanceAgree),
		StanceHistory:  []storage.StanceChange{{Next: storage.StancePtr(storage.StanceAgree), Principal: "OWNER-BY-CANARY"}},
		HighlightColor: hlColorPtr(storage.HighlightPink),
	}
	b, err := json.Marshal(h)
	require.NoError(t, err)
	m := jsonKeys(t, b)
	assert.ElementsMatch(t, []string{"object_id", "anchor", "created_at"}, keysOf(m))
	assert.NotContains(t, string(b), "CANARY")
	assert.NotContains(t, string(b), "pink")
	assert.JSONEq(t, `"2026-11-03T08:00:00Z"`, string(m["created_at"]), "created_at in UTC")

	b, err = json.Marshal(PageHighlight{})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"object_id", "anchor", "created_at"}, keysOf(jsonKeys(t, b)))
}

// The owner's highlight always carries the four keys: "" for no note,
// null for no stance, [] for no history, null for no colour.
func TestPageHighlight_OwnerMarshalsOwnerKeys(t *testing.T) {
	b, err := json.Marshal(PageHighlight{ObjectID: "hl", owner: true})
	require.NoError(t, err)
	m := jsonKeys(t, b)
	assert.JSONEq(t, `""`, string(m["note"]))
	assert.JSONEq(t, `null`, string(m["stance"]))
	assert.JSONEq(t, `[]`, string(m["stance_history"]))
	assert.JSONEq(t, `null`, string(m["highlight_color"]))

	b, err = json.Marshal(PageHighlight{ObjectID: "hl", owner: true, HighlightColor: hlColorPtr(storage.HighlightCyan)})
	require.NoError(t, err)
	assert.JSONEq(t, `"cyan"`, string(jsonKeys(t, b)["highlight_color"]))
}

func hlColorPtr(c storage.HighlightColor) *storage.HighlightColor { return &c }

// Decoding a served highlight keeps what was served: the owner shape
// reads back as an owner highlight, the other shape as not.
func TestPageHighlight_RoundTrip(t *testing.T) {
	for _, owner := range []bool{true, false} {
		in := PageHighlight{ObjectID: "hl", Anchor: storage.QuoteAnchor{Exact: "q"}, CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), owner: owner}
		if owner {
			in.Note = "n"
			in.Stance = storage.StancePtr(storage.StanceNeutral)
			in.StanceHistory = []storage.StanceChange{}
			in.HighlightColor = hlColorPtr(storage.HighlightYellow)
		}
		b, err := json.Marshal(in)
		require.NoError(t, err)
		var out PageHighlight
		require.NoError(t, json.Unmarshal(b, &out))
		assert.Equal(t, in, out, "owner=%v", owner)
		assert.Equal(t, owner, out.Owner())
	}
}

func keysOf(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// PageHighlights answers the served body: data ([] when none), total,
// next_cursor (null on the last page, the cursor while more follow) and
// for the owner the page's set note ("" when none) and its version (0
// when none).
func TestPageHighlights_ResultBody(t *testing.T) {
	svc, _ := pcEnv(t)
	res, err := svc.PageHighlights(ownerCtx(), pcPage, "")
	require.NoError(t, err)
	assert.Equal(t, 3, res.Total)
	b, err := json.Marshal(res)
	require.NoError(t, err)
	m := jsonKeys(t, b)
	assert.ElementsMatch(t, []string{"data", "total", "next_cursor", "set_note", "set_note_version"}, keysOf(m))
	assert.JSONEq(t, `null`, string(m["next_cursor"]))
	assert.Contains(t, string(m["data"]), `"stance_history"`, "the owner's rows")

	res, err = svc.PageHighlights(ownerCtx(), "https://example.com/none", "")
	require.NoError(t, err)
	b, err = json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":[],"total":0,"next_cursor":null,"set_note":"","set_note_version":0}`, string(b))
}

// A missing source and one over MaxPageSourceBytes are refused before
// any read, naming the source parameter.
func TestPageHighlights_SourceRefused(t *testing.T) {
	svc, _ := pcEnv(t)
	for src, msg := range map[string]string{
		"": "source is required",
		strings.Repeat("u", MaxPageSourceBytes+1): "source is 8193 bytes, the limit is 8192",
	} {
		_, err := svc.PageHighlights(ownerCtx(), src, "")
		var pe *ParamError
		require.True(t, errors.As(err, &pe), "%v", err)
		assert.Equal(t, "source", pe.Param)
		assert.Equal(t, msg, pe.Error())
	}
	_, err := svc.PageHighlights(ownerCtx(), strings.Repeat("u", MaxPageSourceBytes), "")
	require.NoError(t, err, "the limit itself is accepted")
}

// The restricted shape survives the result type: a viewer's rows
// marshal with none of the owner's keys.
func TestPageHighlights_RestrictedResultBody(t *testing.T) {
	svc, driver := pcEnv(t)
	v, err := sharing.CompileFor(context.Background(), driver.Sharing(), pcViewer, "", time.Now())
	require.NoError(t, err)
	res, err := svc.PageHighlights(sharing.WithViewer(context.Background(), v), pcPage, "")
	require.NoError(t, err)
	b, err := json.Marshal(res)
	require.NoError(t, err)
	for _, key := range []string{`"note"`, `"stance"`, `"stance_history"`, `"highlight_color"`, "note on "} {
		assert.NotContains(t, string(b), key)
	}
	assert.Equal(t, 2, res.Total)
}

// ListItems answers the served body: data and next_cursor, null on the
// last page.
func TestListItems_ResultBody(t *testing.T) {
	svc := newTestService(t)
	listID := seedTestList(t, svc, "https://example.com/i1", "https://example.com/i2")
	res, err := svc.ListItems(ownerCtx(), listID, ListItemsQuery{Limit: 1})
	require.NoError(t, err)
	require.NotNil(t, res.NextCursor)
	require.Len(t, res.Data, 1)
	b, err := json.Marshal(res)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"data", "next_cursor"}, keysOf(jsonKeys(t, b)))

	res, err = svc.ListItems(ownerCtx(), listID, ListItemsQuery{Cursor: *res.NextCursor})
	require.NoError(t, err)
	assert.Nil(t, res.NextCursor)
	b, err = json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, `null`, string(jsonKeys(t, b)["next_cursor"]))

	res, err = svc.ListItems(ownerCtx(), listID, ListItemsQuery{Source: "https://example.com/never"})
	require.NoError(t, err)
	b, err = json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, `{"data":[],"next_cursor":null}`, string(b))
}

// A source over MaxPageSourceBytes is refused naming source.
func TestListItems_SourceRefused(t *testing.T) {
	svc := newTestService(t)
	listID := seedTestList(t, svc, "https://example.com/i1")
	_, err := svc.ListItems(ownerCtx(), listID, ListItemsQuery{Source: strings.Repeat("s", MaxPageSourceBytes+1)})
	var pe *ParamError
	require.True(t, errors.As(err, &pe), "%v", err)
	assert.Equal(t, "source", pe.Param)
	assert.Equal(t, "source is 8193 bytes, the limit is 8192", pe.Error())
}

// seedTestList stores one item object per source and the owner's list
// holding them; returns the list's ID.
func seedTestList(t *testing.T, svc *Service, sources ...string) string {
	t.Helper()
	var ids []string
	for i, src := range sources {
		id := fmt.Sprintf("tl-item-%d", i)
		at := regrNow.Add(time.Duration(i) * time.Minute)
		require.NoError(t, svc.store.Objects().Create(ownerCtx(), &storage.KnowledgeObject{
			ID: id, Type: "note", RawContent: "item " + src, Source: src, SourceKey: src, Status: storage.ObjectStatusActive,
			ContentHash: "sha256:" + id, CreatedAt: at, UpdatedAt: at,
		}))
		ids = append(ids, id)
	}
	seedList(t, svc.store, "tl-list", "https://example.com/list", ids...)
	return "tl-list"
}
