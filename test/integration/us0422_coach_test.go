package integration

import (
	"encoding/json"
	gohttp "net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestUS0422_SkillCatalogValidNoBinaryVerbs(t *testing.T) {
	root := us0422RepoRoot(t)
	us0422ValidateCatalogSchema(t, root)

	rawSkill, err := os.ReadFile(filepath.Join(root, "skills", "coach", "SKILL.md"))
	require.NoError(t, err)
	skillText := string(rawSkill)

	meta := us0422ParseSkillFrontmatter(t, skillText)
	assert.Equal(t, "coach", meta["name"])
	desc, ok := meta["description"].(string)
	require.True(t, ok)
	assert.NotEmpty(t, strings.TrimSpace(desc))
	assert.NotContains(t, desc, "\n")

	for idx, line := range strings.Split(strings.ReplaceAll(skillText, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "|") {
			assert.LessOrEqual(t, len(line), 256, "SKILL.md table line %d exceeds 256 chars", idx+1)
			continue
		}
		assert.LessOrEqual(t, len(line), 100, "SKILL.md prose line %d exceeds 100 chars: %s", idx+1, line)
	}
	assert.Empty(t, us0422InternalIDRe.FindString(skillText), "SKILL.md must contain zero internal IDs or paths")
	for _, banned := range []string{"ctxt coach", "ctxt ask", "ctxt compose plan"} {
		assert.NotContains(t, skillText, banned)
	}

	us0422AssertNoBinaryCoachVerbs(t, root)
	us0422AssertNoDerivedTypesSilo(t, root)
	env := startUS0421Env(t, nil)
	us0422AssertZeroCoachTables(ownerCtx(), t, env.driver)
}

func TestUS0422_SkillDrivesScopedComposeJSON(t *testing.T) {
	env := startUS0421Env(t, nil)
	epLight, epCaffeine, epOutside := us0422SeedSleepCorpus(t, env)
	client := us0422NewClient(t, env.URL)

	cases := []struct {
		name      string
		structure string
		query     string
	}{
		{name: "faq", structure: compose.FAQ, query: "sleep onset morning sunlight"},
		{name: "brief", structure: compose.Brief, query: "sleep onset morning sunlight caffeine cutoff protocol"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := client.Compose(ownerCtx(), dpkmsclient.ComposeRequest{
				Query:       tc.query,
				Structure:   tc.structure,
				Collections: []string{us0422HubermanCol},
			})
			require.NoError(t, err)

			exported, err := json.Marshal(res)
			require.NoError(t, err)
			assert.NotContains(t, string(exported), epOutside.ID, "outside show must not leak into compose JSON")

			var decoded us0422ComposeWire
			require.NoError(t, json.Unmarshal(exported, &decoded))
			assert.Equal(t, tc.structure, decoded.Selection.Structure)
			require.NotEmpty(t, decoded.Statements)

			for _, st := range decoded.Statements {
				require.NotEmpty(t, st.Evidence)
				for _, ev := range st.Evidence {
					assert.True(t, ev.ObjectID == epLight.ID || ev.ObjectID == epCaffeine.ID, "unexpected object %q", ev.ObjectID)
					assert.NotEmpty(t, ev.ClaimID)
					assert.NotEmpty(t, ev.Title)
					assert.NotEmpty(t, ev.Quote)
					assert.Greater(t, ev.QuoteEnd, ev.QuoteStart)
					require.NotNil(t, ev.StartMS)
					require.NotNil(t, ev.EndMS)
					assert.Regexp(t, us0422TimestampRe, ev.Timestamp)
				}
			}
		})
	}
}

func TestUS0422_RecommendationsCiteQuoteTimestamp(t *testing.T) {
	env := startUS0421Env(t, nil)
	env.seedEntity(t, "concept/circadian-anchors", "concept", map[string]string{"en": "Circadian Anchors"})

	ep := env.seedEpisode(t, "ep-coach-anchors", "Episode 42: Full Day Circadian Anchors", "en", []us0421Segment{
		{
			Text:    "Introductory résumé notes — welcome to episode forty two.",
			StartMS: 0,
			EndMS:   20_000,
		},
		{
			Text:          "Step outside for ten minutes of direct sunrise light to anchor morning circadian cortisol.",
			StartMS:       252_000, // 04:12
			EndMS:         270_000,
			ClaimProp:     "Step outside for ten minutes of direct sunrise light to anchor morning circadian cortisol.",
			ClaimEntities: []string{"concept/circadian-anchors"},
		},
		{
			Text:          "Dim overhead lights two hours before bed to preserve circadian melatonin onset.",
			StartMS:       4_530_000, // 01:15:30
			EndMS:         4_555_000,
			ClaimProp:     "Dim overhead lights two hours before bed to preserve circadian melatonin onset.",
			ClaimEntities: []string{"concept/circadian-anchors"},
		},
	})
	env.seedCollection(t, "col_coach_anchors", storage.CollectionKindFeed, "Circadian Lab", ep.ID)
	env.rebuildFTS(t)

	client := us0422NewClient(t, env.URL)
	res, err := client.Compose(ownerCtx(), dpkmsclient.ComposeRequest{
		Query:       "circadian anchors sunrise light and evening melatonin protocol",
		Structure:   compose.Brief,
		Collections: []string{"circadian-lab"},
	})
	require.NoError(t, err)

	proto := us0422SynthesizeProtocol("stabilize circadian rhythm", []string{"circadian-lab"}, res)
	assert.Empty(t, proto.EvidenceGaps)
	require.GreaterOrEqual(t, len(proto.Recommendations), 2)

	seenTimestamps := map[string]bool{}
	for _, rec := range proto.Recommendations {
		require.NotEmpty(t, rec.Citations, "every recommendation must carry at least one verified citation")
		for _, cit := range rec.Citations {
			us0422VerifyCitationAgainstObject(t, cit, ep)
			assert.Equal(t, "Episode 42: Full Day Circadian Anchors", cit.Title)
			assert.Greater(t, cit.QuoteStart, 0, "quote offset must account for multi-byte UTF-8 intro")
			seenTimestamps[cit.Timestamp] = true
		}
	}
	assert.True(t, seenTimestamps["[04:12]"], "expected [MM:SS] anchor [04:12]")
	assert.True(t, seenTimestamps["[01:15:30]"], "expected [HH:MM:SS] anchor [01:15:30]")
}

func TestUS0422_EmptyEvidenceSurfacesGap(t *testing.T) {
	env := startUS0421Env(t, nil)
	us0422SeedSleepCorpus(t, env)
	us0422SeedCaptionlessChannel(t, env)

	client := us0422NewClient(t, env.URL)
	cases := []struct {
		name       string
		collection string
		query      string
	}{
		{name: "unindexed_subquestion", collection: us0422HubermanCol, query: "hyperbaric oxygen chamber altitude acclimatization"},
		{name: "captionless_channel", collection: "captionless-channel", query: "morning sunlight"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			callsBefore := env.writer.calls.Load()
			res, err := client.Compose(ownerCtx(), dpkmsclient.ComposeRequest{
				Query:       tc.query,
				Structure:   compose.Brief,
				Collections: []string{tc.collection},
			})
			require.NoError(t, err)
			assert.Empty(t, res.Statements)
			assert.Contains(t, res.Warnings, compose.WarnEmptySet)
			assert.Equal(t, callsBefore, env.writer.calls.Load(), "zero-evidence query must not call writer")

			proto := us0422SynthesizeProtocol(tc.query, []string{tc.collection}, res)
			assert.Empty(t, proto.Recommendations, "must emit zero fabricated recommendations")
			require.Len(t, proto.EvidenceGaps, 1)
			assert.Contains(t, proto.EvidenceGaps[0], "evidence gap")
			assert.Contains(t, proto.EvidenceGaps[0], "refusing to emit uncited advice")
		})
	}
}

func TestUS0422_MultiShowSynthesisProvenance(t *testing.T) {
	env := startUS0421Env(t, nil)
	epHub, epAttia, epOutside := us0422SeedMultiShowCorpus(t, env)
	client := us0422NewClient(t, env.URL)

	modes := []struct {
		name        string
		collections []string
	}{
		{name: "named_collections", collections: []string{us0422HubermanCol, us0422AttiaCol}},
		{name: "selection_collection", collections: []string{us0422SelectionCol}},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			res, err := client.Compose(ownerCtx(), dpkmsclient.ComposeRequest{
				Query:       "recovery sleep sunlight and exercise timing protocol",
				Structure:   compose.Brief,
				Collections: mode.collections,
			})
			require.NoError(t, err)

			proto := us0422SynthesizeProtocol("recovery sleep protocol", mode.collections, res)
			assert.Empty(t, proto.EvidenceGaps)
			require.GreaterOrEqual(t, len(proto.Recommendations), 2)

			seen := map[string]bool{}
			for _, rec := range proto.Recommendations {
				for _, cit := range rec.Citations {
					assert.NotEqual(t, epOutside.ID, cit.ObjectID, "outside show must not leak")
					switch cit.ObjectID {
					case epHub.ID:
						assert.Equal(t, "Huberman Ep 12: Light Anchor", cit.Title)
						assert.Equal(t, "[02:10]", cit.Timestamp)
						us0422VerifyCitationAgainstObject(t, cit, epHub)
					case epAttia.ID:
						assert.Equal(t, "Attia Ep 88: Zone Two Recovery", cit.Title)
						assert.Equal(t, "[01:08:45]", cit.Timestamp)
						us0422VerifyCitationAgainstObject(t, cit, epAttia)
					default:
						t.Fatalf("unexpected cited object %q", cit.ObjectID)
					}
					seen[cit.ObjectID] = true
				}
			}
			assert.True(t, seen[epHub.ID], "expected Huberman episode cited")
			assert.True(t, seen[epAttia.ID], "expected Attia episode cited")
		})
	}
}

func TestUS0422_ExperimentCheckinExternalHandoff(t *testing.T) {
	ctx := ownerCtx()
	env := startUS0421Env(t, nil)
	us0422SeedSleepCorpus(t, env)

	beforeCounts, err := env.driver.Objects().CountByType(ctx)
	require.NoError(t, err)

	client := us0422NewClient(t, env.URL)
	res, err := client.Compose(ctx, dpkmsclient.ComposeRequest{
		Query:       "sleep onset sunlight and caffeine cutoff protocol",
		Structure:   compose.Brief,
		Collections: []string{us0422HubermanCol},
	})
	require.NoError(t, err)

	proto := us0422SynthesizeProtocol("improve sleep onset", []string{us0422HubermanCol}, res)
	require.NotEmpty(t, proto.Recommendations)

	jsonPath, mdPath := us0422WriteExternalHandoff(t, t.TempDir(), us0422BuildExternalHandoff(proto.Goal, proto))

	rawJSON, err := os.ReadFile(jsonPath)
	require.NoError(t, err)
	var decoded coachExternalHandoff
	require.NoError(t, json.Unmarshal(rawJSON, &decoded))
	require.Len(t, decoded.Experiments, len(proto.Recommendations))

	for _, exp := range decoded.Experiments {
		assert.NotEmpty(t, exp.Hypothesis)
		assert.NotEmpty(t, exp.SuccessCriteria)
		assert.NotEmpty(t, exp.Timeframe)
		assert.Equal(t, "planned", exp.Status)
		require.NotEmpty(t, exp.Citations)
		for _, ref := range exp.Citations {
			assert.Contains(t, ref, "[ref:ep-coach-")
		}
		require.GreaterOrEqual(t, len(exp.CheckIns), 2)
		assert.Equal(t, "2026-12-15", exp.CheckIns[0].Date)
	}

	rawMD, err := os.ReadFile(mdPath)
	require.NoError(t, err)
	assert.Contains(t, string(rawMD), "- [ ] 2026-12-15:")
	assert.Contains(t, string(rawMD), "[ref:ep-coach-")

	afterCounts, err := env.driver.Objects().CountByType(ctx)
	require.NoError(t, err)
	assert.Equal(t, beforeCounts, afterCounts, "coaching handoff must write zero objects to dpkms")
	for _, forbiddenType := range []string{"protocol", "experiment", "checkin", "coach"} {
		assert.Zero(t, afterCounts[forbiddenType], "unexpected custom object type %q in dpkms", forbiddenType)
	}
}

func TestUS0422_SkillUsesPublicCLIOrMCPOnly(t *testing.T) {
	root := us0422RepoRoot(t)
	rawSkill, err := os.ReadFile(filepath.Join(root, "skills", "coach", "SKILL.md"))
	require.NoError(t, err)
	skillText := string(rawSkill)

	for _, required := range []string{
		"ctxt collection show", "ctxt feed list", "ctxt compose faq", "ctxt compose brief",
		"--export json", "--format json", "compose", "consolidate",
	} {
		assert.Contains(t, skillText, required)
	}
	for _, forbidden := range []string{
		"/internal/", "/debug/", "/admin/", "sqlite3", ".db",
		"SELECT ", "INSERT ", "PRAGMA ", "ctxt coach", "ctxt ask", "ctxt compose plan",
	} {
		assert.NotContains(t, skillText, forbidden)
	}

	env := startUS0421Env(t, nil)
	_, _, epOutside := us0422SeedSleepCorpus(t, env)

	tools := us0422CallMCPToolsList(t, env.URL)
	assert.Contains(t, tools, "compose")
	assert.Contains(t, tools, "consolidate")

	query := "sleep onset morning sunlight caffeine cutoff"
	restRes, err := us0422NewClient(t, env.URL).Compose(ownerCtx(), dpkmsclient.ComposeRequest{
		Query:       query,
		Structure:   compose.Brief,
		Collections: []string{us0422HubermanCol},
	})
	require.NoError(t, err)

	mcpText, rpcErr := callUS0421MCP(t, env.URL, "compose", map[string]any{
		"about":      query,
		"structure":  compose.Brief,
		"collection": us0422HubermanCol,
	})
	require.Nil(t, rpcErr)
	var mcpRes dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal([]byte(mcpText), &mcpRes))
	assert.Equal(t, restRes.Text, mcpRes.Text)
	assert.Equal(t, len(restRes.Statements), len(mcpRes.Statements))
	assert.NotContains(t, mcpRes.Text, epOutside.ID)

	consText, rpcErr := callUS0421MCP(t, env.URL, "consolidate", map[string]any{
		"query":      query,
		"collection": us0422HubermanCol,
	})
	require.Nil(t, rpcErr)
	var mcpCons dpkmsclient.ConsolidateResponse
	require.NoError(t, json.Unmarshal([]byte(consText), &mcpCons))
	require.NotEmpty(t, mcpCons.Statements)
	for _, st := range mcpCons.Statements {
		for _, ev := range st.Evidence {
			assert.NotEqual(t, epOutside.ID, ev.ObjectID)
			assert.Regexp(t, us0422TimestampRe, ev.Timestamp)
		}
	}
}

func TestUS0422_NothingScheduledOrNotified(t *testing.T) {
	ctx := ownerCtx()
	env := startUS0421Env(t, nil)
	us0422SeedSleepCorpus(t, env)
	us0422AssertZeroJobsAndReminders(ctx, t, env.driver)

	client := us0422NewClient(t, env.URL)
	_, err := client.ListCollections(ctx, dpkmsclient.CollectionQuery{})
	require.NoError(t, err)
	_, err = client.Compose(ctx, dpkmsclient.ComposeRequest{
		Query:       "sleep onset light exposure",
		Structure:   compose.FAQ,
		Collections: []string{us0422HubermanCol},
	})
	require.NoError(t, err)
	briefRes, err := client.Compose(ctx, dpkmsclient.ComposeRequest{
		Query:       "sleep onset morning sunlight caffeine cutoff",
		Structure:   compose.Brief,
		Collections: []string{us0422HubermanCol},
	})
	require.NoError(t, err)
	_, rpcErr := callUS0421MCP(t, env.URL, "compose", map[string]any{
		"about":      "sleep onset morning sunlight",
		"structure":  compose.Brief,
		"collection": us0422HubermanCol,
	})
	require.Nil(t, rpcErr)

	proto := us0422SynthesizeProtocol("improve sleep onset", []string{us0422HubermanCol}, briefRes)
	us0422WriteExternalHandoff(t, t.TempDir(), us0422BuildExternalHandoff(proto.Goal, proto))
	us0422AssertZeroJobsAndReminders(ctx, t, env.driver)
}

func TestUS0422_EndToEndGoalToCitedProtocol(t *testing.T) {
	ctx := ownerCtx()
	env := startUS0421Env(t, nil)
	epLight, epCaffeine, epOutside := us0422SeedSleepCorpus(t, env)
	objsByID := map[string]*storage.KnowledgeObject{epLight.ID: epLight, epCaffeine.ID: epCaffeine}

	beforeCounts, err := env.driver.Objects().CountByType(ctx)
	require.NoError(t, err)
	client := us0422NewClient(t, env.URL)

	// Stage 1: Confirm corpus via feeds and collection inspection.
	feedResp, feedRaw := doUS0421JSON(t, gohttp.MethodGet, env.URL+"/api/v1/feeds", nil)
	require.Equal(t, gohttp.StatusOK, feedResp.StatusCode, string(feedRaw))
	var feedList struct {
		Feeds []storage.Feed `json:"feeds"`
	}
	require.NoError(t, json.Unmarshal(feedRaw, &feedList))
	require.NotEmpty(t, feedList.Feeds)

	cols, err := client.ListCollections(ctx, dpkmsclient.CollectionQuery{})
	require.NoError(t, err)
	var targetColID string
	for _, col := range cols {
		if col.Name == "Huberman Lab" {
			targetColID = col.ID
			break
		}
	}
	require.NotEmpty(t, targetColID)
	detail, err := client.GetCollection(ctx, targetColID)
	require.NoError(t, err)
	require.Len(t, detail.Items, 2)

	// Stage 2: Goal interview grounded via scoped compose FAQ (--export json).
	faqRes, err := client.Compose(ctx, dpkmsclient.ComposeRequest{
		Query:       "improve sleep onset latency",
		Structure:   compose.FAQ,
		Collections: []string{us0422HubermanCol},
	})
	require.NoError(t, err)
	assert.Equal(t, compose.FAQ, faqRes.Selection.Structure)
	require.NotEmpty(t, faqRes.Statements)

	// Stage 3: Synthesize cited protocol via scoped compose brief (--export json).
	briefRes, err := client.Compose(ctx, dpkmsclient.ComposeRequest{
		Query:       "improve sleep onset latency with morning sunlight and caffeine cutoff protocol",
		Structure:   compose.Brief,
		Collections: []string{us0422HubermanCol},
	})
	require.NoError(t, err)
	exportedBrief, err := json.Marshal(briefRes)
	require.NoError(t, err)
	var roundTripped dpkmsclient.ComposeResponse
	require.NoError(t, json.Unmarshal(exportedBrief, &roundTripped))

	proto := us0422SynthesizeProtocol("fall asleep within 20 minutes", []string{us0422HubermanCol}, &roundTripped)
	assert.Empty(t, proto.EvidenceGaps)
	require.GreaterOrEqual(t, len(proto.Recommendations), 2)

	citedEpisodes := map[string]bool{}
	for _, rec := range proto.Recommendations {
		require.NotEmpty(t, rec.Citations)
		for _, cit := range rec.Citations {
			assert.NotEqual(t, epOutside.ID, cit.ObjectID)
			epObj, exists := objsByID[cit.ObjectID]
			require.True(t, exists, "cited object %q must belong to target collection", cit.ObjectID)
			us0422VerifyCitationAgainstObject(t, cit, epObj)
			citedEpisodes[cit.ObjectID] = true
		}
	}
	assert.True(t, citedEpisodes[epLight.ID])
	assert.True(t, citedEpisodes[epCaffeine.ID])

	// Stage 4: External task handoff with zero dpkms side effects.
	jsonPath, mdPath := us0422WriteExternalHandoff(t, t.TempDir(), us0422BuildExternalHandoff(proto.Goal, proto))
	rawHandoff, err := os.ReadFile(jsonPath)
	require.NoError(t, err)
	for _, want := range []string{"[ref:ep-coach-light#", "[ref:ep-coach-caffeine#", "[04:12]", "[01:15:30]"} {
		assert.Contains(t, string(rawHandoff), want)
	}
	rawNotes, err := os.ReadFile(mdPath)
	require.NoError(t, err)
	assert.Contains(t, string(rawNotes), "2026-12-15")
	assert.Contains(t, string(rawNotes), "2026-12-22")

	afterCounts, err := env.driver.Objects().CountByType(ctx)
	require.NoError(t, err)
	assert.Equal(t, beforeCounts, afterCounts)
	us0422AssertZeroJobsAndReminders(ctx, t, env.driver)
}
