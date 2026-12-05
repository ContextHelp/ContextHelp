package steps

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/storageutil"
)

// MetaTranscriptSegments is the draft metadata key holding the rune-offset to
// playback-timestamp map ([]map[string]any with start_rune, end_rune, start_ms,
// end_ms, and optional speaker) so downstream sectioning and compose citation
// anchors can map quote rune offsets back to [MM:SS] / [HH:MM:SS].
const MetaTranscriptSegments = "transcript_segments"

type AudioTranscriber struct {
	pipeline.BaseContract
	provider providers.TranscriptionProvider
}

func NewAudioTranscriber(opts ...func(*AudioTranscriber)) *AudioTranscriber {
	a := &AudioTranscriber{
		BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
			Binary:       true,
			Requires:     []string{"Source", "ContentType"},
			Produces:     []string{"RawContent", "Metadata", "Graph"},
			Capabilities: []string{"transcription"},
		}),
		provider: providers.NewStubTranscriptionProvider(),
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

func WithTranscriptionProvider(p providers.TranscriptionProvider) func(*AudioTranscriber) {
	return func(a *AudioTranscriber) { a.provider = p }
}

func (s *AudioTranscriber) Name() string { return "audio_transcriber" }

func (s *AudioTranscriber) Run(ctx context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}

	if s.provider == nil {
		return nil, pipeline.Permanent(fmt.Errorf(
			"audio_transcriber: no local transcription backend configured (%s)",
			providers.InstallHint("transcription"),
		))
	}
	if providers.IsFailed(s.provider) {
		_, perr := s.provider.Transcribe(ctx, "", providers.TranscribeOptions{})
		return nil, pipeline.Permanent(fmt.Errorf(
			"audio_transcriber: no local transcription backend: %w", perr,
		))
	}

	lang := transcriptionLanguageHint(draft.Metadata)

	src, err := pipeline.MediaPath(ctx, draft)
	if err != nil {
		return nil, fmt.Errorf("audio_transcriber: %w", err)
	}
	result, err := s.provider.Transcribe(ctx, src, providers.TranscribeOptions{
		Language: lang,
		Format:   draft.ContentType,
	})
	if err != nil {
		return nil, fmt.Errorf("audio_transcriber: %w", err)
	}

	fullText, spans := buildTranscriptSegmentMap(result.FullText, result.Segments)
	draft.RawContent = fullText
	draft.Metadata["transcription_provider"] = s.provider.Name()
	draft.Metadata["transcription_language"] = result.DetectedLanguage
	draft.Metadata["transcription_confidence"] = result.Confidence
	draft.Metadata["_raw_segments"] = result.Segments
	if len(spans) > 0 {
		draft.Metadata[MetaTranscriptSegments] = spansToMetadata(spans)
	}

	if m := representation.ModelOf(s.provider); m != "" {
		draft.Metadata["transcription_model"] = m
	}

	// Emit one transcript representation node per segment when ID is set.
	// There is no root summary holding the full text: the segments are the
	// text, and a copy of it would be indexed twice.
	if draft.ID == "" {
		return draft, nil
	}
	emitTranscriptSpans(draft, spans, s.provider.Name(),
		representation.ModelOf(s.provider), representation.ConfidenceOf(result.Confidence))
	return draft, nil
}

// transcriptionLanguageHint resolves the language hint for local STT in
// priority order: explicit language_hint, collection settings language
// (data.collection.language), collection_language, language, feed_language.
func transcriptionLanguageHint(md map[string]any) string {
	if md == nil {
		return ""
	}
	if v, _ := md["language_hint"].(string); strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if v := collectionSetting(md, storageutil.CollectionLanguageKey); v != "" {
		return v
	}
	for _, k := range []string{"collection_language", "language", "feed_language"} {
		if v, _ := md[k].(string); strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type transcriptSpan struct {
	startRune int
	endRune   int
	startMS   int64
	endMS     int64
	text      string
	speaker   string
}

// buildTranscriptSegmentMap aligns timed transcript segments to rune offsets in
// fullText. When every non-empty segment appears sequentially in fullText, its
// exact rune span in fullText is recorded. Otherwise fullText is assembled by
// joining the non-empty segments with single spaces so every recorded rune
// range [startRune, endRune) indexes the exact segment runes in RawContent.
func buildTranscriptSegmentMap(fullText string, segs []providers.TranscriptSegment) (string, []transcriptSpan) {
	if len(segs) == 0 {
		return fullText, nil
	}

	if fullText != "" {
		if spans, ok := alignSegmentsInText(fullText, segs); ok {
			return fullText, spans
		}
	}

	var b strings.Builder
	spans := make([]transcriptSpan, 0, len(segs))
	runePos := 0
	for _, seg := range segs {
		txt := strings.TrimSpace(seg.Text)
		if txt == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
			runePos++
		}
		startRune := runePos
		nRunes := utf8.RuneCountInString(txt)
		b.WriteString(txt)
		runePos += nRunes
		startMS, endMS := clampSpan(seg.StartTime.Milliseconds(), seg.EndTime.Milliseconds())
		spans = append(spans, transcriptSpan{
			startRune: startRune,
			endRune:   runePos,
			startMS:   startMS,
			endMS:     endMS,
			text:      txt,
			speaker:   seg.Speaker,
		})
	}
	if len(spans) == 0 {
		return fullText, nil
	}
	return b.String(), spans
}

func alignSegmentsInText(fullText string, segs []providers.TranscriptSegment) ([]transcriptSpan, bool) {
	spans := make([]transcriptSpan, 0, len(segs))
	bytePos := 0
	runePos := 0
	for _, seg := range segs {
		txt := strings.TrimSpace(seg.Text)
		if txt == "" {
			continue
		}
		rel := strings.Index(fullText[bytePos:], txt)
		if rel < 0 {
			return nil, false
		}
		runePos += utf8.RuneCountInString(fullText[bytePos : bytePos+rel])
		startRune := runePos
		nRunes := utf8.RuneCountInString(txt)
		endRune := startRune + nRunes
		bytePos += rel + len(txt)
		runePos = endRune
		startMS, endMS := clampSpan(seg.StartTime.Milliseconds(), seg.EndTime.Milliseconds())
		spans = append(spans, transcriptSpan{
			startRune: startRune,
			endRune:   endRune,
			startMS:   startMS,
			endMS:     endMS,
			text:      txt,
			speaker:   seg.Speaker,
		})
	}
	if len(spans) == 0 {
		return nil, false
	}
	return spans, true
}

func spansToMetadata(spans []transcriptSpan) []map[string]any {
	out := make([]map[string]any, 0, len(spans))
	for _, sp := range spans {
		entry := map[string]any{
			"start_rune": sp.startRune,
			"end_rune":   sp.endRune,
			"start_ms":   sp.startMS,
			"end_ms":     sp.endMS,
		}
		if sp.speaker != "" {
			entry["speaker"] = sp.speaker
		}
		out = append(out, entry)
	}
	return out
}

// emitTranscriptSpans writes one transcript representation node per non-empty
// span, recording both timestamp anchors and rune offsets.
func emitTranscriptSpans(draft *storage.KnowledgeObject, spans []transcriptSpan, provider, model string, conf *float64) {
	for i, sp := range spans {
		emitLenient(draft, representation.Spec{
			Kind:       representation.Transcript,
			Label:      fmt.Sprintf("Segment %d", i+1),
			Content:    sp.text,
			Anchor:     representation.Anchor{}.WithSpan(sp.startMS, sp.endMS).WithSpeaker(sp.speaker),
			Provider:   provider,
			Model:      model,
			Confidence: conf,
			Extra: map[string]any{
				"start_rune": sp.startRune,
				"end_rune":   sp.endRune,
			},
		})
	}
}

// emitTranscript writes one transcript node per non-empty segment. A
// segment whose anchors are invalid is clamped; one Emit still refuses is
// skipped and recorded as transcript_error.
func emitTranscript(draft *storage.KnowledgeObject, segs []providers.TranscriptSegment, provider, model string, conf *float64) {
	for i, seg := range segs {
		if strings.TrimSpace(seg.Text) == "" {
			continue
		}
		start, end := clampSpan(seg.StartTime.Milliseconds(), seg.EndTime.Milliseconds())
		emitLenient(draft, representation.Spec{
			Kind:       representation.Transcript,
			Label:      fmt.Sprintf("Segment %d", i+1),
			Content:    seg.Text,
			Anchor:     representation.Anchor{}.WithSpan(start, end).WithSpeaker(seg.Speaker),
			Provider:   provider,
			Model:      model,
			Confidence: conf,
		})
	}
}
