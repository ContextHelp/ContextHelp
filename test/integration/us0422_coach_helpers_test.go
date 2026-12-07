package integration

import (
	"context"
	"encoding/json"
	"fmt"
	gohttp "net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/citation"
	"github.com/ideacrafterslabs/ctxt/internal/compose"
	"github.com/ideacrafterslabs/ctxt/internal/dpkmsclient"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	us0422HubermanCol  = "huberman-lab"
	us0422AttiaCol     = "peter-attia-drive"
	us0422SelectionCol = "sleep-stack-selection"
)

var (
	us0422RefRe       = regexp.MustCompile(`^\[ref:[^#\]\s]+#[^\]\s]+\]$`)
	us0422TimestampRe = regexp.MustCompile(`^\[(\d{2}:)?\d{2}:\d{2}\]$`)
)

type coachCitation struct {
	ObjectID   string `json:"object_id"`
	Title      string `json:"title"`
	ClaimID    string `json:"claim_id"`
	Ref        string `json:"ref"`
	Quote      string `json:"quote"`
	QuoteStart int    `json:"quote_start"`
	QuoteEnd   int    `json:"quote_end"`
	StartMS    *int64 `json:"start_ms,omitempty"`
	Timestamp  string `json:"timestamp"`
}

type coachRecommendation struct {
	Section   string          `json:"section"`
	Text      string          `json:"text"`
	Citations []coachCitation `json:"citations"`
}

type coachProtocol struct {
	Goal            string                `json:"goal"`
	Collections     []string              `json:"collections"`
	Recommendations []coachRecommendation `json:"recommendations"`
	EvidenceGaps    []string              `json:"evidence_gaps,omitempty"`
}

type coachCheckIn struct {
	Date   string `json:"date"`
	Prompt string `json:"prompt"`
	Status string `json:"status"`
}

type coachExperiment struct {
	ID              string         `json:"id"`
	Hypothesis      string         `json:"hypothesis"`
	SuccessCriteria string         `json:"success_criteria"`
	Timeframe       string         `json:"timeframe"`
	Status          string         `json:"status"`
	Citations       []string       `json:"citations"`
	CheckIns        []coachCheckIn `json:"check_ins"`
}

type coachExternalHandoff struct {
	Goal        string            `json:"goal"`
	Experiments []coachExperiment `json:"experiments"`
}

type us0422ComposeWire struct {
	Selection struct {
		Structure string `json:"structure"`
	} `json:"selection"`
	Statements []struct {
		Section  string `json:"section"`
		Text     string `json:"text"`
		Evidence []struct {
			ObjectID   string `json:"object_id"`
			ClaimID    string `json:"claim_id"`
			Title      string `json:"title"`
			Quote      string `json:"quote"`
			QuoteStart int    `json:"quote_start"`
			QuoteEnd   int    `json:"quote_end"`
			StartMS    *int64 `json:"start_ms"`
			EndMS      *int64 `json:"end_ms"`
			Timestamp  string `json:"timestamp"`
		} `json:"evidence"`
	} `json:"statements"`
}

func us0422NewClient(t *testing.T, baseURL string) *dpkmsclient.Client {
	t.Helper()
	client, err := dpkmsclient.New(dpkmsclient.Endpoint{URL: baseURL})
	require.NoError(t, err)
	return client
}

func us0422SynthesizeProtocol(goal string, collections []string, res *dpkmsclient.ComposeResponse) coachProtocol {
	proto := coachProtocol{
		Goal:        goal,
		Collections: append([]string(nil), collections...),
	}
	if res == nil || len(res.Statements) == 0 || slices.Contains(res.Warnings, compose.WarnEmptySet) {
		proto.EvidenceGaps = append(proto.EvidenceGaps,
			fmt.Sprintf("evidence gap: zero verified statements for %q; refusing to emit uncited advice", goal))
		return proto
	}
	for _, st := range res.Statements {
		var cits []coachCitation
		for _, ev := range st.Evidence {
			if ev.ObjectID == "" || ev.Title == "" || ev.Quote == "" || ev.Timestamp == "" {
				continue
			}
			cits = append(cits, coachCitation{
				ObjectID:   ev.ObjectID,
				Title:      ev.Title,
				ClaimID:    ev.ClaimID,
				Ref:        citation.Marker(ev.ObjectID, ev.ClaimID),
				Quote:      ev.Quote,
				QuoteStart: ev.QuoteStart,
				QuoteEnd:   ev.QuoteEnd,
				StartMS:    ev.StartMS,
				Timestamp:  ev.Timestamp,
			})
		}
		if len(cits) == 0 {
			continue
		}
		proto.Recommendations = append(proto.Recommendations, coachRecommendation{
			Section:   st.Section,
			Text:      st.Text,
			Citations: cits,
		})
	}
	if len(proto.Recommendations) == 0 {
		proto.EvidenceGaps = append(proto.EvidenceGaps,
			fmt.Sprintf("evidence gap: zero cited recommendations for %q; refusing to emit uncited advice", goal))
	}
	return proto
}

func us0422BuildExternalHandoff(goal string, proto coachProtocol) coachExternalHandoff {
	handoff := coachExternalHandoff{Goal: goal}
	for i, rec := range proto.Recommendations {
		refs := make([]string, 0, len(rec.Citations))
		for _, c := range rec.Citations {
			refs = append(refs, fmt.Sprintf("%s %s", c.Ref, c.Timestamp))
		}
		handoff.Experiments = append(handoff.Experiments, coachExperiment{
			ID:              fmt.Sprintf("exp-%02d", i+1),
			Hypothesis:      fmt.Sprintf("Applying %q improves measurable progress toward %q.", rec.Text, goal),
			SuccessCriteria: "Completed >= 5 of 7 days with subjective sleep latency under 20 minutes",
			Timeframe:       "2026-12-08 to 2026-12-22 (14 days)",
			Status:          "planned",
			Citations:       refs,
			CheckIns: []coachCheckIn{
				{Date: "2026-12-15", Prompt: "Review adherence and latency log at midpoint", Status: "scheduled_external"},
				{Date: "2026-12-22", Prompt: "Evaluate 14-day outcome and keep or adjust protocol", Status: "scheduled_external"},
			},
		})
	}
	return handoff
}

func us0422WriteExternalHandoff(t *testing.T, dir string, handoff coachExternalHandoff) (string, string) {
	t.Helper()
	jsonPath := filepath.Join(dir, "experiments.json")
	raw, err := json.MarshalIndent(handoff, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(jsonPath, raw, 0o600))

	var md strings.Builder
	fmt.Fprintf(&md, "# Coaching Check-Ins: %s\n\n", handoff.Goal)
	for _, exp := range handoff.Experiments {
		fmt.Fprintf(&md, "## %s (%s)\n", exp.ID, exp.Status)
		fmt.Fprintf(&md, "- Hypothesis: %s\n", exp.Hypothesis)
		fmt.Fprintf(&md, "- Success criteria: %s\n", exp.SuccessCriteria)
		fmt.Fprintf(&md, "- Timeframe: %s\n", exp.Timeframe)
		fmt.Fprintf(&md, "- Citations: %s\n", strings.Join(exp.Citations, ", "))
		for _, ci := range exp.CheckIns {
			fmt.Fprintf(&md, "- [ ] %s: %s\n", ci.Date, ci.Prompt)
		}
		md.WriteByte('\n')
	}
	mdPath := filepath.Join(dir, "checkins.md")
	require.NoError(t, os.WriteFile(mdPath, []byte(md.String()), 0o600))
	return jsonPath, mdPath
}

func us0422SeedSleepCorpus(t *testing.T, env *us0421Env) (*storage.KnowledgeObject, *storage.KnowledgeObject, *storage.KnowledgeObject) {
	t.Helper()
	env.seedEntity(t, "concept/sleep-protocol", "concept", map[string]string{"en": "Sleep Onset Protocol"})

	epLight := env.seedEpisode(t, "ep-coach-light", "Episode 101: Morning Sunlight and Sleep Onset", "en", []us0421Segment{
		{
			Text:          "View outdoor morning sunlight within thirty minutes of waking for ten minutes to anchor sleep onset.",
			StartMS:       252_000, // 04:12
			EndMS:         270_000,
			ClaimProp:     "View outdoor morning sunlight within thirty minutes of waking for ten minutes to anchor sleep onset.",
			ClaimEntities: []string{"concept/sleep-protocol"},
		},
	})
	epCaffeine := env.seedEpisode(t, "ep-coach-caffeine", "Episode 102: Caffeine Cutoff and Adenosine", "en", []us0421Segment{
		{
			Text:          "Avoid caffeine within ten hours of bedtime to protect deep slow-wave sleep onset latency.",
			StartMS:       4_530_000, // 01:15:30
			EndMS:         4_555_000,
			ClaimProp:     "Avoid caffeine within ten hours of bedtime to protect deep slow-wave sleep onset latency.",
			ClaimEntities: []string{"concept/sleep-protocol"},
		},
	})
	epOutside := env.seedEpisode(t, "ep-coach-outside", "Unrelated Show: Late Night Espresso", "en", []us0421Segment{
		{
			Text:          "Drink double espresso right before sleep onset for an unrelated joke experiment.",
			StartMS:       30_000,
			EndMS:         45_000,
			ClaimProp:     "Drink double espresso right before sleep onset.",
			ClaimEntities: []string{"concept/sleep-protocol"},
		},
	})

	env.seedCollection(t, "col_coach_huberman", storage.CollectionKindFeed, "Huberman Lab", epLight.ID, epCaffeine.ID)
	env.seedCollection(t, "col_coach_outside", storage.CollectionKindFeed, "Unrelated Show", epOutside.ID)
	env.rebuildFTS(t)
	return epLight, epCaffeine, epOutside
}

func us0422SeedMultiShowCorpus(t *testing.T, env *us0421Env) (*storage.KnowledgeObject, *storage.KnowledgeObject, *storage.KnowledgeObject) {
	t.Helper()
	env.seedEntity(t, "concept/recovery-sleep", "concept", map[string]string{"en": "Recovery Sleep"})

	epHub := env.seedEpisode(t, "ep-multi-hub", "Huberman Ep 12: Light Anchor", "en", []us0421Segment{
		{
			Text:          "Morning outdoor sunlight sets the recovery sleep circadian clock within thirty minutes of waking.",
			StartMS:       130_000, // 02:10
			EndMS:         150_000,
			ClaimProp:     "Morning outdoor sunlight sets the recovery sleep circadian clock.",
			ClaimEntities: []string{"concept/recovery-sleep"},
		},
	})
	epAttia := env.seedEpisode(t, "ep-multi-attia", "Attia Ep 88: Zone Two Recovery", "en", []us0421Segment{
		{
			Text:          "Finish vigorous exercise three hours before bedtime to lower resting heart rate for recovery sleep.",
			StartMS:       4_125_000, // 01:08:45
			EndMS:         4_148_000,
			ClaimProp:     "Finish vigorous exercise three hours before bedtime for recovery sleep.",
			ClaimEntities: []string{"concept/recovery-sleep"},
		},
	})
	epOutside := env.seedEpisode(t, "ep-multi-out", "Outside Show Ep 99", "en", []us0421Segment{
		{
			Text:          "Midnight sprints before recovery sleep elevate adrenaline dramatically.",
			StartMS:       55_000, // 00:55
			EndMS:         70_000,
			ClaimProp:     "Midnight sprints before recovery sleep elevate adrenaline.",
			ClaimEntities: []string{"concept/recovery-sleep"},
		},
	})

	env.seedCollection(t, "col_multi_hub", storage.CollectionKindFeed, "Huberman Lab", epHub.ID)
	env.seedCollection(t, "col_multi_attia", storage.CollectionKindFeed, "Peter Attia Drive", epAttia.ID)
	env.seedCollection(t, "col_multi_sel", storage.CollectionKindSelection, "Sleep Stack Selection", epHub.ID, epAttia.ID)
	env.seedCollection(t, "col_multi_out", storage.CollectionKindFeed, "Outside Show", epOutside.ID)
	env.rebuildFTS(t)
	return epHub, epAttia, epOutside
}

func us0422SeedCaptionlessChannel(t *testing.T, env *us0421Env) {
	t.Helper()
	now := nowTrunc()
	noCap := &storage.KnowledgeObject{
		ID:          "yt-coach-nocap",
		Type:        "url",
		Status:      storage.ObjectStatusActive,
		TextContent: "Show notes mentioning morning sunlight without captions.",
		Metadata: map[string]any{
			"title":             "Captionless Sleep Talk",
			"no_transcript":     true,
			"transcript_status": "no_transcript",
			"transcript_reason": "no_captions",
		},
		CreatedAt: now,
		UpdatedAt: now,
	}
	require.NoError(t, env.driver.Objects().Create(ownerCtx(), noCap))
	env.seedCollection(t, "col_coach_nocap", storage.CollectionKindFeed, "Captionless Channel", noCap.ID)
	env.rebuildFTS(t)
}

func us0422VerifyCitationAgainstObject(t *testing.T, c coachCitation, obj *storage.KnowledgeObject) {
	t.Helper()
	assert.Equal(t, obj.ID, c.ObjectID)
	assert.NotEmpty(t, c.Title)
	assert.NotEmpty(t, c.ClaimID)
	assert.Regexp(t, us0422RefRe, c.Ref)
	assert.Regexp(t, us0422TimestampRe, c.Timestamp)
	require.NotNil(t, c.StartMS)

	gotQuote, ok := storage.QuoteAt(obj.RawContent, c.QuoteStart, c.QuoteEnd)
	require.True(t, ok, "offsets [%d,%d) must index RawContent of %s", c.QuoteStart, c.QuoteEnd, obj.ID)
	assert.Equal(t, c.Quote, gotQuote)

	cl := storage.Claim{Quote: c.Quote, QuoteStart: c.QuoteStart, QuoteEnd: c.QuoteEnd}
	assert.True(t, cl.Verify(obj.RawContent), "Claim.Verify must hold for %s", c.Ref)
}

func us0422AssertZeroJobsAndReminders(ctx context.Context, t *testing.T, driver storage.StorageDriver) {
	t.Helper()
	jobsList, totalJobs, err := driver.Jobs().List(ctx, storage.JobFilter{Limit: 100})
	require.NoError(t, err)
	assert.Empty(t, jobsList, "coaching must schedule zero daemon background jobs")
	assert.Zero(t, totalJobs)

	remList, totalRem, err := driver.Reminders().List(ctx, false)
	require.NoError(t, err)
	assert.Empty(t, remList, "coaching must create zero system reminders/notifications")
	assert.Zero(t, totalRem)

	objRem, err := driver.Objects().ListPendingReminders(ctx)
	require.NoError(t, err)
	assert.Empty(t, objRem, "coaching must set zero object reminders")
}

func us0422CallMCPToolsList(t *testing.T, baseURL string) []string {
	t.Helper()
	resp, raw := doUS0421JSON(t, gohttp.MethodPost, baseURL+"/api/v1/mcp/", map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	})
	require.Equal(t, gohttp.StatusOK, resp.StatusCode, string(raw))
	var rpc struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(raw, &rpc))
	names := make([]string, 0, len(rpc.Result.Tools))
	for _, tool := range rpc.Result.Tools {
		names = append(names, tool.Name)
	}
	return names
}
