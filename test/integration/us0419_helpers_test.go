package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	gohttp "net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/config"
	"github.com/ideacrafterslabs/ctxt/internal/jobs"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/builtins"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/search"
	httpserver "github.com/ideacrafterslabs/ctxt/internal/server/http"
	"github.com/ideacrafterslabs/ctxt/internal/service"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/sqlite"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

const (
	us0419PipeAudio       = "audio.transcribe"
	us0419PipePodcast     = "podcast.local"
	us0419PipeYouTube     = "youtube.captions"
	us0419PipeSubtitle    = "subtitle.import"
	us0419YTDLPVer        = "2026.11.23\n"
	us0419WatchPrefix     = "https://www.youtube.com/watch?v="
	us0419ChannelID       = "UCSHZKyawb77ixDdsGog4iWA"
	us0419ChannelURL      = "https://www.youtube.com/channel/UCSHZKyawb77ixDdsGog4iWA/videos"
	us0419MixedVidID      = "AbCdEf12345"
	us0419LowerVidID      = "abcdef12345"
	us0419LoopbackLLM     = "http://127.0.0.1:11434"
	us0419EntityName      = "Meridian Labs"
	us0419EntitySlug      = "org/meridian-labs"
	us0419EntityURI       = "ctxt://entity/org/meridian-labs"
	us0419ClaimLine1      = "The engineering team at Meridian Labs built a local storage engine for spoken notes across research workspaces."
	us0419ClaimQuote      = "Meridian Labs announced that the local release will ship in 2026 with full offline support for every workspace."
	us0419ClaimProp       = "Meridian Labs announced that the local release will ship in 2026 with full offline support."
	us0419NoSTTText       = "no local transcription backend"
	us0419FeedFormat      = "rss"
	us0419AtomFormat      = "atom"
	us0419LangEN          = "en"
	us0419LangFR          = "fr"
	us0419ResearchProfile = "research"
	us0419VersionFlag     = "--version"
)

var errUS0419NoTool = errors.New("external tool disabled in hermetic test")

type us0419Opts struct {
	STT                  *us0419FakeSTT
	DisableTranscription bool
	YouTubeRunner        providers.CommandRunner
	EnclosureMaxBytes    int64
	WithFakeLLM          bool
}

type us0419Env struct {
	URL    string
	driver storage.StorageDriver
	queue  *jobs.Queue
	pipes  pipeline.Registry
	svc    *service.Service
	stt    *us0419FakeSTT
	llm    *us0419FakeLLM
}

// us0419FakeSTT is a deterministic in-process local transcription provider.
type us0419FakeSTT struct {
	wantBytes []byte
	segments  []providers.TranscriptSegment
	fullText  string
	calls     atomic.Int32
	mu        sync.Mutex
	lastLang  string
}

func (f *us0419FakeSTT) Name() string { return "whisper-local-hermetic" }

func (f *us0419FakeSTT) LastLanguage() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastLang
}

func (f *us0419FakeSTT) Transcribe(_ context.Context, audioPath string, opts providers.TranscribeOptions) (*providers.TranscriptResult, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.lastLang = opts.Language
	f.mu.Unlock()

	got, err := os.ReadFile(audioPath)
	if err != nil {
		return nil, fmt.Errorf("read materialized audio: %w", err)
	}
	if len(f.wantBytes) > 0 && !bytes.Equal(got, f.wantBytes) {
		return nil, fmt.Errorf("audio bytes mismatch: got %d, want %d", len(got), len(f.wantBytes))
	}
	segs, full := f.segments, f.fullText
	if len(segs) == 0 {
		segs = []providers.TranscriptSegment{
			{StartTime: 0, EndTime: 6 * time.Second, Text: us0419ClaimLine1},
			{StartTime: 6 * time.Second, EndTime: 13 * time.Second, Text: us0419ClaimQuote},
		}
		full = us0419ClaimLine1 + "\n" + us0419ClaimQuote
	}
	detected := opts.Language
	if detected == "" {
		detected = us0419LangEN
	}
	return &providers.TranscriptResult{
		FullText: full, Segments: segs, DetectedLanguage: detected, Confidence: 0.96,
	}, nil
}

// us0419FakeLLM is an in-process Ollama HTTP transport returning deterministic
// entity and verbatim-quoted claim JSON with zero network calls.
type us0419FakeLLM struct{ calls atomic.Int32 }

func (f *us0419FakeLLM) RoundTrip(r *gohttp.Request) (*gohttp.Response, error) {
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
	reply := us0419FakeLLMReply(req.Prompt)
	raw, _ := json.Marshal(map[string]any{
		"response": reply,
		"message":  map[string]any{"role": "assistant", "content": reply},
		"done":     true, "done_reason": "stop",
	})
	return &gohttp.Response{
		StatusCode: gohttp.StatusOK, Status: "200 OK",
		Body:   io.NopCloser(bytes.NewReader(raw)),
		Header: gohttp.Header{"Content-Type": []string{"application/json"}}, Request: r,
	}, nil
}

func us0419FakeLLMReply(prompt string) string {
	switch {
	case strings.Contains(prompt, "Identify named entities"):
		return `[{"ns":"org","name":"` + us0419EntityName + `","type":"company"}]`
	case strings.Contains(prompt, "Extract the factual claims"):
		return `[{"proposition":"` + us0419ClaimProp + `","quote":"` + us0419ClaimQuote + `","kind":"event","entities":["` + us0419EntityName + `"],"as_of":"2026"}]`
	case strings.Contains(prompt, "concise tags"):
		return "meridian, podcast, local"
	case strings.Contains(prompt, "one-sentence summary"):
		return "Summary of the spoken transcript."
	default:
		return "[]"
	}
}

func us0419ProviderFactory(llm *us0419FakeLLM) *providers.Factory {
	noTools := providers.WithToolLookup(context.Background(), func(string) (string, error) {
		return "", errUS0419NoTool
	})
	stub := config.ProviderBackendConfig{Backend: "stub"}
	cfg := config.ProvidersConfig{
		LLM: stub, OCR: stub, Vision: stub, Transcription: stub,
		Diarization: stub, Video: stub, Frames: stub, Summarization: stub, Document: stub,
	}
	if llm != nil {
		cfg.LLM = config.ProviderBackendConfig{
			Backend: "ollama", Model: "hermetic-local", Endpoint: us0419LoopbackLLM,
		}
		return providers.NewFactory(cfg, nil).
			WithHTTPClient(&gohttp.Client{Transport: llm}).
			WithContext(noTools)
	}
	return providers.NewFactory(cfg, nil).WithContext(noTools)
}

func startUS0419Env(t *testing.T, o us0419Opts) *us0419Env {
	t.Helper()
	driver := storageutil.NewTestDriver(t)
	queue := jobs.NewQueue(driver.Jobs())

	stt := o.STT
	var sttProvider providers.TranscriptionProvider
	if !o.DisableTranscription {
		if stt == nil {
			stt = &us0419FakeSTT{}
		}
		sttProvider = stt
	}
	var llm *us0419FakeLLM
	if o.WithFakeLLM {
		llm = &us0419FakeLLM{}
	}
	maxBytes := o.EnclosureMaxBytes
	if maxBytes <= 0 {
		maxBytes = config.DefaultFeedsEnclosureMaxBytes
	}
	pipes, err := builtins.ConfiguredRegistryWithOpts(builtins.BuildOpts{
		Factory:           us0419ProviderFactory(llm),
		Transcription:     sttProvider,
		YouTubeRunner:     o.YouTubeRunner,
		BlobStore:         driver.Blobs(),
		EnclosureMaxBytes: maxBytes,
		FeedItems:         driver.FeedItems(),
		Objects:           driver.Objects(),
		Collections:       driver.Collections(),
		FetchGuard:        safefetch.New(safefetch.Options{Policy: safefetch.Policy{AllowPrivate: true}}),
	})
	require.NoError(t, err)

	svc := service.New(driver, queue, pipes, search.NewEngine(driver), "", nil)
	srv := httptest.NewServer(httpserver.NewRouter(svc, false, nil))
	pool := jobs.NewWorkerPool(queue, pipes, driver, 1, nil, config.JobsConfig{
		PollInterval: 20 * time.Millisecond, StaleTimeout: time.Minute, MaxRetries: 1, MaxHops: 5,
	})

	ctx, cancel := context.WithCancel(ownerCtx())
	done := make(chan error, 1)
	go func() { done <- pool.Start(ctx) }()

	t.Cleanup(func() {
		gohttp.DefaultClient.CloseIdleConnections()
		srv.Close()
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("worker pool shutdown: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("worker pool did not stop in time")
		}
	})
	return &us0419Env{URL: srv.URL, driver: driver, queue: queue, pipes: pipes, svc: svc, stt: stt, llm: llm}
}

func (e *us0419Env) drainJobs(t *testing.T, wantMin int) []*storage.Job {
	t.Helper()
	deadline := time.Now().Add(pollTimeout(t))
	for time.Now().Before(deadline) {
		list, _, err := e.driver.Jobs().List(ownerCtx(), storage.JobFilter{Limit: 100})
		require.NoError(t, err)
		if len(list) >= wantMin && allJobsTerminal(list) {
			return list
		}
		time.Sleep(20 * time.Millisecond)
	}
	list, _, _ := e.driver.Jobs().List(ownerCtx(), storage.JobFilter{Limit: 100})
	t.Fatalf("timed out waiting for %d terminal jobs (got %d)", wantMin, len(list))
	return nil
}

func allJobsTerminal(list []*storage.Job) bool {
	for _, j := range list {
		if !jobTerminal(j.Status) {
			return false
		}
	}
	return true
}

func (e *us0419Env) rebuildFTS(t *testing.T) {
	t.Helper()
	d, ok := e.driver.(*sqlite.Driver)
	require.True(t, ok)
	_, err := d.DB().ExecContext(ownerCtx(), "INSERT INTO objects_fts(objects_fts) VALUES('rebuild')")
	require.NoError(t, err)
}

func (e *us0419Env) enqueueRawJob(t *testing.T, id, jobType, pipe, source, rawPayload string) {
	t.Helper()
	now := time.Now().Truncate(time.Second)
	payload, enc := jobs.Payload(rawPayload)
	require.NoError(t, e.queue.Enqueue(ownerCtx(), &storage.Job{
		ID: id, Type: jobType, Status: storage.JobPending,
		Payload: payload, PayloadEncoding: enc, Pipeline: pipe, Source: source,
		MaxRetries: 1, CreatedAt: now, UpdatedAt: now,
	}))
}
