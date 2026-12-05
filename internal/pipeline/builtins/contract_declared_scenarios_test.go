package builtins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/browser"
	"github.com/ideacrafterslabs/ctxt/internal/github"
	dropboximporter "github.com/ideacrafterslabs/ctxt/internal/importer/dropbox"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline/steps"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/safefetch"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storage/blob"
)

// contractScenario is one run of a step: the step as built for the test
// and the draft it runs on.
type contractScenario struct {
	step  pipeline.PipelineStep
	draft *storage.KnowledgeObject
	store storage.BlobStore // the run's blob store, when the draft's original is in one
}

// lowConfidenceOCR reads every image with a confidence below the step's
// review threshold.
type lowConfidenceOCR struct{}

func (lowConfidenceOCR) Name() string { return "fake" }
func (lowConfidenceOCR) Extract(context.Context, []byte, string) (*providers.OCRResult, error) {
	return &providers.OCRResult{Text: "faint text", Confidence: 0.2}, nil
}

// memBlobs is an in-memory blob store.
type memBlobs struct {
	storage.BlobStore
	blobs map[string][]byte
}

func (m *memBlobs) Put(_ context.Context, key string, r io.Reader, _ storage.BlobMeta) error {
	b, err := io.ReadAll(r)
	m.blobs[key] = b
	return err
}

func (m *memBlobs) Get(_ context.Context, key string) (io.ReadCloser, storage.BlobMeta, error) {
	b, ok := m.blobs[key]
	if !ok {
		return nil, storage.BlobMeta{}, storage.ErrBlobNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), storage.BlobMeta{}, nil
}

// publicResolver resolves every host to a public address, so the fetch
// guard admits a URL without a lookup; the browser fake is the only peer.
type publicResolver struct{}

func (publicResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
}

// mediaDraft is a draft whose content is the bytes of a file of the given
// type, with the graph identity a stored object has.
func mediaDraft(source, contentType string) *storage.KnowledgeObject {
	return &storage.KnowledgeObject{
		ID: "obj1", Type: "file", Source: source, RawContent: "\xffbytes\x00", ContentType: contentType,
		Metadata: map[string]any{"k": "v"},
	}
}

// metaDraft is a draft carrying the metadata an earlier step left.
func metaDraft(meta map[string]any) *storage.KnowledgeObject {
	meta["k"] = "v"
	return &storage.KnowledgeObject{ID: "obj1", Type: "text", Source: "src", Metadata: meta}
}

func textDraft(source, content string) *storage.KnowledgeObject {
	return &storage.KnowledgeObject{ID: "obj1", Type: "text", Source: source, RawContent: content, Metadata: map[string]any{"k": "v"}}
}

func scenarios1(s pipeline.PipelineStep, drafts ...*storage.KnowledgeObject) []contractScenario {
	out := make([]contractScenario, 0, len(drafts))
	for _, d := range drafts {
		out = append(out, contractScenario{step: s, draft: d})
	}
	return out
}

const (
	scenarioRSS  = `<rss version="2.0"><channel><title>T</title><item><guid>g1</guid><title>One</title><link>https://example.com/1</link><description>Body one</description></item></channel></rss>`
	scenarioAtom = `<feed xmlns="http://www.w3.org/2005/Atom"><title>T</title><entry><id>e1</id><title>One</title><link href="https://example.com/1"/><content>Body one</content></entry></feed>`
	scenarioJSON = `{"version":"https://jsonfeed.org/version/1.1","title":"T","items":[{"id":"i1","url":"https://example.com/1","title":"One","content_text":"Body one"}]}`

	scenarioGoMod = "module example.com/m\n\ngo 1.22\n\nrequire (\n\texample.com/dep v1.0.0\n)\n"
	scenarioNPM   = `{"name":"x","dependencies":{"left-pad":"1.0.0"}}`

	scenarioRepoJSON = `{"name":"Hello-World","full_name":"octocat/Hello-World","owner":{"login":"octocat"},"html_url":"https://github.com/octocat/Hello-World","description":"First","language":"Go","topics":["atom"],"stargazers_count":80,"default_branch":"master","created_at":"2011-01-26T19:01:12Z"}`
)

var scenarioSegments = []providers.TranscriptSegment{
	{StartTime: 0, EndTime: 2 * time.Second, Text: "first", Speaker: "A"},
	{StartTime: 2 * time.Second, EndTime: 4 * time.Second, Text: "second"},
}

// contractScenarios returns the runs that exercise name: the step built
// with fake providers or servers, on drafts that make it write. A nil
// result means the generic fixtures apply.
func contractScenarios(t *testing.T, name string) []contractScenario {
	t.Helper()
	if s := mediaScenarios(name); s != nil {
		return s
	}
	if s := derivedScenarios(t, name); s != nil {
		return s
	}
	if s := storeScenarios(t, name); s != nil {
		return s
	}
	return fetchScenarios(t, name)
}

func mediaScenarios(name string) []contractScenario {
	switch name {
	case "ocr_extractor":
		return append(scenarios1(steps.NewOCRExtractor(), mediaDraft("pic.png", "image/png")),
			scenarios1(steps.NewOCRExtractor(steps.WithOCRProvider(lowConfidenceOCR{})), mediaDraft("pic.png", "image/png"))...)
	case "vision_analyzer":
		return scenarios1(steps.NewVisionAnalyzer(), mediaDraft("pic.png", "image/png"))
	case "pdf_extractor":
		d := mediaDraft("doc.pdf", "application/pdf")
		d.Subtype = "pdf"
		return scenarios1(steps.NewPDFExtractor(), d)
	case "office_extractor":
		d := mediaDraft("doc.docx", "application/octet-stream")
		d.Subtype = "office"
		return scenarios1(steps.NewOfficeExtractor(), d)
	case "audio_extractor":
		return scenarios1(steps.NewAudioExtractor(), mediaDraft("clip.mp4", "video/mp4"))
	case "audio_transcriber":
		return scenarios1(steps.NewAudioTranscriber(), mediaDraft("clip.wav", "audio/wav"))
	case "speaker_diarizer":
		d := mediaDraft("clip.wav", "audio/wav")
		d.Metadata["_raw_segments"] = scenarioSegments
		return scenarios1(steps.NewSpeakerDiarizer(true), d)
	case "subtitle_importer":
		return scenarios1(steps.NewSubtitleImporter(),
			textDraft("talk.vtt", "WEBVTT\n\n00:00:00.000 --> 00:00:02.000\n<v Ann>first line\n\n00:00:02.000 --> 00:00:04.000\nsecond line\n"),
			textDraft("talk.srt", "1\n00:00:00,000 --> 00:00:02,000\nfirst line\n"))
	case "frame_sampler":
		return scenarios1(steps.NewFrameSampler(), mediaDraft("clip.mp4", "video/mp4"))
	case "frame_ocr":
		return scenarios1(steps.NewFrameOCR(), metaDraft(map[string]any{
			"frame_paths": []string{"f0.png", "f1.png"}, "frame_ms": []int64{0, 1000},
		}))
	}
	return nil
}

func derivedScenarios(t *testing.T, name string) []contractScenario {
	switch name {
	case "timestamp_aligner":
		withNodes := metaDraft(map[string]any{"_raw_segments": scenarioSegments})
		withNodes.RawContent = "\xff\x00audio"
		transcribed, err := mustRun(steps.NewAudioTranscriber(), withNodes)
		if err != nil {
			t.Fatalf("audio_transcriber fixture: %v", err)
		}
		withNodes = transcribed
		withNodes.Metadata["_raw_segments"] = scenarioSegments
		return scenarios1(steps.NewTimestampAligner(),
			metaDraft(map[string]any{"_raw_segments": scenarioSegments, "transcription_provider": "fake"}), withNodes)
	case "scene_detector":
		return scenarios1(steps.NewSceneDetector(), metaDraft(map[string]any{"frame_count": 12}))
	case "timeline_assembler":
		d := metaDraft(map[string]any{
			"scenes":         []map[string]any{{"label": "scene_1"}},
			"frame_ocr_text": "slide text",
		})
		d.Sections = []storage.Section{{Title: "Segment 1", Content: "first"}}
		return scenarios1(steps.NewTimelineAssembler(), d)
	case "feed_parser":
		return scenarios1(steps.NewFeedParser(), textDraft("feed", scenarioRSS), textDraft("feed", scenarioAtom), textDraft("feed", scenarioJSON))
	case "dependency_enricher":
		return scenarios1(steps.NewDependencyEnricher(), textDraft("go.mod", scenarioGoMod), textDraft("package.json", scenarioNPM))
	case "function_extractor":
		d := metaDraft(map[string]any{"language": "go"})
		d.RawContent = "package p\n\nfunc Foo() {}\n"
		return scenarios1(steps.NewFunctionExtractor(), d)
	case "jsonl_parser":
		return scenarios1(steps.NewJSONLParser(), textDraft("rows.jsonl", "{\"a\":\"b\"}\n{\"c\":\"d\"}\n"))
	case "email_parser":
		return scenarios1(steps.NewEmailParser(), textDraft("mail.eml",
			"From: a@example.com\r\nTo: b@example.com\r\nSubject: Hi\r\nMessage-ID: <1@example.com>\r\n\r\nBody text.\r\n"))
	case "item_deduplicator":
		return scenarios1(steps.NewItemDeduplicator(nil), metaDraft(map[string]any{
			"feed_items": []map[string]any{{"guid": "g1", "title": "One", "content": "Body"}},
		}))
	case "item_enqueuer":
		return scenarios1(steps.NewItemEnqueuer(), metaDraft(map[string]any{
			"feed_items_new": []map[string]any{{"guid": "g1", "title": "One", "content": "Body one", "link": "https://example.com/1"}},
		}))
	case "batch_enqueuer":
		return scenarios1(steps.NewBatchEnqueuer(), metaDraft(map[string]any{
			"import_records": []map[string]any{{"content": "record one"}},
		}))
	case "dropbox_enqueuer":
		return scenarios1(steps.NewDropboxEnqueuer(), metaDraft(map[string]any{
			"dropbox_files": []map[string]any{{"id": "id:f1", "name": "doc.md", "path": "/doc.md", "content_hash": "h1"}},
		}))
	case "email_enqueuer":
		return scenarios1(steps.NewEmailEnqueuer(), metaDraft(map[string]any{
			"email_messages": []map[string]any{{"subject": "Hi", "from": "a@example.com", "text_body": "Body text."}},
		}))
	}
	return nil
}

func mustRun(s pipeline.PipelineStep, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	ctx, scratch := pipeline.WithScratch(context.Background())
	defer scratch.Cleanup(nil)
	return s.Run(ctx, d)
}

// serve starts a test server answering with h and closes it with t.
func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func fetchScenarios(t *testing.T, name string) []contractScenario {
	t.Helper()
	switch name {
	case "url_fetcher":
		srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<p>page</p>")
		})
		bridge := steps.NewClientBridge(steps.WithBridgeHTTPClient(srv.Client()))
		return scenarios1(steps.NewURLFetcher(steps.WithURLClientBridge(bridge)), textDraft(srv.URL+"/page", ""))
	case "feed_fetcher":
		srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("ETag", `"v1"`)
			fmt.Fprint(w, scenarioRSS)
		})
		bridge := steps.NewClientBridge(steps.WithBridgeHTTPClient(srv.Client()))
		return scenarios1(steps.NewFeedFetcher(steps.WithFeedClientBridge(bridge)), textDraft(srv.URL+"/feed", ""))
	case "enclosure_fetcher":
		srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("ID3\x03\x00podcast-audio"))
		})
		store := &memBlobs{blobs: map[string][]byte{}}
		bridge := steps.NewClientBridge(steps.WithBridgeHTTPClient(srv.Client()))
		step := steps.NewEnclosureFetcher(
			steps.WithEnclosureClientBridge(bridge),
			steps.WithEnclosureBlobStore(store),
		)
		return []contractScenario{{step: step, draft: textDraft(srv.URL+"/ep1.mp3", srv.URL+"/ep1.mp3"), store: store}}
	case "youtube_captions":
		return youtubeCaptionsScenarios(t)
	case "ibr_fetcher":
		srv := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"extracts":   []map[string]any{{"html": "<h1>Hello</h1>"}},
				"tokenUsage": map[string]int{"total": 1},
			})
		})
		guard := safefetch.New(safefetch.Options{Resolver: publicResolver{}})
		return scenarios1(steps.NewIBRFetcher(browser.NewClient(srv.URL, "tok"), steps.WithIBRFetchGuard(guard)),
			textDraft("https://example.com/page", ""))
	case "dropbox_fetcher":
		return dropboxScenarios(t)
	case "github_repo_fetcher", "github_repo_mapper":
		return githubScenarios(t, name)
	case "filereader":
		// The content is in the blob store, as the original of a draft
		// that carries none of its own; Source is only a label.
		store := &memBlobs{blobs: map[string][]byte{}}
		d := textDraft("note.txt", "")
		o, err := blob.PutOriginal(context.Background(), store, "file text", "text/plain", "note.txt")
		if err != nil {
			t.Fatal(err)
		}
		if err := blob.AttachOriginal(d, o, ""); err != nil {
			t.Fatal(err)
		}
		return []contractScenario{{step: steps.NewFileReader(), draft: d, store: store}}
	case "externalize_content":
		store := &memBlobs{blobs: map[string][]byte{}}
		return scenarios1(steps.NewExternalizer(store, 8), textDraft("big.txt", strings.Repeat("long text ", 20)))
	}
	return nil
}

func dropboxScenarios(t *testing.T) []contractScenario {
	t.Helper()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/2/files/list_folder" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"entries": []map[string]any{{".tag": "file", "id": "id:f1", "name": "doc.md", "path_display": "/doc.md", "size": 2}},
			"cursor":  "c1", "has_more": false,
		})
	})
	cl := dropboximporter.NewClient(srv.Client(), srv.URL, srv.URL, "tok")
	return scenarios1(steps.NewDropboxFetcher(steps.WithDropboxClient(cl)),
		metaDraft(map[string]any{"dropbox_token": "tok", "dropbox_path": ""}))
}

func githubScenarios(t *testing.T, name string) []contractScenario {
	t.Helper()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch strings.ToLower(r.URL.Path) {
		case "/repos/octocat/hello-world":
			fmt.Fprint(w, scenarioRepoJSON)
		case "/repos/octocat/hello-world/readme":
			fmt.Fprint(w, "Readme body")
		default:
			http.NotFound(w, r)
		}
	})
	client := github.NewClient(github.WithBaseURL(srv.URL), github.WithMaxWait(0), github.WithMaxRetries(0))
	draft := func() *storage.KnowledgeObject {
		return textDraft("https://github.com/octocat/Hello-World", "https://github.com/octocat/Hello-World")
	}
	if name == "github_repo_fetcher" {
		return scenarios1(steps.NewGitHubRepoFetcher(client), draft())
	}
	fetched, err := mustRun(steps.NewGitHubRepoFetcher(client), draft())
	if err != nil {
		t.Fatalf("github_repo_fetcher fixture: %v", err)
	}
	return scenarios1(steps.NewGitHubRepoMapper(), fetched)
}

func youtubeCaptionsScenarios(t *testing.T) []contractScenario {
	t.Helper()
	const metaJSON = `{"id":"AbCdEf12345","title":"Demo Video","language":"en","subtitles":{"en":[{"ext":"vtt","url":"https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=en&fmt=vtt"}]}}`
	const vtt = "WEBVTT\n\n00:00:00.000 --> 00:00:02.000\nFirst caption line.\n"
	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		if slices.Contains(args, "-J") {
			return metaJSON, "", 0, nil
		}
		if idx := slices.Index(args, "-o"); idx >= 0 && idx+1 < len(args) {
			dir := filepath.Dir(args[idx+1])
			if err := os.WriteFile(filepath.Join(dir, "AbCdEf12345.en.vtt"), []byte(vtt), 0o600); err != nil {
				return "", err.Error(), 1, err
			}
		}
		return "", "", 0, nil
	}
	step := steps.NewYouTubeCaptions(steps.WithYouTubeCommandRunner(runner))
	const videoURL = "https://www.youtube.com/watch?v=AbCdEf12345"
	return scenarios1(step, textDraft(videoURL, videoURL))
}
