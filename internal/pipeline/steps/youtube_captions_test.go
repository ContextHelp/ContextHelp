package steps

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
	"github.com/ideacrafterslabs/ctxt/internal/youtube"
)

// rollingYouTubeVTT mimics real YouTube automatic-caption WebVTT with
// overlapping rolling two-line cues and inline word timestamps.
const rollingYouTubeVTT = `WEBVTT
Kind: captions
Language: en

00:00:00.000 --> 00:00:03.200 align:start position:0%
Welcome<00:00:00.500><c> to</c><00:00:01.000><c> the</c><00:00:01.500><c> systems</c><00:00:02.000><c> workshop.</c>

00:00:03.200 --> 00:00:03.210 align:start position:0%
Welcome to the systems workshop.


00:00:03.210 --> 00:00:07.500 align:start position:0%
Welcome to the systems workshop.
Today<00:00:04.000><c> we</c><00:00:04.500><c> cover</c><00:00:05.000><c> local</c><00:00:06.000><c> transcripts.</c>

00:00:07.500 --> 00:00:11.000 align:start position:0%
Today we cover local transcripts.
Every<00:00:08.500><c> quote</c><00:00:09.000><c> keeps</c><00:00:09.500><c> its</c><00:00:10.000><c> timestamp.</c>
`

func TestYouTubeCaptionsContract(t *testing.T) {
	c := NewYouTubeCaptions().Contract()
	assertRequires(t, "youtube_captions", c, []string{})
	assertProduces(t, "youtube_captions", c, []string{"RawContent", "Sections", "Metadata", "Graph"})
	assertCapabilities(t, "youtube_captions", c, nil)
	if !slices.Equal(c.Resources, []string{pipeline.ResourceNetwork}) {
		t.Errorf("resources = %v, want [%s]", c.Resources, pipeline.ResourceNetwork)
	}
}

func newRollingVTTRunner(t *testing.T, metaJSON string, calls *[][]string, tmpDirSeen *string) providers.CommandRunner {
	t.Helper()
	return func(_ context.Context, name string, args ...string) (string, string, int, error) {
		*calls = append(*calls, append([]string{name}, args...))
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		if slices.Contains(args, "-J") {
			return metaJSON, "", 0, nil
		}
		idx := slices.Index(args, "-o")
		if idx < 0 || idx+1 >= len(args) {
			t.Fatalf("missing -o in %v", args)
		}
		*tmpDirSeen = filepath.Dir(args[idx+1])
		if err := os.WriteFile(filepath.Join(*tmpDirSeen, "AbCdEf12345.en.vtt"), []byte(rollingYouTubeVTT), 0o600); err != nil {
			t.Fatalf("write rolling vtt: %v", err)
		}
		return "", "", 0, nil
	}
}

func assertRollingVTTGraphNode0(t *testing.T, got *storage.KnowledgeObject, firstLine string) {
	t.Helper()
	nodes := transcriptNodes(got.Graph)
	if len(nodes) != 3 {
		t.Fatalf("transcript nodes = %d, want 3", len(nodes))
	}
	m0, _ := representation.MetaOf(nodes[0])
	if m0.Origin != representation.OriginSidecar || m0.StartMS == nil || *m0.StartMS != 0 || m0.EndMS == nil || *m0.EndMS != 3210 {
		t.Errorf("node 0 meta = %+v", m0)
	}
	if nodes[0].Metadata["start_rune"] != 0 || nodes[0].Metadata["end_rune"] != len([]rune(firstLine)) {
		t.Errorf("node 0 rune offsets = %+v", nodes[0].Metadata)
	}
}

func assertRollingVTTSegmentMap(t *testing.T, got *storage.KnowledgeObject, wantLines []string) {
	t.Helper()
	if len(got.Sections) != len(wantLines) {
		t.Fatalf("sections = %d, want %d", len(got.Sections), len(wantLines))
	}
	segMap, ok := got.Metadata[MetaTranscriptSegments].([]map[string]any)
	if !ok || len(segMap) != len(wantLines) {
		t.Fatalf("transcript_segments = %#v, want %d entries", got.Metadata[MetaTranscriptSegments], len(wantLines))
	}
	runes := []rune(got.RawContent)
	for i, wantLine := range wantLines {
		sr, _ := segMap[i]["start_rune"].(int)
		er, _ := segMap[i]["end_rune"].(int)
		if gotSlice := string(runes[sr:er]); gotSlice != wantLine {
			t.Errorf("segment %d runes[%d:%d] = %q, want %q", i, sr, er, gotSlice, wantLine)
		}
		if got.Sections[i].Metadata["start_rune"] != sr || got.Sections[i].Metadata["end_rune"] != er {
			t.Errorf("section %d rune metadata mismatch: %+v", i, got.Sections[i].Metadata)
		}
	}
}

func TestYouTubeCaptionsRollingVTTDedupAndSegmentMap(t *testing.T) {
	const metaJSON = `{
		"id": "AbCdEf12345",
		"title": "Systems Workshop",
		"description": "Episode show notes from YouTube.",
		"channel_id": "UCSHZKyawb77ixDdsGog4iWA",
		"channel": "Systems Lab",
		"language": "en",
		"duration": 612,
		"automatic_captions": {
			"en": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=en&kind=asr&fmt=vtt"}],
			"fr": [{"ext": "vtt", "url": "https://www.youtube.com/api/timedtext?v=AbCdEf12345&lang=en&kind=asr&tlang=fr&fmt=vtt"}]
		}
	}`

	var calls [][]string
	var tmpDirSeen string
	runner := newRollingVTTRunner(t, metaJSON, &calls, &tmpDirSeen)

	draft := &storage.KnowledgeObject{
		ID:         "obj-yt-1",
		Source:     "https://www.youtube.com/watch?v=AbCdEf12345",
		SourceKey:  "youtube:AbCdEf12345",
		RawContent: "https://www.youtube.com/watch?v=AbCdEf12345",
		Metadata: map[string]any{
			storageutil.MetadataDataKey: map[string]any{
				storageutil.CollectionDataKey: map[string]any{
					storageutil.CollectionLanguageKey: "fr", // auto-translated fr must be rejected; falls back to en!
				},
				storageutil.FeedItemDataKey: map[string]any{
					"title":      "Atom Title",
					"video_id":   "AbCdEf12345",
					"show_notes": "Atom media:description show notes.",
				},
			},
		},
	}

	ctx := providers.WithCommandRunner(context.Background(), runner)
	got, err := NewYouTubeCaptions().Run(ctx, draft)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	// Verify --skip-download on every yt-dlp metadata/caption invocation and temp dir cleanup.
	if len(calls) != 3 {
		t.Fatalf("yt-dlp calls = %d, want 3", len(calls))
	}
	for i := 1; i < len(calls); i++ {
		if !slices.Contains(calls[i], "--skip-download") {
			t.Errorf("call %d missing --skip-download: %v", i, calls[i])
		}
	}
	if _, err := os.Stat(tmpDirSeen); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temp dir %s not cleaned up (err=%v)", tmpDirSeen, err)
	}

	// Verify rolling cues deduplicated via internal/subtitle into 3 unique spoken lines.
	wantLines := []string{
		"Welcome to the systems workshop.",
		"Today we cover local transcripts.",
		"Every quote keeps its timestamp.",
	}
	if got.RawContent != strings.Join(wantLines, "\n") {
		t.Fatalf("RawContent = %q, want %q", got.RawContent, strings.Join(wantLines, "\n"))
	}
	if strings.Contains(got.RawContent, "Atom media:description") {
		t.Error("show_notes must stay in metadata, never transcript body")
	}

	// Verify origin: sidecar transcript nodes + start_ms/end_ms + start_rune/end_rune.
	assertRollingVTTGraphNode0(t, got, wantLines[0])

	// Verify flat sections and MetaTranscriptSegments rune-offset map.
	assertRollingVTTSegmentMap(t, got, wantLines)

	// Verify provenance & preserved show notes.
	if got.Metadata[MetaTranscriptStatus] != TranscriptStatusAvailable {
		t.Errorf("transcript_status = %v", got.Metadata[MetaTranscriptStatus])
	}
	if got.Metadata["caption_track_lang"] != "en" || got.Metadata["caption_track_kind"] != string(youtube.TrackAutomatic) {
		t.Errorf("caption track metadata = lang:%v kind:%v", got.Metadata["caption_track_lang"], got.Metadata["caption_track_kind"])
	}
	if got.Metadata["show_notes"] != "Atom media:description show notes." {
		t.Errorf("show_notes = %v", got.Metadata["show_notes"])
	}
	if got.Metadata["title"] != "Atom Title" {
		t.Errorf("title = %v, want Atom Title preserved", got.Metadata["title"])
	}
}

func TestYouTubeCaptionsNoCaptionsSafeDownstream(t *testing.T) {
	const metaJSON = `{
		"id": "NoCap123456",
		"title": "Ambient Music Video",
		"description": "Music description that must stay metadata only.",
		"channel_id": "UCmusic01",
		"language": "en",
		"subtitles": {},
		"automatic_captions": {}
	}`

	runner := func(_ context.Context, _ string, args ...string) (string, string, int, error) {
		if slices.Equal(args, []string{"--version"}) {
			return "2026.11.23\n", "", 0, nil
		}
		return metaJSON, "", 0, nil
	}

	draft := &storage.KnowledgeObject{
		ID:         "obj-yt-nocap",
		Source:     "https://www.youtube.com/watch?v=NoCap123456",
		SourceKey:  "youtube:NoCap123456",
		RawContent: "https://www.youtube.com/watch?v=NoCap123456",
	}

	ctx := providers.WithCommandRunner(context.Background(), runner)
	for _, st := range []pipeline.PipelineStep{
		NewYouTubeCaptions(),
		NewSectioner(),
		NewTagger(),
		NewEmbeddingGenerator(nil, nil),
	} {
		var err error
		draft, err = st.Run(ctx, draft)
		if err != nil {
			t.Fatalf("step %s failed on caption-less video: %v", st.Name(), err)
		}
	}

	if draft.RawContent != "" {
		t.Errorf("RawContent = %q, want empty string", draft.RawContent)
	}
	if len(draft.Sections) != 0 {
		t.Errorf("Sections = %+v, want 0 sections", draft.Sections)
	}
	if len(transcriptNodes(draft.Graph)) != 0 {
		t.Errorf("unexpected transcript graph nodes: %+v", draft.Graph)
	}
	if draft.Metadata[MetaTranscriptStatus] != TranscriptStatusNoTranscript {
		t.Errorf("transcript_status = %v, want no_transcript", draft.Metadata[MetaTranscriptStatus])
	}
	if draft.Metadata[MetaTranscriptReason] != TranscriptReasonNoCaptions {
		t.Errorf("transcript_reason = %v, want no_captions", draft.Metadata[MetaTranscriptReason])
	}
	if draft.Metadata["no_transcript"] != true {
		t.Errorf("no_transcript = %v, want true", draft.Metadata["no_transcript"])
	}
	if draft.Metadata["title"] != "Ambient Music Video" || draft.Metadata["video_id"] != "NoCap123456" {
		t.Errorf("metadata missing video fields: %+v", draft.Metadata)
	}
	if draft.Metadata["description"] != "Music description that must stay metadata only." {
		t.Errorf("description = %v", draft.Metadata["description"])
	}
}

func TestYouTubeCaptionsErrorClassificationAndVersionCheck(t *testing.T) {
	const stderrMarker = "unfiltered-stderr-detail"

	cases := []struct {
		name      string
		runner    providers.CommandRunner
		wantErr   error
		permanent bool
	}{
		{
			name: "outdated yt-dlp is permanent with min version",
			runner: func(_ context.Context, _ string, _ ...string) (string, string, int, error) {
				return "2026.10.01\n", "", 0, nil
			},
			wantErr:   youtube.ErrYTDLPOutdated,
			permanent: true,
		},
		{
			name: "404 video unavailable is permanent without raw stderr",
			runner: func(_ context.Context, _ string, args ...string) (string, string, int, error) {
				if slices.Equal(args, []string{"--version"}) {
					return "2026.11.23\n", "", 0, nil
				}
				return "", "ERROR: [youtube] missing: Video unavailable " + stderrMarker, 1, errors.New("exit status 1")
			},
			wantErr:   youtube.ErrNotFound,
			permanent: true,
		},
		{
			name: "network error is transient without raw stderr",
			runner: func(_ context.Context, _ string, args ...string) (string, string, int, error) {
				if slices.Equal(args, []string{"--version"}) {
					return "2026.11.23\n", "", 0, nil
				}
				return "", "ERROR: Unable to connect to proxy " + stderrMarker, 1, errors.New("exit status 1")
			},
			wantErr:   youtube.ErrNetwork,
			permanent: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			draft := &storage.KnowledgeObject{
				ID:         "obj-yt-err",
				Source:     "https://www.youtube.com/watch?v=AbCdEf12345",
				RawContent: "https://www.youtube.com/watch?v=AbCdEf12345",
			}
			_, err := NewYouTubeCaptions(WithYouTubeCommandRunner(tc.runner)).Run(context.Background(), draft)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if pipeline.IsPermanent(err) != tc.permanent {
				t.Errorf("IsPermanent = %v, want %v (err=%v)", pipeline.IsPermanent(err), tc.permanent, err)
			}
			if strings.Contains(err.Error(), stderrMarker) {
				t.Errorf("error leaked raw stderr: %v", err)
			}
		})
	}
}
