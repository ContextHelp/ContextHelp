package steps

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

func TestAudioTranscriberSetsTranscript(t *testing.T) {
	step := NewAudioTranscriber()
	draft := &storage.KnowledgeObject{
		Source:      "/tmp/test.mp3",
		ContentType: "audio/mpeg",
	}
	got, err := step.Run(mediaCtx(t, draft), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.RawContent == "" {
		t.Error("RawContent is empty after transcription")
	}
	if got.Metadata["transcription_provider"] != "stub" {
		t.Errorf("provider: %v", got.Metadata["transcription_provider"])
	}
}

func TestAudioTranscriberEmitsGraphNodes(t *testing.T) {
	step := NewAudioTranscriber()
	draft := &storage.KnowledgeObject{
		ID:          "obj-audio-001",
		Source:      "/tmp/test.mp3",
		ContentType: "audio/mpeg",
	}
	got, err := step.Run(mediaCtx(t, draft), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.Graph == nil {
		t.Fatal("graph is nil; expected nodes")
	}
	var sections []*storage.GraphNode
	for i := range got.Graph.Nodes {
		if got.Graph.Nodes[i].NodeType == storage.NodeTypeSection {
			sections = append(sections, &got.Graph.Nodes[i])
		}
	}
	if len(sections) == 0 {
		t.Fatal("expected at least one section node for transcript segments")
	}
	if sections[0].Metadata["representation"] != "transcript" {
		t.Errorf("section representation: %v", sections[0].Metadata)
	}
	if sections[0].Label == "" {
		t.Error("section node label should not be empty")
	}
}

func TestAudioTranscriberNoGraphWithoutID(t *testing.T) {
	step := NewAudioTranscriber()
	draft := &storage.KnowledgeObject{
		Source:      "/tmp/test.mp3",
		ContentType: "audio/mpeg",
	}
	got, err := step.Run(mediaCtx(t, draft), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got.Graph != nil && len(got.Graph.Nodes) > 0 {
		t.Error("expected no graph nodes when ID is empty")
	}
}

type recordingSTT struct {
	gotOpts providers.TranscribeOptions
	result  *providers.TranscriptResult
}

func (r *recordingSTT) Name() string { return "whisper-local-test" }
func (r *recordingSTT) Transcribe(_ context.Context, _ string, opts providers.TranscribeOptions) (*providers.TranscriptResult, error) {
	r.gotOpts = opts
	return r.result, nil
}

func TestAudioTranscriberLanguageHintAndRuneSegmentMap(t *testing.T) {
	stt := &recordingSTT{
		result: &providers.TranscriptResult{
			FullText: "Bonjour café. Deuxième phrase ici.",
			Segments: []providers.TranscriptSegment{
				{StartTime: 0, EndTime: 4500 * time.Millisecond, Text: "Bonjour café.", Speaker: "Host"},
				{StartTime: 4500 * time.Millisecond, EndTime: 11200 * time.Millisecond, Text: "Deuxième phrase ici."},
			},
			DetectedLanguage: "fr",
			Confidence:       0.92,
		},
	}

	step := NewAudioTranscriber(WithTranscriptionProvider(stt))
	draft := &storage.KnowledgeObject{
		ID:          "obj-pod-fr",
		Source:      "https://pod.example/ep1.mp3",
		ContentType: "audio/mpeg",
		Metadata: map[string]any{
			storageutil.MetadataDataKey: map[string]any{
				storageutil.CollectionDataKey: map[string]any{
					storageutil.CollectionLanguageKey: "fr",
				},
			},
		},
	}

	got, err := step.Run(mediaCtx(t, draft), draft)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if stt.gotOpts.Language != "fr" {
		t.Errorf("forwarded language = %q, want fr", stt.gotOpts.Language)
	}

	spans, ok := got.Metadata[MetaTranscriptSegments].([]map[string]any)
	if !ok || len(spans) != 2 {
		t.Fatalf("transcript_segments = %#v, want 2 spans", got.Metadata[MetaTranscriptSegments])
	}
	runes := []rune(got.RawContent)
	wantTexts := []string{"Bonjour café.", "Deuxième phrase ici."}
	wantStarts := []int64{0, 4500}
	wantEnds := []int64{4500, 11200}
	for i, sp := range spans {
		sr := sp["start_rune"].(int)
		er := sp["end_rune"].(int)
		if gotSub := string(runes[sr:er]); gotSub != wantTexts[i] {
			t.Errorf("span[%d] runes[%d:%d] = %q, want %q", i, sr, er, gotSub, wantTexts[i])
		}
		if sp["start_ms"] != wantStarts[i] || sp["end_ms"] != wantEnds[i] {
			t.Errorf("span[%d] ms = %v..%v, want %d..%d", i, sp["start_ms"], sp["end_ms"], wantStarts[i], wantEnds[i])
		}
	}

	// Verify graph transcript nodes also carry start_rune / end_rune alongside start_ms / end_ms.
	var foundNodes int
	for _, n := range got.Graph.Nodes {
		if n.NodeType == storage.NodeTypeSection && n.Metadata["representation"] == "transcript" {
			foundNodes++
			if _, ok := n.Metadata["start_rune"]; !ok {
				t.Errorf("node %s missing start_rune: %v", n.ID, n.Metadata)
			}
			if _, ok := n.Metadata["start_ms"]; !ok {
				t.Errorf("node %s missing start_ms: %v", n.ID, n.Metadata)
			}
		}
	}
	if foundNodes != 2 {
		t.Errorf("expected 2 transcript nodes, got %d", foundNodes)
	}
}

func TestAudioTranscriberMissingLocalBackendFailsLoudly(t *testing.T) {
	step := NewAudioTranscriber(WithTranscriptionProvider(nil))
	draft := &storage.KnowledgeObject{
		ID:          "obj-no-stt",
		Source:      "https://pod.example/ep.mp3",
		ContentType: "audio/mpeg",
	}
	_, err := step.Run(mediaCtx(t, draft), draft)
	if err == nil {
		t.Fatal("expected error when transcription provider is nil")
	}
	if !strings.Contains(err.Error(), "no local transcription backend") {
		t.Errorf("error = %q, want substring %q", err.Error(), "no local transcription backend")
	}
	var perm *pipeline.PermanentError
	if !errors.As(err, &perm) {
		t.Errorf("expected PermanentError, got %T", err)
	}
}
