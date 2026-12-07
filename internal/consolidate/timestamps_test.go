package consolidate_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestBuild_TimestampsOnClaimsAndPassages(t *testing.T) {
	w := newWorld(t)
	w.entity("concept/light", "concept", map[string]string{"en": "Morning Light"})

	seg0 := "Morning light viewing begins immediately at sunrise for ten minutes."
	seg1 := "Delay caffeine intake ninety minutes after waking to avoid an afternoon crash."
	seg2 := "Evening blue light suppresses melatonin secretion for several hours."
	raw := seg0 + "\n" + seg1 + "\n" + seg2

	r0Start := 0
	r0End := utf8.RuneCountInString(seg0)
	r1Start := r0End + 1
	r1End := r1Start + utf8.RuneCountInString(seg1)
	r2Start := r1End + 1
	r2End := r2Start + utf8.RuneCountInString(seg2)

	now := time.Now().UTC().Truncate(time.Second)
	ep := &storage.KnowledgeObject{
		ID:          "ep-timed",
		Type:        "url",
		Status:      storage.ObjectStatusActive,
		RawContent:  raw,
		TextContent: raw,
		ContentHash: "sha256:ep-timed",
		Metadata: map[string]any{
			"title": "Sleep Protocol Episode",
		},
		Graph:     &storage.ObjectGraph{Stamped: true},
		CreatedAt: now,
		UpdatedAt: now,
	}

	// Emit three transcript representation nodes: 00:00, 04:12, and 01:15:30.
	for i, sp := range []struct {
		text      string
		sr, er    int
		sm, em    int64
		claimText string
	}{
		{seg0, r0Start, r0End, 0, 15_000, seg0},
		{seg1, r1Start, r1End, 252_000, 270_000, seg1},
		{seg2, r2Start, r2End, 4_530_000, 4_555_000, ""},
	} {
		_, err := representation.Emit(ep, representation.Spec{
			Kind:    representation.Transcript,
			Label:   "Segment",
			Content: sp.text,
			Anchor:  representation.Anchor{}.WithSpan(sp.sm, sp.em),
			Extra: map[string]any{
				"start_rune": sp.sr,
				"end_rune":   sp.er,
			},
		})
		require.NoError(t, err)
		if sp.claimText != "" {
			nid := storage.NewNodeID(ep.ID, storage.NodeTypeClaim, i)
			ep.Graph.Nodes = append(ep.Graph.Nodes, storage.GraphNode{
				ID:       nid,
				NodeType: storage.NodeTypeClaim,
				Label:    sp.claimText,
				Content:  sp.claimText,
				Order:    i,
				Metadata: map[string]any{
					storage.ClaimMetaQuoteStart: sp.sr,
					storage.ClaimMetaQuoteEnd:   sp.er,
					storage.ClaimMetaLang:       "en",
					storage.ClaimMetaKind:       storage.ClaimKindFact,
				},
			})
			ep.Graph.Edges = append(ep.Graph.Edges, storage.GraphEdge{
				ID:       nid + "->concept/light",
				FromID:   nid,
				ToID:     "ctxt://entity/concept/light",
				EdgeType: storage.EdgeTypeReferences,
			})
		}
	}

	require.NoError(t, w.drv.Objects().Create(w.ctx, ep))
	w.mention(ep.ID, "concept/light")

	gotObj, err := w.drv.Objects().Get(w.ctx, ep.ID)
	require.NoError(t, err)

	// Query hits both claims (seg0 at 00:00, seg1 at 04:12) and the uncovered
	// passage (seg2 at 01:15:30).
	set, err := consolidate.Build(w.ctx, consolidate.Deps{
		Objects:  w.drv.Objects(),
		Entities: w.drv.Entities(),
		Edges:    w.drv.Edges(),
		Corpus:   20,
		Entitled: true,
	}, consolidate.Input{
		Query:    "morning light caffeine evening blue light melatonin",
		Language: "en",
		Seed:     []consolidate.SeedObject{{Object: gotObj, Score: 1}},
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(set.Statements), 3)

	byTimestamp := map[string]consolidate.Evidence{}
	for _, st := range set.Statements {
		for _, ev := range st.Evidence {
			byTimestamp[ev.Timestamp] = ev
		}
	}

	ev0, ok := byTimestamp["[00:00]"]
	require.True(t, ok, "expected [00:00] anchor, got %v", byTimestamp)
	require.NotNil(t, ev0.StartMS)
	assert.Equal(t, int64(0), *ev0.StartMS)
	rawJSON, err := json.Marshal(ev0)
	require.NoError(t, err)
	assert.Contains(t, string(rawJSON), `"start_ms":0`, "zero start_ms must serialize explicitly")

	ev1, ok := byTimestamp["[04:12]"]
	require.True(t, ok, "expected [04:12] anchor, got %v", byTimestamp)
	require.NotNil(t, ev1.StartMS)
	assert.Equal(t, int64(252_000), *ev1.StartMS)

	ev2, ok := byTimestamp["[01:15:30]"]
	require.True(t, ok, "expected [01:15:30] anchor on passage evidence, got %v", byTimestamp)
	require.NotNil(t, ev2.StartMS)
	assert.Equal(t, int64(4_530_000), *ev2.StartMS)
	assert.Empty(t, ev2.ClaimID, "seg2 had no claim, proving fallback passages carry timestamps")

	rendered := consolidate.Render(set)
	assert.Contains(t, rendered, "[00:00]")
	assert.Contains(t, rendered, "[04:12]")
	assert.Contains(t, rendered, "[01:15:30]")

	// Untimed note omits start_ms, end_ms, and timestamp.
	plain := w.plain("note-untimed", "Untimed note discussing morning light exposure outdoors.")
	setUntimed, err := consolidate.Build(w.ctx, consolidate.Deps{
		Objects:  w.drv.Objects(),
		Entities: w.drv.Entities(),
		Edges:    w.drv.Edges(),
		Corpus:   20,
		Entitled: true,
	}, consolidate.Input{
		Query:          "morning light exposure",
		Language:       "en",
		Seed:           []consolidate.SeedObject{{Object: plain, Score: 1}},
		AllowedObjects: map[string]bool{plain.ID: true},
	})
	require.NoError(t, err)
	require.Len(t, setUntimed.Statements, 1)
	evPlain := setUntimed.Statements[0].Evidence[0]
	assert.Nil(t, evPlain.StartMS)
	assert.Nil(t, evPlain.EndMS)
	assert.Empty(t, evPlain.Timestamp)
	plainJSON, err := json.Marshal(evPlain)
	require.NoError(t, err)
	assert.NotContains(t, string(plainJSON), "start_ms")
	assert.NotContains(t, string(plainJSON), "timestamp")
}

func TestBuild_SupersededTranscriptNodeSkipped(t *testing.T) {
	w := newWorld(t)
	quote := "Cold exposure boosts dopamine levels for several hours."
	nRunes := utf8.RuneCountInString(quote)
	now := time.Now().UTC().Truncate(time.Second)

	ep := &storage.KnowledgeObject{
		ID:          "ep-rederived",
		Type:        "url",
		Status:      storage.ObjectStatusActive,
		RawContent:  quote,
		TextContent: quote,
		ContentHash: "sha256:ep-rederived",
		Metadata: map[string]any{
			"title": "Cold Exposure Episode",
			"transcript_segments": []map[string]any{
				{"start_rune": 0, "end_rune": nRunes, "start_ms": int64(60_000), "end_ms": int64(70_000)},
			},
		},
		Graph:     &storage.ObjectGraph{Stamped: true},
		CreatedAt: now,
		UpdatedAt: now,
	}

	oldNode, err := representation.Emit(ep, representation.Spec{
		Kind:    representation.Transcript,
		Label:   "Segment 1 (old)",
		Content: quote,
		Anchor:  representation.Anchor{}.WithSpan(60_000, 70_000),
		Extra:   map[string]any{"start_rune": 0, "end_rune": nRunes},
	})
	require.NoError(t, err)
	newNode, err := representation.Emit(ep, representation.Spec{
		Kind:    representation.Transcript,
		Label:   "Segment 1 (active)",
		Content: quote,
		Anchor:  representation.Anchor{}.WithSpan(310_000, 325_000),
		Extra:   map[string]any{"start_rune": 0, "end_rune": nRunes},
	})
	require.NoError(t, err)
	for i := range ep.Graph.Nodes {
		if ep.Graph.Nodes[i].ID == oldNode.ID {
			ep.Graph.Nodes[i].Metadata[representation.KeySupersededBy] = newNode.ID
		}
	}
	ep.Graph.Nodes = append(ep.Graph.Nodes, storage.GraphNode{
		ID:       storage.NewNodeID(ep.ID, storage.NodeTypeClaim, 0),
		NodeType: storage.NodeTypeClaim,
		Label:    quote,
		Content:  quote,
		Order:    0,
		Metadata: map[string]any{
			storage.ClaimMetaQuoteStart: 0,
			storage.ClaimMetaQuoteEnd:   nRunes,
			storage.ClaimMetaLang:       "en",
			storage.ClaimMetaKind:       storage.ClaimKindFact,
		},
	})
	require.NoError(t, w.drv.Objects().Create(w.ctx, ep))
	gotObj, err := w.drv.Objects().Get(w.ctx, ep.ID)
	require.NoError(t, err)

	set, err := consolidate.Build(w.ctx, consolidate.Deps{
		Objects:  w.drv.Objects(),
		Entities: w.drv.Entities(),
		Edges:    w.drv.Edges(),
		Corpus:   20,
		Entitled: true,
	}, consolidate.Input{
		Query:    "cold exposure dopamine",
		Language: "en",
		Seed:     []consolidate.SeedObject{{Object: gotObj, Score: 1}},
	})
	require.NoError(t, err)
	require.Len(t, set.Statements, 1)
	ev := set.Statements[0].Evidence[0]
	require.NotNil(t, ev.StartMS)
	assert.Equal(t, int64(310_000), *ev.StartMS, "must read active node, skipping superseded node")
	assert.Equal(t, "[05:10]", ev.Timestamp)
}

func TestBuild_AllowedObjectsBlocksOneHopClaimLinkAndEmptyScope(t *testing.T) {
	w := newWorld(t)
	w.fill(10)
	w.entity("concept/sleep", "concept", map[string]string{"en": "Sleep Architecture"})

	inObj := w.object("ep-in", nil, claimSpec{
		quote:    "In-collection episode recommends viewing morning sunlight for ten minutes.",
		lang:     "en",
		entities: []string{"concept/sleep"},
	})
	outObj := w.object("ep-out", nil, claimSpec{
		quote:    "Out-of-collection episode recommends sixty minutes of morning sunlight.",
		lang:     "en",
		entities: []string{"concept/sleep"},
	})
	// Link the in-collection claim to the out-of-collection claim via contradicts.
	w.link(consolidate.LinkContradicts, claimID(inObj.ID, 0), claimID(outObj.ID, 0))

	linked, err := consolidate.LinkQuery(w.ctx, w.drv.Entities(), "Sleep Architecture morning sunlight", 5)
	require.NoError(t, err)

	set, err := consolidate.Build(w.ctx, consolidate.Deps{
		Objects:  w.drv.Objects(),
		Entities: w.drv.Entities(),
		Edges:    w.drv.Edges(),
		Corpus:   20,
		Entitled: true,
	}, consolidate.Input{
		Query:          "Sleep Architecture morning sunlight",
		Language:       "en",
		Seed:           []consolidate.SeedObject{{Object: inObj, Score: 1}, {Object: outObj, Score: 0.9}},
		Linked:         linked,
		AllowedObjects: map[string]bool{inObj.ID: true},
	})
	require.NoError(t, err)
	require.NotEmpty(t, set.Statements)
	assert.Empty(t, set.Threads, "1-hop link to out-of-scope claim must not form a leaked thread")
	for _, st := range set.Statements {
		for _, ev := range st.Evidence {
			assert.Equal(t, inObj.ID, ev.ObjectID, "out-of-scope object %q leaked", ev.ObjectID)
			assert.False(t, strings.Contains(ev.Quote, "sixty minutes"))
		}
	}

	// Non-nil empty AllowedObjects returns an honest empty set.
	emptySet, err := consolidate.Build(w.ctx, consolidate.Deps{
		Objects:  w.drv.Objects(),
		Entities: w.drv.Entities(),
		Edges:    w.drv.Edges(),
		Corpus:   20,
		Entitled: true,
	}, consolidate.Input{
		Query:          "Sleep Architecture morning sunlight",
		Language:       "en",
		Seed:           []consolidate.SeedObject{{Object: inObj, Score: 1}},
		Linked:         linked,
		AllowedObjects: map[string]bool{},
	})
	require.NoError(t, err)
	assert.Empty(t, emptySet.Statements)
	assert.Empty(t, emptySet.Entities)
	assert.Empty(t, emptySet.Threads)
}
