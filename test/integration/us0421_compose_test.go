package integration

import (
	"encoding/json"
	"fmt"
	gohttp "net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestUS0421_ComposeAboutCollectionGrounded(t *testing.T) {
	env := startUS0421Env(t, nil)
	env.seedEntity(t, "concept/morning-light", "concept", map[string]string{"en": "Morning Light"})

	ep1 := env.seedEpisode(t, "ep-light-1", "Episode 1: Morning Sunlight", "en", []us0421Segment{
		{
			Text:          "View outdoor morning sunlight within thirty minutes of waking for ten minutes.",
			StartMS:       65_000,
			EndMS:         82_000,
			ClaimProp:     "View outdoor morning sunlight within thirty minutes of waking for ten minutes.",
			ClaimEntities: []string{"concept/morning-light"},
		},
	})
	ep2 := env.seedEpisode(t, "ep-light-2", "Episode 2: Overcast Days", "en", []us0421Segment{
		{
			Text:          "On overcast mornings stay outdoors for twenty to thirty minutes to anchor cortisol.",
			StartMS:       185_000,
			EndMS:         205_000,
			ClaimProp:     "On overcast mornings stay outdoors for twenty to thirty minutes to anchor cortisol.",
			ClaimEntities: []string{"concept/morning-light"},
		},
	})
	env.seedCollection(t, "col_huberman", storage.CollectionKindFeed, "Huberman Lab", ep1.ID, ep2.ID)
	env.rebuildFTS(t)

	for _, structure := range []string{compose.FAQ, compose.Brief} {
		t.Run(structure, func(t *testing.T) {
			resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
				"query":      "morning light viewing protocol",
				"structure":  structure,
				"collection": "huberman-lab",
			})
			require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))

			var out dpkmsclient.ComposeResponse
			require.NoError(t, json.Unmarshal(raw, &out))
			assert.Equal(t, structure, out.Selection.Structure)
			require.NotEmpty(t, out.Statements)
			cited := map[string]bool{}
			for _, st := range out.Statements {
				require.NotEmpty(t, st.Evidence)
				for _, ev := range st.Evidence {
					assert.True(t, ev.ObjectID == ep1.ID || ev.ObjectID == ep2.ID, "unexpected object %q", ev.ObjectID)
					assert.NotEmpty(t, ev.Quote)
					assert.NotEmpty(t, ev.Timestamp)
					cited[ev.ObjectID] = true
				}
			}
			assert.True(t, cited[ep1.ID], "expected ep-light-1 cited")
			assert.True(t, cited[ep2.ID], "expected ep-light-2 cited")
			assert.Contains(t, out.Text, "[ref:ep-light-1#")
			assert.Contains(t, out.Text, "[01:05]")
			assert.Contains(t, out.Text, "[03:05]")
		})
	}
}

func TestUS0421_CollectionScopeExcludesOutside(t *testing.T) {
	env := startUS0421Env(t, nil)
	env.seedEntity(t, "concept/caffeine", "concept", map[string]string{"en": "Caffeine Timing"})

	epIn := env.seedEpisode(t, "ep-in", "Show Episode: Caffeine Delay", "en", []us0421Segment{
		{
			Text:          "Delay caffeine intake ninety minutes after waking to clear morning adenosine.",
			StartMS:       120_000,
			EndMS:         140_000,
			ClaimProp:     "Delay caffeine intake ninety minutes after waking to clear morning adenosine.",
			ClaimEntities: []string{"concept/caffeine"},
		},
	})
	epOut := env.seedEpisode(t, "ep-out", "Outside Show: Contradicting Advice", "en", []us0421Segment{
		{
			Text:          "Drink espresso immediately on waking for peak adenosine blockade and alertness.",
			StartMS:       30_000,
			EndMS:         45_000,
			ClaimProp:     "Drink espresso immediately on waking for peak adenosine blockade.",
			ClaimEntities: []string{"concept/caffeine"},
		},
	})

	// Add a 1-hop claim_link edge between the inside claim and outside claim;
	// strict collection scoping must block outside objects even across 1-hop links.
	cIn := storage.NewNodeID(epIn.ID, storage.NodeTypeClaim, 0)
	cOut := storage.NewNodeID(epOut.ID, storage.NodeTypeClaim, 0)
	require.NoError(t, env.driver.Edges().CreateAll(ownerCtx(), []*storage.Edge{
		{ID: "cl-1", FromType: consolidate.EdgeEndpointClaim, FromID: cIn, ToType: consolidate.EdgeEndpointClaim, ToID: cOut, EdgeType: consolidate.LinkContradicts, Weight: 1, CreatedAt: nowTrunc()},
		{ID: "cl-2", FromType: consolidate.EdgeEndpointClaim, FromID: cOut, ToType: consolidate.EdgeEndpointClaim, ToID: cIn, EdgeType: consolidate.LinkContradictedBy, Weight: 1, CreatedAt: nowTrunc()},
	}))

	env.seedCollection(t, "col_feed_show", storage.CollectionKindFeed, "Neuroscience Feed", epIn.ID)
	env.seedCollection(t, "col_sel_sleep", storage.CollectionKindSelection, "Sleep Research", epIn.ID)
	env.rebuildFTS(t)

	for _, colName := range []string{"neuroscience-feed", "sleep-research"} {
		t.Run(colName, func(t *testing.T) {
			resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
				"query":      "caffeine timing adenosine",
				"structure":  compose.Brief,
				"collection": colName,
			})
			require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))

			var out dpkmsclient.ComposeResponse
			require.NoError(t, json.Unmarshal(raw, &out))
			require.NotEmpty(t, out.Statements)
			assert.Empty(t, out.Threads, "1-hop link to outside episode must not leak a thread")
			assert.NotContains(t, out.Text, epOut.ID)
			assert.NotContains(t, out.Text, "Drink espresso immediately")
			for _, st := range out.Statements {
				for _, ev := range st.Evidence {
					assert.Equal(t, epIn.ID, ev.ObjectID)
				}
			}
		})
	}
}

func TestUS0421_ObjectFilterRestrictsScope(t *testing.T) {
	env := startUS0421Env(t, nil)
	ep1 := env.seedEpisode(t, "ep-sub-1", "Episode 1", "en", []us0421Segment{
		{
			Text:      "Adenosine receptor sensitivity rises steadily during afternoon wakefulness.",
			StartMS:   90_000,
			EndMS:     105_000,
			ClaimProp: "Adenosine receptor sensitivity rises steadily during afternoon wakefulness.",
		},
	})
	ep2 := env.seedEpisode(t, "ep-sub-2", "Episode 2", "en", []us0421Segment{
		{
			Text:      "Adenosine receptor clearance accelerates during deep slow-wave sleep stages.",
			StartMS:   150_000,
			EndMS:     170_000,
			ClaimProp: "Adenosine receptor clearance accelerates during deep slow-wave sleep stages.",
		},
	})
	epOutside := env.seedEpisode(t, "ep-outside", "Outside Episode", "en", []us0421Segment{
		{
			Text:      "Adenosine receptor blocking supplements are sold over the counter.",
			StartMS:   10_000,
			EndMS:     20_000,
			ClaimProp: "Adenosine receptor blocking supplements are sold over the counter.",
		},
	})
	env.seedCollection(t, "col_hlab", storage.CollectionKindSelection, "Huberman Lab", ep1.ID, ep2.ID)
	env.rebuildFTS(t)

	// Restrict to ep1 inside collection: ep2 and epOutside must not appear.
	resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "adenosine receptor timing",
		"structure":  compose.Answer,
		"collection": "huberman-lab",
		"objects":    []string{ep1.ID},
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))
	var out dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal(raw, &out))
	require.NotEmpty(t, out.Statements)
	for _, st := range out.Statements {
		for _, ev := range st.Evidence {
			assert.Equal(t, ep1.ID, ev.ObjectID)
		}
	}
	assert.NotContains(t, out.Text, ep2.ID)
	assert.NotContains(t, out.Text, epOutside.ID)

	// Unknown object ID fails loudly (404 NOT_FOUND) and never widens scope.
	resp, raw = doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":   "adenosine receptor",
		"objects": []string{"ep-does-not-exist"},
	})
	assert.Equal(t, gohttp.StatusNotFound, resp.StatusCode, string(raw))

	// Out-of-collection object ID fails loudly (400 INVALID_REQUEST) and never widens scope.
	resp, raw = doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "adenosine receptor",
		"collection": "huberman-lab",
		"objects":    []string{epOutside.ID},
	})
	assert.Equal(t, gohttp.StatusBadRequest, resp.StatusCode, string(raw))
}

func TestUS0421_VerbatimQuoteMatchesOffsets(t *testing.T) {
	// Custom writer returns one grounded statement (ids:[1]) and one uncited
	// hallucinated statement (ids:[]) to verify uncited statements never render.
	env := startUS0421Env(t, func(prompt string) string {
		if strings.Contains(prompt, "Compare only numbered statements") {
			return "[]"
		}
		return `[{"section":"answer","statement":"Evening sauna sessions lower core temperature afterward.","ids":[1]},` +
			`{"section":"answer","statement":"Fabricated unverified claim with no citation.","ids":[]}]`
	})

	ep := env.seedEpisode(t, "ep-utf8", "Episode: Thermal Regulation — Café Notes", "en", []us0421Segment{
		{
			Text:    "Introductory café résumé notes with multi-byte UTF-8 runes — before the protocol.",
			StartMS: 0,
			EndMS:   25_000,
		},
		{
			Text:      "A twenty-minute sauna session — followed by cooling — lowers core body temperature for sleep.",
			StartMS:   135_000,
			EndMS:     160_000,
			ClaimProp: "A twenty-minute sauna session lowers core body temperature for sleep.",
		},
	})
	env.seedCollection(t, "col_thermal", storage.CollectionKindSelection, "Thermal Lab", ep.ID)
	env.rebuildFTS(t)

	resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "sauna core body temperature",
		"structure":  compose.Answer,
		"collection": "thermal-lab",
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))

	var out dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal(raw, &out))
	assert.Equal(t, 1, out.Dropped, "uncited statement must be dropped")
	assert.NotContains(t, out.Text, "Fabricated unverified claim")
	require.Len(t, out.Statements, 1)
	require.Len(t, out.Statements[0].Evidence, 1)

	ev := out.Statements[0].Evidence[0]
	assert.Greater(t, ev.QuoteStart, 0, "quote sits past UTF-8 intro segment")
	gotQuote, ok := storage.QuoteAt(ep.RawContent, ev.QuoteStart, ev.QuoteEnd)
	require.True(t, ok, "offsets [%d, %d) must index stored RawContent", ev.QuoteStart, ev.QuoteEnd)
	assert.Equal(t, ev.Quote, gotQuote)

	cl := storage.Claim{Quote: ev.Quote, QuoteStart: ev.QuoteStart, QuoteEnd: ev.QuoteEnd}
	assert.True(t, cl.Verify(ep.RawContent), "Claim.Verify must pass on rendered evidence")
}

func TestUS0421_TimestampAnchorsMMSSAndHHMMSS(t *testing.T) {
	env := startUS0421Env(t, nil)
	ep := env.seedEpisode(t, "ep-anchors", "Episode 42: Full Day Protocol", "en", []us0421Segment{
		{
			Text:      "At opening sunrise light cues the suprachiasmatic nucleus immediately.",
			StartMS:   0,
			EndMS:     18_000,
			ClaimProp: "At opening sunrise light cues the suprachiasmatic nucleus immediately.",
		},
		{
			Text:      "Mid-morning sunlight reinforces dopamine and alertness pathways reliably.",
			StartMS:   252_000, // 04:12
			EndMS:     270_000,
			ClaimProp: "Mid-morning sunlight reinforces dopamine and alertness pathways reliably.",
		},
		{
			Text:      "Late evening dim light protects nighttime melatonin release past hour one.",
			StartMS:   4_530_000, // 01:15:30
			EndMS:     4_555_000,
			ClaimProp: "Late evening dim light protects nighttime melatonin release past hour one.",
		},
	})
	env.seedCollection(t, "col_anchors", storage.CollectionKindSelection, "Anchor Show", ep.ID)
	env.rebuildFTS(t)

	resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "sunrise light dopamine evening dim light melatonin",
		"structure":  compose.FAQ,
		"collection": "anchor-show",
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))

	var out dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal(raw, &out))
	assert.Contains(t, out.Text, "[00:00]")
	assert.Contains(t, out.Text, "[04:12]")
	assert.Contains(t, out.Text, "[01:15:30]")
	assert.Contains(t, out.Text, "Episode 42: Full Day Protocol")
	assert.Contains(t, out.Text, "[ref:ep-anchors#")

	seenMS := map[int64]string{}
	for _, st := range out.Statements {
		for _, ev := range st.Evidence {
			require.NotNil(t, ev.StartMS)
			seenMS[*ev.StartMS] = ev.Timestamp
		}
	}
	assert.Equal(t, "[00:00]", seenMS[0])
	assert.Equal(t, "[04:12]", seenMS[252_000])
	assert.Equal(t, "[01:15:30]", seenMS[4_530_000])
}

func TestUS0421_LongTranscriptCitesLatePassages(t *testing.T) {
	env := startUS0421Env(t, nil)
	env.seedEntity(t, "concept/nsdr", "concept", map[string]string{"en": "Non-Sleep Deep Rest"})

	// Build a 120k+ rune multi-hour transcript with 13 timed segments (~10k
	// runes each), placing the target verified claim past rune offset 105,000
	// at timestamp 02:05:30 (7,530,000 ms).
	const lateQuote = "Non-Sleep Deep Rest for twenty minutes restores striatal dopamine reserves after intense focus."
	segs := make([]us0421Segment, 0, 13)
	for i := 0; i < 12; i++ {
		var sb strings.Builder
		for line := 0; utf8.RuneCountInString(sb.String()) < 10_000; line++ {
			fmt.Fprintf(&sb, "Hour broadcast segment %02d line %03d discusses general neuroscience background and laboratory context.\n", i, line)
		}
		startMS := int64(i * 600_000)
		segs = append(segs, us0421Segment{
			Text:    strings.TrimRight(sb.String(), "\n"),
			StartMS: startMS,
			EndMS:   startMS + 590_000,
		})
	}
	segs = append(segs, us0421Segment{
		Text:          lateQuote,
		StartMS:       7_530_000, // 02:05:30
		EndMS:         7_555_000,
		ClaimProp:     "Non-Sleep Deep Rest restores striatal dopamine reserves.",
		ClaimEntities: []string{"concept/nsdr"},
	})

	ep := env.seedEpisode(t, "ep-long-3h", "Three-Hour Deep Dive", "en", segs)
	require.Greater(t, utf8.RuneCountInString(ep.RawContent), 120_000)
	env.seedCollection(t, "col_long", storage.CollectionKindFeed, "Long Form Podcast", ep.ID)
	env.rebuildFTS(t)

	resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "Non-Sleep Deep Rest striatal dopamine",
		"structure":  compose.Answer,
		"collection": "long-form-podcast",
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))

	var out dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal(raw, &out))
	require.NotEmpty(t, out.Statements)

	foundLate := false
	for _, st := range out.Statements {
		for _, ev := range st.Evidence {
			if ev.Quote == lateQuote {
				foundLate = true
				assert.Greater(t, ev.QuoteStart, 100_000, "late quote must sit past offset 100k")
				got, ok := storage.QuoteAt(ep.RawContent, ev.QuoteStart, ev.QuoteEnd)
				require.True(t, ok)
				assert.Equal(t, lateQuote, got)
				require.NotNil(t, ev.StartMS)
				assert.Equal(t, int64(7_530_000), *ev.StartMS)
				assert.Equal(t, "[02:05:30]", ev.Timestamp)
			}
		}
	}
	assert.True(t, foundLate, "expected late-transcript claim to be cited:\n%s", out.Text)
	assert.Contains(t, out.Text, "[02:05:30]")
}

func TestUS0421_ConsolidateRespectsScope(t *testing.T) {
	env := startUS0421Env(t, nil)
	epA := env.seedEpisode(t, "ep-con-a", "Show A Episode", "en", []us0421Segment{
		{Text: "Zone two cardio builds mitochondrial density at conversational pace.", StartMS: 200_000, EndMS: 220_000, ClaimProp: "Zone two cardio builds mitochondrial density."},
	})
	epB := env.seedEpisode(t, "ep-con-b", "Show B Episode", "en", []us0421Segment{
		{Text: "Zone two cardio should be paired with weekly sprint intervals.", StartMS: 400_000, EndMS: 420_000, ClaimProp: "Zone two cardio pairs with sprint intervals."},
	})
	env.seedCollection(t, "col_cardio_a", storage.CollectionKindSelection, "Cardio Show A", epA.ID)
	env.seedCollection(t, "col_cardio_b", storage.CollectionKindSelection, "Cardio Show B", epB.ID)
	env.rebuildFTS(t)

	// Collection scope restricts consolidate strictly to Show A.
	resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/consolidate", map[string]any{
		"query":      "zone two cardio",
		"collection": "cardio-show-a",
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))
	var setA dpkmsclient.ConsolidateResponse
	require.NoError(t, json.Unmarshal(raw, &setA))
	require.Len(t, setA.Statements, 1)
	assert.Equal(t, epA.ID, setA.Statements[0].Evidence[0].ObjectID)
	assert.Equal(t, "[03:20]", setA.Statements[0].Evidence[0].Timestamp)

	// Object scope restricts consolidate strictly to epB.
	resp, raw = doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/consolidate", map[string]any{
		"query":   "zone two cardio",
		"objects": []string{epB.ID},
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))
	var setB dpkmsclient.ConsolidateResponse
	require.NoError(t, json.Unmarshal(raw, &setB))
	require.Len(t, setB.Statements, 1)
	assert.Equal(t, epB.ID, setB.Statements[0].Evidence[0].ObjectID)
	assert.Equal(t, "[06:40]", setB.Statements[0].Evidence[0].Timestamp)
}

func TestUS0421_ExportJSONOffsetsAndTimestamps(t *testing.T) {
	env := startUS0421Env(t, nil)
	ep := env.seedEpisode(t, "ep-json-1", "Episode JSON Export", "en", []us0421Segment{
		{
			Text:      "Cold shower immersion for two minutes elevates norepinephrine markedly.",
			StartMS:   3_665_000, // 01:01:05
			EndMS:     3_685_000,
			ClaimProp: "Cold shower immersion for two minutes elevates norepinephrine.",
		},
	})
	env.seedCollection(t, "col_json", storage.CollectionKindSelection, "Cold Protocol", ep.ID)
	env.rebuildFTS(t)

	client, err := dpkmsclient.New(dpkmsclient.Endpoint{URL: env.URL})
	require.NoError(t, err)
	res, err := client.Compose(ownerCtx(), dpkmsclient.ComposeRequest{
		Query:       "cold shower norepinephrine",
		Structure:   compose.Brief,
		Collections: []string{"cold-protocol"},
	})
	require.NoError(t, err)

	exported, err := json.Marshal(res)
	require.NoError(t, err)

	var decoded struct {
		Statements []struct {
			Evidence []struct {
				ObjectID   string `json:"object_id"`
				ClaimID    string `json:"claim_id"`
				Quote      string `json:"quote"`
				QuoteStart int    `json:"quote_start"`
				QuoteEnd   int    `json:"quote_end"`
				StartMS    *int64 `json:"start_ms"`
				EndMS      *int64 `json:"end_ms"`
				Timestamp  string `json:"timestamp"`
			} `json:"evidence"`
		} `json:"statements"`
	}
	require.NoError(t, json.Unmarshal(exported, &decoded))
	require.NotEmpty(t, decoded.Statements)
	require.NotEmpty(t, decoded.Statements[0].Evidence)

	ev := decoded.Statements[0].Evidence[0]
	assert.Equal(t, ep.ID, ev.ObjectID)
	assert.NotEmpty(t, ev.ClaimID)
	assert.Equal(t, 0, ev.QuoteStart)
	assert.Equal(t, utf8.RuneCountInString(ev.Quote), ev.QuoteEnd)
	require.NotNil(t, ev.StartMS)
	assert.Equal(t, int64(3_665_000), *ev.StartMS)
	require.NotNil(t, ev.EndMS)
	assert.Equal(t, int64(3_685_000), *ev.EndMS)
	assert.Equal(t, "[01:01:05]", ev.Timestamp)
}

func TestUS0421_RESTAndMCPParityForScope(t *testing.T) {
	env := startUS0421Env(t, nil)
	epIn := env.seedEpisode(t, "ep-par-in", "Parity In Episode", "en", []us0421Segment{
		{
			Text:      "Magnesium threonate thirty minutes before bed supports sleep latency.",
			StartMS:   312_000, // 05:12
			EndMS:     330_000,
			ClaimProp: "Magnesium threonate before bed supports sleep latency.",
		},
	})
	epOut := env.seedEpisode(t, "ep-par-out", "Parity Out Episode", "en", []us0421Segment{
		{
			Text:      "Magnesium oxide in the morning does not cross the blood-brain barrier.",
			StartMS:   50_000,
			EndMS:     65_000,
			ClaimProp: "Magnesium oxide does not cross the blood-brain barrier.",
		},
	})
	env.seedCollection(t, "col_parity", storage.CollectionKindSelection, "Sleep Stack", epIn.ID)
	env.rebuildFTS(t)

	// 1. Consolidate parity: REST vs MCP.
	restResp, restRaw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/consolidate", map[string]any{
		"query":      "magnesium sleep latency",
		"collection": "sleep-stack",
		"object":     epIn.ID,
	})
	require.Equal(t, gohttp.StatusOK, restResp.StatusCode, string(restRaw))
	var restCons dpkmsclient.ConsolidateResponse
	require.NoError(t, json.Unmarshal(restRaw, &restCons))

	mcpText, rpcErr := callUS0421MCP(t, env.URL, "consolidate", map[string]any{
		"query":      "magnesium sleep latency",
		"collection": "sleep-stack",
		"object":     epIn.ID,
	})
	require.Nil(t, rpcErr)
	var mcpCons dpkmsclient.ConsolidateResponse
	require.NoError(t, json.Unmarshal([]byte(mcpText), &mcpCons))

	require.Len(t, restCons.Statements, 1)
	require.Len(t, mcpCons.Statements, 1)
	assert.Equal(t, restCons.Statements[0].Evidence[0].ObjectID, mcpCons.Statements[0].Evidence[0].ObjectID)
	assert.Equal(t, "[05:12]", restCons.Statements[0].Evidence[0].Timestamp)
	assert.Equal(t, "[05:12]", mcpCons.Statements[0].Evidence[0].Timestamp)

	// 2. Compose parity: REST vs MCP.
	restCompResp, restCompRaw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "magnesium sleep latency",
		"structure":  compose.Answer,
		"collection": "sleep-stack",
	})
	require.Equal(t, gohttp.StatusOK, restCompResp.StatusCode, string(restCompRaw))
	var restComp dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal(restCompRaw, &restComp))

	mcpCompText, rpcErr := callUS0421MCP(t, env.URL, "compose", map[string]any{
		"about":      "magnesium sleep latency",
		"structure":  compose.Answer,
		"collection": "sleep-stack",
	})
	require.Nil(t, rpcErr)
	var mcpComp dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal([]byte(mcpCompText), &mcpComp))

	assert.Equal(t, restComp.Text, mcpComp.Text)
	assert.Contains(t, mcpComp.Text, "[05:12]")
	assert.NotContains(t, mcpComp.Text, epOut.ID)

	// 3. Out-of-collection object fails loudly on both REST and MCP.
	badResp, _ := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "magnesium",
		"collection": "sleep-stack",
		"objects":    []string{epOut.ID},
	})
	assert.Equal(t, gohttp.StatusBadRequest, badResp.StatusCode)

	_, badRPC := callUS0421MCP(t, env.URL, "compose", map[string]any{
		"about":      "magnesium",
		"collection": "sleep-stack",
		"object":     epOut.ID,
	})
	require.NotNil(t, badRPC, "MCP must reject out-of-collection object loudly")
}

func TestUS0421_EmptyOrNoTranscriptEmptyEvidence(t *testing.T) {
	env := startUS0421Env(t, nil)
	now := nowTrunc()

	// Empty collection.
	env.seedCollection(t, "col_empty", storage.CollectionKindSelection, "Empty Show")

	// Caption-less YouTube episode (no_transcript).
	noCap := &storage.KnowledgeObject{
		ID:          "yt-nocap",
		Type:        "url",
		Status:      storage.ObjectStatusActive,
		RawContent:  "",
		TextContent: "Show notes about morning sunlight without a caption track.",
		Metadata: map[string]any{
			"title":             "Silent Video Without Captions",
			"no_transcript":     true,
			"transcript_status": "no_transcript",
			"transcript_reason": "no_captions",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(t, env.driver.Objects().Create(ownerCtx(), noCap))
	env.seedCollection(t, "col_nocap", storage.CollectionKindFeed, "Captionless Channel", noCap.ID)
	env.rebuildFTS(t)

	for _, colName := range []string{"empty-show", "captionless-channel"} {
		t.Run(colName, func(t *testing.T) {
			callsBefore := env.writer.calls.Load()

			consResp, consRaw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/consolidate", map[string]any{
				"query":      "morning sunlight",
				"collection": colName,
			})
			require.Equal(t, gohttp.StatusOK, consResp.StatusCode, string(consRaw))
			var consOut dpkmsclient.ConsolidateResponse
			require.NoError(t, json.Unmarshal(consRaw, &consOut))
			assert.Empty(t, consOut.Statements)

			compResp, compRaw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
				"query":      "morning sunlight",
				"structure":  compose.Brief,
				"collection": colName,
			})
			require.Equal(t, gohttp.StatusOK, compResp.StatusCode, string(compRaw))
			var compOut dpkmsclient.ComposeResponse
			require.NoError(t, json.Unmarshal(compRaw, &compOut))
			assert.Empty(t, compOut.Statements)
			assert.Contains(t, compOut.Warnings, compose.WarnEmptySet)
			assert.Equal(t, callsBefore, env.writer.calls.Load(), "empty evidence must not call writer or fabricate quotes")
		})
	}
}

func TestUS0421_SupersededTranscriptSkipped(t *testing.T) {
	env := startUS0421Env(t, nil)
	ctx := ownerCtx()
	now := nowTrunc()

	quote := "Breathwork physiological sighs calm autonomic arousal in two cycles."
	nRunes := utf8.RuneCountInString(quote)

	ep := &storage.KnowledgeObject{
		ID:          "ep-superseded",
		Type:        "url",
		Status:      storage.ObjectStatusActive,
		RawContent:  quote,
		TextContent: quote,
		ContentHash: "sha256:ep-superseded",
		Metadata: map[string]any{
			"title":        "Autonomic Calm Episode",
			"doc_language": "en",
			// Stale metadata carries the old timestamp; active graph node must win.
			"transcript_segments": []map[string]any{
				{"start_rune": 0, "end_rune": nRunes, "start_ms": int64(60_000), "end_ms": int64(75_000)},
			},
		},
		Graph:     &storage.ObjectGraph{Stamped: true},
		CreatedAt: now,
		UpdatedAt: now,
	}

	oldNode, err := representation.Emit(ep, representation.Spec{
		Kind:    representation.Transcript,
		Label:   "Segment 1 (v1)",
		Content: quote,
		Anchor:  representation.Anchor{}.WithSpan(60_000, 75_000), // [01:00]
		Extra:   map[string]any{"start_rune": 0, "end_rune": nRunes, "content_hash": "sha256:v1"},
	})
	require.NoError(t, err)

	newNode, err := representation.Emit(ep, representation.Spec{
		Kind:    representation.Transcript,
		Label:   "Segment 1 (v2)",
		Content: quote,
		Anchor:  representation.Anchor{}.WithSpan(425_000, 445_000), // [07:05]
		Extra:   map[string]any{"start_rune": 0, "end_rune": nRunes, "content_hash": "sha256:v2"},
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

	require.NoError(t, env.driver.Objects().Create(ctx, ep))
	env.seedCollection(t, "col_sup", storage.CollectionKindSelection, "Breathwork Show", ep.ID)
	env.rebuildFTS(t)

	stored, err := env.driver.Objects().Get(ctx, ep.ID)
	require.NoError(t, err)

	// representation.Ordered skips the superseded node while the graph retains it for auditability.
	ordered := representation.Ordered(stored.Graph)
	require.Len(t, ordered, 1)
	assert.Equal(t, newNode.ID, ordered[0].ID)
	assert.NotNil(t, stored.Graph.FindNode(oldNode.ID), "prior node must stay auditable in graph")

	resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "physiological sighs autonomic arousal",
		"structure":  compose.Answer,
		"collection": "breathwork-show",
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))

	var out dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal(raw, &out))
	require.Len(t, out.Statements, 1)
	ev := out.Statements[0].Evidence[0]
	require.NotNil(t, ev.StartMS)
	assert.Equal(t, int64(425_000), *ev.StartMS)
	assert.Equal(t, "[07:05]", ev.Timestamp)
	assert.Contains(t, out.Text, "[07:05]")
	assert.NotContains(t, out.Text, "[01:00]")
}

func TestUS0421_CrossLanguageKeepsQuoteLang(t *testing.T) {
	env := startUS0421Env(t, func(prompt string) string {
		if strings.Contains(prompt, "Compare only numbered statements") {
			return "[]"
		}
		return `[{"section":"answer","statement":"Ten minutes of morning light exposure regulates the circadian rhythm.","ids":[1]}]`
	})
	env.seedEntity(t, "concept/circadian", "concept", map[string]string{
		"en": "Circadian Rhythm",
		"fr": "Rythme circadien",
	})

	frQuote := "L'exposition à la lumière matinale pendant dix minutes règle le rythme circadien."
	ep := env.seedEpisode(t, "ep-fr-1", "Épisode Sommeil", "fr", []us0421Segment{
		{
			Text:          frQuote,
			StartMS:       195_000, // 03:15
			EndMS:         215_000,
			ClaimProp:     "L'exposition à la lumière matinale règle le rythme circadien.",
			ClaimEntities: []string{"concept/circadian"},
			Lang:          "fr",
		},
	})
	env.seedCollection(t, "col_fr_sleep", storage.CollectionKindSelection, "Podcast Sommeil", ep.ID)
	env.rebuildFTS(t)

	resp, raw := doUS0421JSON(t, gohttp.MethodPost, env.URL+"/api/v1/compose", map[string]any{
		"query":      "What does the circadian rhythm protocol recommend?",
		"structure":  compose.Answer,
		"language":   "en",
		"collection": "podcast-sommeil",
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))

	var out dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal(raw, &out))
	assert.Equal(t, "en", out.Language)
	require.Len(t, out.Statements, 1)
	assert.Contains(t, out.Statements[0].Text, "Ten minutes of morning light exposure")
	require.Len(t, out.Statements[0].Evidence, 1)

	ev := out.Statements[0].Evidence[0]
	assert.Equal(t, "fr", ev.Lang, "quote language must remain French")
	assert.Equal(t, frQuote, ev.Quote, "quote must stay verbatim in original transcript language")
	gotQuote, ok := storage.QuoteAt(ep.RawContent, ev.QuoteStart, ev.QuoteEnd)
	require.True(t, ok)
	assert.Equal(t, frQuote, gotQuote)
	require.NotNil(t, ev.StartMS)
	assert.Equal(t, int64(195_000), *ev.StartMS)
	assert.Equal(t, "[03:15]", ev.Timestamp)
	assert.Contains(t, out.Text, "## Answer")
	assert.Contains(t, out.Text, "> "+frQuote)
	assert.Contains(t, out.Text, "[03:15]")
}
