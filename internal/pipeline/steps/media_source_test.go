package steps

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// pathProbe records the file a provider is handed and what it holds.
type pathProbe struct {
	path string
	data []byte
}

func (p *pathProbe) see(path string) {
	p.path = path
	p.data, _ = os.ReadFile(path)
}

type probeTranscriber struct{ *pathProbe }

func (probeTranscriber) Name() string { return "probe" }
func (p probeTranscriber) Transcribe(_ context.Context, path string, _ providers.TranscribeOptions) (*providers.TranscriptResult, error) {
	p.see(path)
	return &providers.TranscriptResult{FullText: "words"}, nil
}

type probeDiarizer struct{ *pathProbe }

func (probeDiarizer) Name() string { return "probe" }
func (p probeDiarizer) Diarize(_ context.Context, path string, segs []providers.TranscriptSegment) (*providers.DiarizedResult, error) {
	p.see(path)
	return &providers.DiarizedResult{Segments: segs, SpeakerCount: 1}, nil
}

type probeDoc struct {
	*providers.StubDocumentProvider
	*pathProbe
}

func (probeDoc) Name() string { return "probe" }
func (p probeDoc) ExtractPDF(_ context.Context, path string) (*providers.DocumentResult, error) {
	p.see(path)
	return &providers.DocumentResult{FullText: "page", PageCount: 1}, nil
}
func (p probeDoc) ExtractOffice(ctx context.Context, path string) (*providers.DocumentResult, error) {
	return p.ExtractPDF(ctx, path)
}

type probeVideo struct {
	*providers.StubVideoProvider
	*pathProbe
}

func (probeVideo) Name() string { return "probe" }
func (p probeVideo) ExtractAudio(_ context.Context, path, outDir string) (*providers.ExtractedAudio, error) {
	p.see(path)
	return &providers.ExtractedAudio{Path: filepath.Join(outDir, "audio.wav"), Format: "wav"}, nil
}

type probeFrames struct{ *pathProbe }

func (probeFrames) Name() string { return "probe" }
func (p probeFrames) ExtractFrames(_ context.Context, src providers.MediaSource, _ providers.FrameOptions, yield providers.FrameYield) error {
	if lf, ok := src.(providers.LocalFileSource); ok {
		p.see(lf.LocalPath())
	}
	return yield(providers.Frame{Index: 0, ContentType: "image/png", Data: []byte{1}})
}

// TestMediaStepsNeverOpenDraftSource runs every step that reads media
// against a draft whose Source is a real file holding other bytes. Each
// provider must get a different path, under the run's scratch space, that
// holds the captured media: draft.Source is a label and is never opened.
func TestMediaStepsNeverOpenDraftSource(t *testing.T) {
	probes := map[string]struct {
		run func(ctx context.Context, d *storage.KnowledgeObject, p *pathProbe) error
		sub string
	}{
		"audio_transcriber": {run: func(ctx context.Context, d *storage.KnowledgeObject, p *pathProbe) error {
			_, err := NewAudioTranscriber(WithTranscriptionProvider(probeTranscriber{p})).Run(ctx, d)
			return err
		}},
		"speaker_diarizer": {run: func(ctx context.Context, d *storage.KnowledgeObject, p *pathProbe) error {
			_, err := NewSpeakerDiarizer(true, WithDiarizationProvider(probeDiarizer{p})).Run(ctx, d)
			return err
		}},
		"pdf_extractor": {sub: subtypePDF, run: func(ctx context.Context, d *storage.KnowledgeObject, p *pathProbe) error {
			_, err := NewPDFExtractor(WithDocumentProvider(probeDoc{providers.NewStubDocumentProvider(), p})).Run(ctx, d)
			return err
		}},
		"office_extractor": {sub: "office", run: func(ctx context.Context, d *storage.KnowledgeObject, p *pathProbe) error {
			_, err := NewOfficeExtractor(WithOfficeDocumentProvider(probeDoc{providers.NewStubDocumentProvider(), p})).Run(ctx, d)
			return err
		}},
		"audio_extractor": {run: func(ctx context.Context, d *storage.KnowledgeObject, p *pathProbe) error {
			_, err := NewAudioExtractor(WithVideoProvider(probeVideo{providers.NewStubVideoProvider(), p})).Run(ctx, d)
			return err
		}},
		"frame_sampler": {run: func(ctx context.Context, d *storage.KnowledgeObject, p *pathProbe) error {
			_, err := NewFrameSampler(WithFrameProvider(probeFrames{p})).Run(ctx, d)
			return err
		}},
	}
	for name, tc := range probes {
		t.Run(name, func(t *testing.T) {
			srcDir := t.TempDir()
			source := filepath.Join(srcDir, "user.bin")
			if err := os.WriteFile(source, []byte("the user's own file, not the capture"), 0o600); err != nil {
				t.Fatal(err)
			}
			d := &storage.KnowledgeObject{Source: source, Subtype: tc.sub}
			ctx := mediaCtx(t, d)
			p := &pathProbe{}
			if err := tc.run(ctx, d, p); err != nil {
				t.Fatal(err)
			}
			if p.path == "" {
				t.Fatal("provider was never handed a path")
			}
			if p.path == source || filepath.Dir(p.path) == srcDir {
				t.Errorf("provider got the user's path %s", p.path)
			}
			if !bytes.Equal(p.data, []byte(testMedia)) {
				t.Errorf("provider's file holds %q, not the captured media", p.data)
			}
		})
	}
}
