package builtins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	longPipeEarlyEn       = "The government announced that the visit to Ecole Polytechnique will take place for the teams that need these agreements, as part of the engineering program that we prepared together."
	longPipeLateFr        = "Le gouvernement a annoncé que la visite à l'École Polytechnique aura lieu pour les équipes qui ont besoin de ces accords, dans le cadre du projet que nous avons préparé ensemble."
	longPipeLateEntity    = "During the closing session, Helios Foundry confirmed that its propulsion engineers completed the validation milestones ahead of schedule."
	longPipeLateQuote     = "Helios Foundry delivered the final orbital relay module in 2026 after forty months of testing."
	longPipeLateProp      = "Helios Foundry delivered the final orbital relay module in 2026."
	longPipeEcoleSlug     = "org/ecole-polytechnique"
	longPipeEcoleURI      = "ctxt://entity/org/ecole-polytechnique"
	longPipeHeliosSlug    = "org/helios-foundry"
	longPipeHeliosURI     = "ctxt://entity/org/helios-foundry"
	longPipeLateThreshold = 105_000
)

type longTranscriptFixture struct {
	fullText string
	segments []providers.TranscriptSegment
	vtt      string
}

// makeLongTranscriptFixture constructs a ~150,000-rune transcript partitioned
// into 12 cues/segments (~12.5k runes each) with:
//   - "Ecole Polytechnique" in English in segment 0,
//   - "Helios Foundry", French "École Polytechnique", and longPipeLateQuote
//     placed strictly past rune offset 105,000 (in segment 9).
func makeLongTranscriptFixture(t *testing.T) longTranscriptFixture {
	t.Helper()
	const numSegs = 12
	segTexts := make([]string, numSegs)
	for s := 0; s < numSegs; s++ {
		var b strings.Builder
		if s == 0 {
			b.WriteString(longPipeEarlyEn)
			b.WriteString("\n")
		}
		if s == 9 {
			b.WriteString(longPipeLateEntity)
			b.WriteString("\n")
			b.WriteString(longPipeLateFr)
			b.WriteString("\n")
			b.WriteString(longPipeLateQuote)
			b.WriteString("\n")
		}
		for line := 0; utf8.RuneCountInString(b.String()) < 12_600; line++ {
			fmt.Fprintf(&b, "Episode segment %02d line %03d covers operational engineering notes and telemetry checkpoints across the multi-hour broadcast.\n", s, line)
		}
		segTexts[s] = strings.TrimRight(b.String(), "\n")
	}

	fullText := strings.Join(segTexts, "\n")
	if n := utf8.RuneCountInString(fullText); n < 150_000 {
		t.Fatalf("fixture runes = %d, want >= 150000", n)
	}
	lateIdx := strings.Index(fullText, longPipeLateEntity)
	if lateIdx < 0 || utf8.RuneCountInString(fullText[:lateIdx]) <= longPipeLateThreshold {
		t.Fatalf("late entity offset = %d runes, want > %d", utf8.RuneCountInString(fullText[:max(lateIdx, 0)]), longPipeLateThreshold)
	}
	quoteIdx := strings.Index(fullText, longPipeLateQuote)
	if quoteIdx < 0 || utf8.RuneCountInString(fullText[:quoteIdx]) <= longPipeLateThreshold {
		t.Fatalf("late quote offset = %d runes, want > %d", utf8.RuneCountInString(fullText[:max(quoteIdx, 0)]), longPipeLateThreshold)
	}

	segs := make([]providers.TranscriptSegment, numSegs)
	var vtt strings.Builder
	vtt.WriteString("WEBVTT\nKind: captions\nLanguage: en\n\n")
	for i, txt := range segTexts {
		start := time.Duration(i*10) * time.Minute
		end := time.Duration((i+1)*10) * time.Minute
		segs[i] = providers.TranscriptSegment{StartTime: start, EndTime: end, Text: txt}
		fmt.Fprintf(&vtt, "%s --> %s\n%s\n\n", formatVTTDuration(start), formatVTTDuration(end), txt)
	}

	return longTranscriptFixture{fullText: fullText, segments: segs, vtt: vtt.String()}
}

func formatVTTDuration(d time.Duration) string {
	h := int(d / time.Hour)
	m := int((d % time.Hour) / time.Minute)
	s := int((d % time.Minute) / time.Second)
	return fmt.Sprintf("%02d:%02d:%02d.000", h, m, s)
}

type longTranscriptFakeLLM struct {
	entityCalls    atomic.Int32
	claimCalls     atomic.Int32
	claimPerWindow bool
}

func (f *longTranscriptFakeLLM) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	var req struct {
		Prompt   string `json:"prompt"`
		Messages []struct {
			Content string `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(body, &req)
	if n := len(req.Messages); n > 0 {
		req.Prompt = req.Messages[n-1].Content
	}

	resp := f.reply(req.Prompt)
	raw, _ := json.Marshal(map[string]any{
		"response": resp, "message": map[string]any{"role": "assistant", "content": resp},
		"done": true, "done_reason": "stop",
	})
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK",
		Body:   io.NopCloser(bytes.NewReader(raw)),
		Header: http.Header{"Content-Type": []string{"application/json"}}, Request: r,
	}, nil
}

func (f *longTranscriptFakeLLM) reply(prompt string) string {
	switch {
	case strings.Contains(prompt, "Identify named entities"):
		f.entityCalls.Add(1)
		_, content, _ := strings.Cut(prompt, "Content:\n")
		return longEntityJSON(content)
	case strings.Contains(prompt, "Extract the factual claims"):
		f.claimCalls.Add(1)
		_, passage, _ := strings.Cut(prompt, "\nPassage:\n")
		return f.longClaimJSON(passage)
	case strings.Contains(prompt, "concise tags"):
		return "orbital, relay, transcript"
	case strings.Contains(prompt, "one-sentence summary"):
		return "Summary of the transcript segment."
	default:
		return "[]"
	}
}

func longEntityJSON(content string) string {
	type item struct {
		NS   string `json:"ns"`
		Name string `json:"name"`
		Type string `json:"type"`
	}
	var out []item
	if strings.Contains(content, "Ecole Polytechnique") {
		out = append(out, item{NS: "org", Name: "Ecole Polytechnique", Type: "university"})
	}
	if strings.Contains(content, "École Polytechnique") {
		out = append(out, item{NS: "org", Name: "École Polytechnique", Type: "university"})
	}
	if strings.Contains(content, "Helios Foundry") {
		out = append(out, item{NS: "org", Name: "Helios Foundry", Type: "company"})
	}
	if len(out) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (f *longTranscriptFakeLLM) longClaimJSON(passage string) string {
	type claimOut struct {
		Proposition string   `json:"proposition"`
		Quote       string   `json:"quote"`
		Kind        string   `json:"kind"`
		Entities    []string `json:"entities"`
		AsOf        string   `json:"as_of"`
	}
	var out []claimOut
	if strings.Contains(passage, longPipeLateQuote) {
		out = append(out, claimOut{
			Proposition: longPipeLateProp,
			Quote:       longPipeLateQuote,
			Kind:        "event",
			Entities:    []string{"Helios Foundry"},
			AsOf:        "2026",
		})
	} else if f.claimPerWindow {
		for _, sent := range strings.SplitAfter(passage, ". ") {
			sent = strings.TrimSpace(sent)
			if n := utf8.RuneCountInString(sent); n >= 30 && n <= 400 {
				out = append(out, claimOut{
					Proposition: sent,
					Quote:       sent,
					Kind:        "fact",
				})
				break
			}
		}
	}
	if len(out) == 0 {
		return "[]"
	}
	b, _ := json.Marshal(out)
	return string(b)
}

type longFakeSTT struct{ fix longTranscriptFixture }

func (longFakeSTT) Name() string { return "whisper-long-fake" }

func (s longFakeSTT) Transcribe(_ context.Context, _ string, _ providers.TranscribeOptions) (*providers.TranscriptResult, error) {
	return &providers.TranscriptResult{
		FullText:         s.fix.fullText,
		Segments:         s.fix.segments,
		DetectedLanguage: "en",
		Confidence:       0.95,
	}, nil
}

func TestLongTranscript150k_SpokenPipelinesExtractLateEntityAndClaim(t *testing.T) {
	fix := makeLongTranscriptFixture(t)

	audioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(append([]byte("ID3\x03\x00\x00"), bytes.Repeat([]byte("frame"), 16)...))
	}))
	t.Cleanup(audioSrv.Close)

	const ytVideoID = "LongTr150k1"
	ytMetaJSON := `{"id":"` + ytVideoID + `","title":"Long Engineering Talk","language":"en","subtitles":{"en":[{"ext":"vtt","url":"https://www.youtube.com/api/timedtext?v=` + ytVideoID + `&lang=en&fmt=vtt"}]}}`
	ytRunner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		if slices.Contains(args, "-J") {
			return ytMetaJSON, "", 0, nil
		}
		if idx := slices.Index(args, "-o"); idx >= 0 && idx+1 < len(args) {
			dir := filepath.Dir(args[idx+1])
			if err := os.WriteFile(filepath.Join(dir, ytVideoID+".en.vtt"), []byte(fix.vtt), 0o600); err != nil {
				return "", err.Error(), 1, err
			}
		}
		return "", "", 0, nil
	}

	cases := []struct {
		name, pipeline, jobType, source, payload string
	}{
		{spokenPipePodcast, spokenPipePodcast, "ingest:feed_item", audioSrv.URL + "/long.mp3", audioSrv.URL + "/long.mp3"},
		{spokenPipeYouTube, spokenPipeYouTube, "ingest:url", spokenYouTubeWatchPrefix + ytVideoID, spokenYouTubeWatchPrefix + ytVideoID},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			driver := storageutil.NewTestDriver(t)
			llm := &longTranscriptFakeLLM{}
			reg, err := ConfiguredRegistryWithOpts(BuildOpts{
				Factory:           spokenLLMFactory(llm),
				Transcription:     longFakeSTT{fix: fix},
				YouTubeRunner:     ytRunner,
				BlobStore:         driver.Blobs(),
				EnclosureMaxBytes: config.DefaultFeedsEnclosureMaxBytes,
				FetchGuard:        safefetch.New(safefetch.Options{Policy: safefetch.Policy{AllowPrivate: true}}),
			})
			if err != nil {
				t.Fatalf("build registry: %v", err)
			}

			q := jobs.NewQueue(driver.Jobs())
			pool := newSpokenPool(q, reg, driver)
			pool.Handle(jobs.ClaimLinkJobType, func(_ context.Context, _ *storage.Job) (string, error) {
				return "linked", nil
			})

			enqueueSpokenJob(t, q, "job-long-"+strings.ReplaceAll(tc.name, ".", "-"), tc.jobType, tc.pipeline, tc.source, tc.payload)
			drain(t, pool, driver.Jobs())
			assertLongSpokenExtraction(context.Background(), t, driver, tc.pipeline, llm)
		})
	}
}

func assertLongSpokenExtraction(ctx context.Context, t *testing.T, driver storage.StorageDriver, wantPipeline string, llm *longTranscriptFakeLLM) {
	t.Helper()
	objs, _, err := driver.Objects().List(ctx, storage.ObjectFilter{Status: "all", Limit: 10})
	if err != nil || len(objs) != 1 {
		t.Fatalf("list objects: len=%d err=%v, want 1", len(objs), err)
	}
	obj, err := driver.Objects().Get(ctx, objs[0].ID)
	if err != nil || obj == nil {
		t.Fatalf("get stored object: %v", err)
	}
	if obj.Pipeline != wantPipeline {
		t.Errorf("pipeline = %q, want %q", obj.Pipeline, wantPipeline)
	}
	if got := llm.entityCalls.Load(); got <= 1 || int(got) > config.DefaultEntityMaxWindows {
		t.Errorf("entity LLM calls = %d, want 2..%d", got, config.DefaultEntityMaxWindows)
	}

	assertLongSpokenEntitiesAndLabels(ctx, t, driver, obj)
	assertLongSpokenLateClaim(t, obj)
}

func assertLongSpokenEntitiesAndLabels(ctx context.Context, t *testing.T, driver storage.StorageDriver, obj *storage.KnowledgeObject) {
	t.Helper()
	var mentionStrs []string
	for _, u := range obj.Mentions {
		mentionStrs = append(mentionStrs, u.String())
	}
	if !slices.Contains(mentionStrs, longPipeHeliosURI) || !slices.Contains(mentionStrs, longPipeEcoleURI) {
		t.Fatalf("mentions = %v, want both %s and %s", mentionStrs, longPipeEcoleURI, longPipeHeliosURI)
	}

	ecoleLabels, err := driver.Entities().Labels(ctx, longPipeEcoleSlug)
	if err != nil {
		t.Fatalf("Labels(%s): %v", longPipeEcoleSlug, err)
	}
	hasEn := slices.ContainsFunc(ecoleLabels, func(l storage.EntityLabel) bool {
		return l.Label == "Ecole Polytechnique" && l.Lang == "en" && l.SourceObjectID == obj.ID
	})
	hasFr := slices.ContainsFunc(ecoleLabels, func(l storage.EntityLabel) bool {
		return l.Label == "École Polytechnique" && l.Lang == "fr" && l.SourceObjectID == obj.ID
	})
	if !hasEn || !hasFr {
		t.Errorf("ecole labels = %+v, want both en (Ecole Polytechnique) and fr (École Polytechnique)", ecoleLabels)
	}
}

func assertLongSpokenLateClaim(t *testing.T, obj *storage.KnowledgeObject) {
	t.Helper()
	claims := obj.Claims()
	idx := slices.IndexFunc(claims, func(c storage.Claim) bool { return c.Quote == longPipeLateQuote })
	if idx < 0 {
		t.Fatalf("late claim quote not found in %d claims", len(claims))
	}
	lateClaim := claims[idx]
	if lateClaim.QuoteStart <= longPipeLateThreshold {
		t.Errorf("late claim QuoteStart = %d, want > %d", lateClaim.QuoteStart, longPipeLateThreshold)
	}
	if !lateClaim.Verify(obj.RawContent) {
		t.Errorf("late claim failed Verify against RawContent at [%d:%d)", lateClaim.QuoteStart, lateClaim.QuoteEnd)
	}
	if !slices.Contains(lateClaim.Entities, longPipeHeliosSlug) {
		t.Errorf("late claim entities = %v, want %s", lateClaim.Entities, longPipeHeliosSlug)
	}
	if truncated, _ := obj.Metadata[storage.MetaClaimsTruncated].(bool); truncated {
		t.Errorf("150k transcript within 60-window budget should not be claims_truncated: %v", obj.Metadata)
	}
}

func runPipelineDraft(ctx context.Context, t *testing.T, pipeName string, opts BuildOpts, draft *storage.KnowledgeObject) *storage.KnowledgeObject {
	t.Helper()
	reg, err := ConfiguredRegistryWithOpts(opts)
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}
	p, err := reg.Get(pipeName)
	if err != nil {
		t.Fatalf("Get(%s): %v", pipeName, err)
	}
	out, err := pipeline.RunSteps(ctx, p, draft)
	if err != nil {
		t.Fatalf("RunSteps(%s): %v", pipeName, err)
	}
	return out
}

func TestLongTranscript150k_TextShortAndTextLongCaps(t *testing.T) {
	fix := makeLongTranscriptFixture(t)
	ctx := context.Background()

	// text.short keeps 1 entity window and 8/40 claim caps: offset 105k is NOT reached.
	t.Run("text.short", func(t *testing.T) {
		llm := &longTranscriptFakeLLM{}
		out := runPipelineDraft(ctx, t, pipeline.TextShort, BuildOpts{Factory: spokenLLMFactory(llm)}, &storage.KnowledgeObject{
			ID: "obj-text-short-150k", RawContent: fix.fullText, CreatedAt: time.Now().UTC(),
		})
		if calls := llm.entityCalls.Load(); calls != 1 {
			t.Errorf("text.short entity calls = %d, want 1", calls)
		}
		if calls := llm.claimCalls.Load(); calls != steps.DefaultClaimMaxWindows {
			t.Errorf("text.short claim calls = %d, want %d", calls, steps.DefaultClaimMaxWindows)
		}
		for _, u := range out.Mentions {
			if u.String() == longPipeHeliosURI {
				t.Errorf("text.short should not reach late entity %s past 105k", longPipeHeliosURI)
			}
		}
		if len(out.Claims()) != 0 {
			t.Errorf("text.short should not reach late claim past 105k, got %d claims", len(out.Claims()))
		}
		if out.Metadata[storage.MetaClaimsTruncated] != true || out.Metadata[storage.MetaClaimsCappedBy] != storage.ClaimCapWindows {
			t.Errorf("text.short metadata = %v, want claims_truncated=true capped by windows", out.Metadata)
		}
	})

	// text.long extracts entities across multiple windows (12), while keeping 8/40 claim caps.
	t.Run("text.long", func(t *testing.T) {
		llm := &longTranscriptFakeLLM{}
		out := runPipelineDraft(ctx, t, pipeline.TextLong, BuildOpts{Factory: spokenLLMFactory(llm)}, &storage.KnowledgeObject{
			ID: "obj-text-long-150k", RawContent: fix.fullText, CreatedAt: time.Now().UTC(),
		})
		if calls := llm.entityCalls.Load(); calls <= 1 || int(calls) > config.DefaultEntityMaxWindows {
			t.Errorf("text.long entity calls = %d, want 2..%d", calls, config.DefaultEntityMaxWindows)
		}
		if calls := llm.claimCalls.Load(); calls != steps.DefaultClaimMaxWindows {
			t.Errorf("text.long claim calls = %d, want standard cap %d", calls, steps.DefaultClaimMaxWindows)
		}
		hasLateEntity := false
		for _, u := range out.Mentions {
			if u.String() == longPipeHeliosURI {
				hasLateEntity = true
				break
			}
		}
		if !hasLateEntity {
			t.Errorf("text.long should extract late entity %s via multi-window entity extraction", longPipeHeliosURI)
		}
		if len(out.Claims()) != 0 {
			t.Errorf("text.long keeps 8-window claim cap and should not reach offset 105k; got %d claims", len(out.Claims()))
		}
		if out.Metadata[storage.MetaClaimsTruncated] != true || out.Metadata[storage.MetaClaimsCappedBy] != storage.ClaimCapWindows {
			t.Errorf("text.long metadata = %v, want claims_truncated=true capped by windows", out.Metadata)
		}
	})
}

func TestLongTranscript150k_ExceedingLongCapsSetsClaimsTruncated(t *testing.T) {
	fix := makeLongTranscriptFixture(t)
	ctx := context.Background()

	t.Run("exceeds long_max_windows", func(t *testing.T) {
		llm := &longTranscriptFakeLLM{}
		out := runPipelineDraft(ctx, t, spokenPipeSubtitle, BuildOpts{
			Factory: spokenLLMFactory(llm), ClaimLongMaxWindows: 10, ClaimLongMaxClaims: 160,
		}, &storage.KnowledgeObject{
			ID: "obj-cap-win", Source: "/tmp/long-cap-win.vtt", RawContent: fix.vtt, CreatedAt: time.Now().UTC(),
		})
		if got := llm.claimCalls.Load(); got != 10 {
			t.Errorf("claim calls = %d, want capped 10", got)
		}
		if out.Metadata[storage.MetaClaimsTruncated] != true || out.Metadata[storage.MetaClaimsCappedBy] != storage.ClaimCapWindows {
			t.Errorf("metadata = %v, want claims_truncated=true by windows", out.Metadata)
		}
	})

	t.Run("exceeds long_max_claims", func(t *testing.T) {
		llm := &longTranscriptFakeLLM{claimPerWindow: true}
		out := runPipelineDraft(ctx, t, spokenPipeSubtitle, BuildOpts{
			Factory: spokenLLMFactory(llm), ClaimLongMaxWindows: 60, ClaimLongMaxClaims: 5,
		}, &storage.KnowledgeObject{
			ID: "obj-cap-claims", Source: "/tmp/long-cap-claims.vtt", RawContent: fix.vtt, CreatedAt: time.Now().UTC(),
		})
		if got := len(out.Claims()); got != 5 {
			t.Errorf("claims = %d, want capped 5", got)
		}
		if out.Metadata[storage.MetaClaimsTruncated] != true || out.Metadata[storage.MetaClaimsCappedBy] != storage.ClaimCapClaims {
			t.Errorf("metadata = %v, want claims_truncated=true by claims", out.Metadata)
		}
	})
}
