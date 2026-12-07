package builtins

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	spokenPipeAudio    = "audio.transcribe"
	spokenPipePodcast  = "podcast.local"
	spokenPipeYouTube  = "youtube.captions"
	spokenPipeSubtitle = "subtitle.import"

	spokenEntityName         = "Meridian Labs"
	spokenEntitySlug         = "org/meridian-labs"
	spokenEntityURI          = "ctxt://entity/org/meridian-labs"
	spokenClaimLine1         = "The team at Meridian Labs built a local storage engine for the notes that engineers need to share across their projects."
	spokenClaimQuote         = "Meridian Labs announced that the release will ship in 2026 with full offline support for every workspace."
	spokenClaimProp          = "Meridian Labs announced that the release will ship in 2026 with full offline support."
	spokenLoopbackLLM        = "http://127.0.0.1:11434"
	spokenYouTubeWatchPrefix = "https://www.youtube.com/watch?v="
	spokenNoTranscriptFlag   = "no_transcript"
)

var spokenKnowledgeSeq = []string{"doc_language", "entity_extractor", "entity_resolver", "claim_extractor"}

// spokenFakeLLM is a deterministic in-process Ollama HTTP transport that
// serves structured entity and verbatim-quoted claim JSON with zero network.
type spokenFakeLLM struct{ calls atomic.Int32 }

func (f *spokenFakeLLM) RoundTrip(r *http.Request) (*http.Response, error) {
	f.calls.Add(1)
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

	resp := spokenFakeLLMReply(req.Prompt)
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

func spokenFakeLLMReply(prompt string) string {
	switch {
	case strings.Contains(prompt, "Identify named entities"):
		return `[{"ns":"org","name":"` + spokenEntityName + `","type":"company"}]`
	case strings.Contains(prompt, "Extract the factual claims"):
		return `[{"proposition":"` + spokenClaimProp + `","quote":"` + spokenClaimQuote + `","kind":"event","entities":["` + spokenEntityName + `"],"as_of":"2026"}]`
	case strings.Contains(prompt, "concise tags"):
		return "meridian, storage, offline"
	case strings.Contains(prompt, "one-sentence summary"):
		return "Summary of the spoken transcript."
	default:
		return "[]"
	}
}

// spokenFakeSTT returns a deterministic multi-segment English transcript.
type spokenFakeSTT struct{}

func (spokenFakeSTT) Name() string { return "whisper-spoken-fake" }

func (spokenFakeSTT) Transcribe(_ context.Context, _ string, _ providers.TranscribeOptions) (*providers.TranscriptResult, error) {
	return &providers.TranscriptResult{
		FullText: spokenClaimLine1 + "\n" + spokenClaimQuote,
		Segments: []providers.TranscriptSegment{
			{StartTime: 0, EndTime: 6 * time.Second, Text: spokenClaimLine1},
			{StartTime: 6 * time.Second, EndTime: 13 * time.Second, Text: spokenClaimQuote},
		},
		DetectedLanguage: "en",
		Confidence:       0.96,
	}, nil
}

func spokenLLMFactory(llm http.RoundTripper) *providers.Factory {
	stub := config.ProviderBackendConfig{Backend: "stub"}
	cfg := config.ProvidersConfig{
		LLM: config.ProviderBackendConfig{Backend: "ollama", Model: "fake-spoken", Endpoint: spokenLoopbackLLM},
		OCR: stub, Vision: stub, Transcription: stub, Diarization: stub,
		Video: stub, Frames: stub, Summarization: stub, Document: stub,
	}
	return providers.NewFactory(cfg, nil).WithHTTPClient(&http.Client{Transport: llm}).WithContext(noTools())
}

func TestSpokenPipelinesIncludeKnowledgeSteps(t *testing.T) {
	allDefs := Defs()
	spokenPipes := []string{spokenPipeAudio, spokenPipePodcast, spokenPipeYouTube, spokenPipeSubtitle}

	for _, name := range spokenPipes {
		d, ok := allDefs[name]
		if !ok {
			t.Fatalf("missing pipeline def %q", name)
		}
		secIdx := slices.Index(d.Steps, "sectioner")
		tagIdx := slices.Index(d.Steps, "tagger")
		embIdx := slices.Index(d.Steps, "embedding")
		if secIdx < 0 || tagIdx <= secIdx || embIdx <= tagIdx {
			t.Fatalf("%s steps = %v: want sectioner < tagger < embedding", name, d.Steps)
		}
		gotKnowledge := d.Steps[tagIdx+1 : embIdx]
		if !slices.Equal(gotKnowledge, spokenKnowledgeSeq) {
			t.Errorf("%s steps between tagger and embedding = %v, want %v", name, gotKnowledge, spokenKnowledgeSeq)
		}
	}

	// Verify builds with Factory == nil (youtube.captions and subtitle.import)
	// and with Factory + Transcription (all four spoken/subtitle pipelines).
	regNil, err := ConfiguredRegistryWithOpts(BuildOpts{})
	if err != nil {
		t.Fatalf("ConfiguredRegistryWithOpts(nil factory): %v", err)
	}
	for _, name := range []string{spokenPipeYouTube, spokenPipeSubtitle} {
		if _, err := regNil.Get(name); err != nil {
			t.Errorf("nil factory: pipeline %q failed to register: %v", name, err)
		}
	}

	regFull, err := ConfiguredRegistryWithOpts(BuildOpts{
		Factory:       spokenLLMFactory(&spokenFakeLLM{}),
		Transcription: spokenFakeSTT{},
	})
	if err != nil {
		t.Fatalf("ConfiguredRegistryWithOpts(full): %v", err)
	}
	for _, name := range spokenPipes {
		if _, err := regFull.Get(name); err != nil {
			t.Errorf("full opts: pipeline %q failed to register: %v", name, err)
		}
	}
}

func TestSpokenPipelinesDerivationSignatureMovesFromPreKnowledge(t *testing.T) {
	cfg := config.ProvidersConfig{
		LLM: config.ProviderBackendConfig{Backend: "ollama", Model: "fake-spoken", Endpoint: spokenLoopbackLLM},
	}
	reg, err := ConfiguredRegistryWithOpts(BuildOpts{
		Factory:       spokenLLMFactory(&spokenFakeLLM{}),
		Transcription: spokenFakeSTT{},
	})
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	preKnowledgeSteps := map[string][]string{
		spokenPipeAudio:    {"filereader", "formatdetector", "audio_transcriber", "speaker_diarizer", "timestamp_aligner", "sectioner", "tagger", "embedding"},
		spokenPipePodcast:  {"enclosure_fetcher", "audio_transcriber", "speaker_diarizer", "timestamp_aligner", "sectioner", "tagger", "embedding"},
		spokenPipeYouTube:  {"youtube_captions", "sectioner", "tagger", "embedding"},
		spokenPipeSubtitle: {"filereader", "subtitle_importer", "sectioner", "tagger", "embedding"},
	}

	for name, oldSteps := range preKnowledgeSteps {
		p, err := reg.Get(name)
		if err != nil {
			t.Fatalf("Get(%q): %v", name, err)
		}
		oldRefs := make([]pipeline.StepRef, 0, len(oldSteps))
		for _, sn := range oldSteps {
			st, ok := zeroStep(sn)
			if !ok {
				t.Fatalf("step %q not built in", sn)
			}
			oldRefs = append(oldRefs, pipeline.StepRef{Name: sn, Version: pipeline.StepVersion(st)})
		}
		models := modelEntries(specsOf(oldSteps), cfg)
		oldSig := pipeline.SignatureOf(name, oldRefs, models...)
		oldBase := pipeline.BaselineSignatureOf(name, oldSteps, models...)

		if p.Signature == oldSig {
			t.Errorf("%s: signature unchanged from pre-knowledge steps (%q)", name, p.Signature)
		}
		if p.BaselineSignature == oldBase {
			t.Errorf("%s: baseline signature unchanged from pre-knowledge steps (%q)", name, p.BaselineSignature)
		}
	}
}

func enqueueSpokenJob(t *testing.T, q *jobs.Queue, id, jobType, pipe, source, rawPayload string) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	payload, enc := jobs.Payload(rawPayload)
	if err := q.Enqueue(context.Background(), &storage.Job{
		ID: id, Type: jobType, Status: storage.JobPending,
		Payload: payload, PayloadEncoding: enc, Pipeline: pipe, Source: source,
		MaxRetries: 1, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("enqueue %s: %v", id, err)
	}
}

func newSpokenPool(q *jobs.Queue, reg pipeline.Registry, driver storage.StorageDriver) *jobs.WorkerPool {
	return jobs.NewWorkerPool(q, reg, driver, 1, nil, config.JobsConfig{
		PollInterval: 20 * time.Millisecond, StaleTimeout: time.Minute, MaxRetries: 1, MaxHops: 5,
	})
}

func TestSpokenKnowledgeExtractionE2E(t *testing.T) {
	vttPayload := "WEBVTT\nKind: captions\nLanguage: en\n\n" +
		"00:00:00.000 --> 00:00:05.000\n" + spokenClaimLine1 + "\n\n" +
		"00:00:05.000 --> 00:00:12.000\n" + spokenClaimQuote + "\n"

	audioSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(append([]byte("ID3\x03\x00\x00"), bytes.Repeat([]byte("frame"), 16)...))
	}))
	t.Cleanup(audioSrv.Close)

	const ytVideoID = "SpkKnow1234"
	ytMetaJSON := `{"id":"` + ytVideoID + `","title":"Meridian Release","language":"en","subtitles":{"en":[{"ext":"vtt","url":"https://www.youtube.com/api/timedtext?v=` + ytVideoID + `&lang=en&fmt=vtt"}]}}`
	ytRunner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		if slices.Contains(args, "-J") {
			return ytMetaJSON, "", 0, nil
		}
		if idx := slices.Index(args, "-o"); idx >= 0 && idx+1 < len(args) {
			dir := filepath.Dir(args[idx+1])
			if err := os.WriteFile(filepath.Join(dir, ytVideoID+".en.vtt"), []byte(vttPayload), 0o600); err != nil {
				return "", err.Error(), 1, err
			}
		}
		return "", "", 0, nil
	}

	cases := []struct {
		name, pipeline, jobType, source, payload string
	}{
		{spokenPipeYouTube, spokenPipeYouTube, "ingest:url", spokenYouTubeWatchPrefix + ytVideoID, spokenYouTubeWatchPrefix + ytVideoID},
		{spokenPipePodcast, spokenPipePodcast, "ingest:feed_item", audioSrv.URL + "/episode.mp3", audioSrv.URL + "/episode.mp3"},
		{spokenPipeSubtitle, spokenPipeSubtitle, "ingest:document", "/tmp/meridian.vtt", vttPayload},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			driver := storageutil.NewTestDriver(t)
			reg, err := ConfiguredRegistryWithOpts(BuildOpts{
				Factory:           spokenLLMFactory(&spokenFakeLLM{}),
				Transcription:     spokenFakeSTT{},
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
			var (
				linkMu sync.Mutex
				linked []string
			)
			pool.Handle(jobs.ClaimLinkJobType, func(_ context.Context, j *storage.Job) (string, error) {
				var p jobs.ClaimLinkPayload
				if err := json.Unmarshal([]byte(j.Payload), &p); err != nil {
					return "", err
				}
				linkMu.Lock()
				linked = append(linked, p.ObjectID)
				linkMu.Unlock()
				return "linked", nil
			})

			enqueueSpokenJob(t, q, "job-"+strings.ReplaceAll(tc.name, ".", "-"), tc.jobType, tc.pipeline, tc.source, tc.payload)
			drain(t, pool, driver.Jobs())
			assertSpokenKnowledgePersisted(t, driver, tc.pipeline, &linkMu, &linked)
		})
	}
}

func assertSpokenKnowledgePersisted(t *testing.T, driver storage.StorageDriver, wantPipeline string, linkMu *sync.Mutex, linked *[]string) {
	t.Helper()
	ctx := context.Background()
	objs, _, err := driver.Objects().List(ctx, storage.ObjectFilter{Status: "all", Limit: 10})
	if err != nil || len(objs) != 1 {
		t.Fatalf("list objects: len=%d err=%v, want 1", len(objs), err)
	}
	obj, err := driver.Objects().Get(ctx, objs[0].ID)
	if err != nil || obj == nil {
		t.Fatalf("get stored object %s: %v", objs[0].ID, err)
	}
	if obj.Pipeline != wantPipeline {
		t.Errorf("pipeline = %q, want %q", obj.Pipeline, wantPipeline)
	}
	if got := obj.Metadata[steps.MetaDocLanguage]; got != "en" {
		t.Errorf("metadata.doc_language = %v, want en", got)
	}
	assertSpokenEntityAndLabel(ctx, t, driver, obj)
	claims := assertSpokenClaims(t, obj)
	assertSpokenClaimIndexedAndLinked(ctx, t, driver, obj.ID, claims[0].ID, linkMu, linked)
}

func assertSpokenEntityAndLabel(ctx context.Context, t *testing.T, driver storage.StorageDriver, obj *storage.KnowledgeObject) {
	t.Helper()
	hasURI := false
	for _, u := range obj.Mentions {
		if u.String() == spokenEntityURI {
			hasURI = true
			break
		}
	}
	if !hasURI {
		t.Fatalf("mentions = %v, want %s", obj.Mentions, spokenEntityURI)
	}
	if obj.Graph == nil {
		t.Fatal("expected non-nil graph on persisted spoken object")
	}
	mn := obj.Graph.MentionNode(spokenEntityURI)
	if mn == nil || mn.NodeType != storage.NodeTypeEntityMention {
		t.Fatalf("missing entity_mention node for %s", spokenEntityURI)
	}
	if mn.Metadata[storage.MentionMetaLabel] != spokenEntityName || mn.Metadata[storage.MentionMetaLabelLang] != "en" {
		t.Errorf("entity_mention label=%v lang=%v, want %q (en)", mn.Metadata[storage.MentionMetaLabel], mn.Metadata[storage.MentionMetaLabelLang], spokenEntityName)
	}
	labels, err := driver.Entities().Labels(ctx, spokenEntitySlug)
	if err != nil {
		t.Fatalf("Entities().Labels(%q): %v", spokenEntitySlug, err)
	}
	if !slices.ContainsFunc(labels, func(l storage.EntityLabel) bool {
		return l.Label == spokenEntityName && l.Lang == "en" && l.SourceObjectID == obj.ID
	}) {
		t.Errorf("persisted entity labels for %s = %+v, want %q (en) from %s", spokenEntitySlug, labels, spokenEntityName, obj.ID)
	}
}

func assertSpokenClaims(t *testing.T, obj *storage.KnowledgeObject) []storage.Claim {
	t.Helper()
	claims := obj.Claims()
	if len(claims) == 0 {
		t.Fatal("expected at least 1 claim node on persisted spoken object")
	}
	c := claims[0]
	if !c.Verify(obj.RawContent) {
		t.Fatalf("claim %s quote offsets [%d:%d] failed verify against RawContent %q (quote=%q)", c.ID, c.QuoteStart, c.QuoteEnd, obj.RawContent, c.Quote)
	}
	if c.Quote != spokenClaimQuote || c.Lang != "en" {
		t.Errorf("claim quote=%q lang=%q, want %q (en)", c.Quote, c.Lang, spokenClaimQuote)
	}
	if !slices.Contains(c.Entities, spokenEntitySlug) {
		t.Errorf("claim entities = %v, want %s", c.Entities, spokenEntitySlug)
	}
	return claims
}

func assertSpokenClaimIndexedAndLinked(ctx context.Context, t *testing.T, driver storage.StorageDriver, objectID, claimID string, linkMu *sync.Mutex, linked *[]string) {
	t.Helper()
	ccs, ok := driver.Objects().(storage.ClaimCandidateStore)
	if !ok {
		t.Fatal("object store does not implement ClaimCandidateStore")
	}
	refs, err := ccs.ClaimsByEntity(ctx, []string{spokenEntitySlug}, "exclude-other", 10)
	if err != nil {
		t.Fatalf("ClaimsByEntity: %v", err)
	}
	if !slices.ContainsFunc(refs, func(r storage.ClaimRef) bool { return r.ClaimID == claimID && r.ObjectID == objectID }) {
		t.Errorf("claim_index refs for %s = %+v, want claim %s on object %s", spokenEntitySlug, refs, claimID, objectID)
	}
	linkMu.Lock()
	gotLinked := slices.Clone(*linked)
	linkMu.Unlock()
	if !slices.Contains(gotLinked, objectID) {
		t.Errorf("claim_link task jobs ran for %v, want %s", gotLinked, objectID)
	}
}

func TestSpokenNoTranscriptSkipsKnowledgeAndLLM(t *testing.T) {
	const videoID = "NoCapSpk001"
	metaJSON := `{"id":"` + videoID + `","title":"Silent Stream","language":"en","subtitles":{},"automatic_captions":{}}`
	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		return metaJSON, "", 0, nil
	}

	driver := storageutil.NewTestDriver(t)
	llm := &spokenFakeLLM{}
	reg, err := ConfiguredRegistryWithOpts(BuildOpts{
		Factory:       spokenLLMFactory(llm),
		YouTubeRunner: runner,
	})
	if err != nil {
		t.Fatalf("build registry: %v", err)
	}

	q := jobs.NewQueue(driver.Jobs())
	pool := newSpokenPool(q, reg, driver)
	var linkCalls atomic.Int32
	pool.Handle(jobs.ClaimLinkJobType, func(_ context.Context, _ *storage.Job) (string, error) {
		linkCalls.Add(1)
		return "linked", nil
	})

	videoURL := spokenYouTubeWatchPrefix + videoID
	enqueueSpokenJob(t, q, "job-yt-nocap-knowledge", "ingest:url", spokenPipeYouTube, videoURL, videoURL)
	drain(t, pool, driver.Jobs())
	assertAllJobsCompleted(t, driver, 1)

	if got := llm.calls.Load(); got != 0 {
		t.Errorf("LLM calls on no_transcript episode = %d, want 0", got)
	}
	if got := linkCalls.Load(); got != 0 {
		t.Errorf("claim_link calls on no_transcript episode = %d, want 0", got)
	}
	objs, _, err := driver.Objects().List(context.Background(), storage.ObjectFilter{Status: "all", Limit: 10})
	if err != nil || len(objs) != 1 {
		t.Fatalf("list objects: len=%d err=%v", len(objs), err)
	}
	ep, err := driver.Objects().Get(context.Background(), objs[0].ID)
	if err != nil || ep == nil {
		t.Fatalf("get episode: %v", err)
	}
	if ep.Metadata[spokenNoTranscriptFlag] != true {
		t.Errorf("no_transcript = %v, want true", ep.Metadata[spokenNoTranscriptFlag])
	}
	if _, hasLang := ep.Metadata[steps.MetaDocLanguage]; hasLang {
		t.Errorf("unexpected doc_language on no_transcript episode: %v", ep.Metadata[steps.MetaDocLanguage])
	}
	if len(ep.Mentions) != 0 || len(ep.Claims()) != 0 {
		t.Errorf("knowledge emitted on no_transcript episode: mentions=%v claims=%v", ep.Mentions, ep.Claims())
	}
}

func TestSpokenNoTranscriptDirectStepsSafe(t *testing.T) {
	// Direct step safety check when Metadata["no_transcript"] == true even if
	// stale doc_language or fallback text were present on the draft.
	directLLM := &spokenFakeLLM{}
	directFactory := spokenLLMFactory(directLLM).Resolve()
	draft := &storage.KnowledgeObject{
		ID:         "direct-no-transcript",
		RawContent: spokenClaimLine1 + "\n" + spokenClaimQuote,
		Metadata: map[string]any{
			spokenNoTranscriptFlag: true,
			steps.MetaDocLanguage:  "fr",
		},
	}
	for _, st := range []pipeline.PipelineStep{
		steps.NewDocLanguage(), steps.NewEntityExtractorWithLLM(directFactory.LLM),
		steps.NewEntityResolver(), steps.NewClaimExtractorWithLLM(directFactory.LLM),
	} {
		out, runErr := st.Run(context.Background(), draft)
		if runErr != nil {
			t.Fatalf("step %s on no_transcript draft: %v", st.Name(), runErr)
		}
		draft = out
	}
	if got := directLLM.calls.Load(); got != 0 {
		t.Errorf("direct LLM calls on no_transcript draft = %d, want 0", got)
	}
	if _, hasLang := draft.Metadata[steps.MetaDocLanguage]; hasLang {
		t.Errorf("stale doc_language survived on no_transcript draft: %v", draft.Metadata[steps.MetaDocLanguage])
	}
	if len(draft.Mentions) != 0 || len(draft.Claims()) != 0 {
		t.Errorf("invented knowledge on no_transcript draft: mentions=%v claims=%v", draft.Mentions, draft.Claims())
	}
}
