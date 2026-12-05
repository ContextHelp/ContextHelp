package steps

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/unicode"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/subtitle"
)

// SubtitleImport is what ImportSubtitles made from one subtitle file.
type SubtitleImport struct {
	// Nodes are the transcript nodes added to the draft's graph; empty when
	// the draft has no object ID yet.
	Nodes []storage.GraphNode
	// Segments are the cues as the audio pipeline's segments, for the steps
	// after the transcriber.
	Segments []providers.TranscriptSegment
	// Text is the cue text joined by newlines, aligned to spans' rune offsets.
	Text string
	// Skipped is the number of cues the parser dropped as unusable.
	Skipped int

	spans []transcriptSpan
}

// ErrNoUsableCue is returned when data holds blocks but none is a usable
// cue: every one was skipped.
var ErrNoUsableCue = errors.New("subtitle: no usable cue")

// ImportSubtitles parses data as format f and emits one transcript node per
// cue on draft, as the audio transcriber does for ASR segments, with
// origin sidecar and rune-offset anchors. It reads no file and runs no tool,
// so a caller that holds caption bytes in memory can use it. A file with no
// cue and no skipped block (header-only automatic captions of a silent video)
// is valid and yields nothing; one whose blocks were all skipped is
// ErrNoUsableCue.
func ImportSubtitles(draft *storage.KnowledgeObject, data []byte, f subtitle.Format) (SubtitleImport, error) {
	res, err := subtitle.Parse(data, f)
	if err != nil {
		return SubtitleImport{}, err
	}
	if len(res.Cues) == 0 && res.Skipped > 0 {
		return SubtitleImport{}, fmt.Errorf("%w (%d blocks skipped)", ErrNoUsableCue, res.Skipped)
	}
	imp := SubtitleImport{
		Skipped:  res.Skipped,
		Segments: make([]providers.TranscriptSegment, 0, len(res.Cues)),
		spans:    make([]transcriptSpan, 0, len(res.Cues)),
	}
	texts := make([]string, 0, len(res.Cues))
	runePos := 0
	for i, c := range res.Cues {
		if i > 0 {
			runePos++ // "\n" separator between cues in Text
		}
		startRune := runePos
		endRune := startRune + utf8.RuneCountInString(c.Text)
		runePos = endRune

		startMS, endMS := clampSpan(c.Start.Milliseconds(), c.End.Milliseconds())
		imp.Segments = append(imp.Segments, providers.TranscriptSegment{
			StartTime: c.Start, EndTime: c.End, Text: c.Text, Speaker: c.Speaker,
		})
		imp.spans = append(imp.spans, transcriptSpan{
			startRune: startRune,
			endRune:   endRune,
			startMS:   startMS,
			endMS:     endMS,
			text:      c.Text,
			speaker:   c.Speaker,
		})
		texts = append(texts, c.Text)

		extra := map[string]any{
			"start_rune": startRune,
			"end_rune":   endRune,
		}
		if c.SpeakerInferred {
			extra["speaker_inferred"] = true
		}
		if c.SpanEstimated {
			extra["span_estimated"] = true
		}
		n, err := representation.Emit(draft, representation.Spec{
			Kind:    representation.Transcript,
			Label:   fmt.Sprintf("Segment %d", i+1),
			Content: c.Text,
			Anchor: representation.Anchor{}.
				WithSpan(startMS, endMS).WithSpeaker(c.Speaker),
			Origin: representation.OriginSidecar,
			Extra:  extra,
		})
		switch {
		case errors.Is(err, representation.ErrNoObjectID):
		case err != nil:
			recordRepresentationError(draft, representation.Transcript, err)
		default:
			imp.Nodes = append(imp.Nodes, n)
		}
	}
	imp.Text = strings.Join(texts, "\n")
	return imp, nil
}

// applySubtitleImport populates draft.RawContent, flat timed draft.Sections,
// and draft.Metadata (including MetaTranscriptSegments) from a SubtitleImport.
func applySubtitleImport(draft *storage.KnowledgeObject, imp SubtitleImport, f subtitle.Format) {
	if len(imp.Segments) > 0 {
		sections := make([]storage.Section, 0, len(imp.Segments))
		for i, seg := range imp.Segments {
			sec := transcriptSection(i, seg)
			if i < len(imp.spans) {
				sec.Metadata["start_rune"] = imp.spans[i].startRune
				sec.Metadata["end_rune"] = imp.spans[i].endRune
			}
			sections = append(sections, sec)
		}
		draft.Sections = sections
	} else {
		draft.Sections = nil
	}
	draft.RawContent = imp.Text
	if draft.Metadata == nil {
		draft.Metadata = make(map[string]any)
	}
	draft.Metadata["subtitle_format"] = string(f)
	if len(imp.spans) > 0 {
		draft.Metadata[MetaTranscriptSegments] = spansToMetadata(imp.spans)
	}
	if len(imp.Segments) == 0 {
		draft.Metadata["subtitle_no_cues"] = true
	}
	if imp.Skipped > 0 {
		draft.Metadata["subtitle_cues_skipped"] = imp.Skipped
	}
}

// SubtitleImporter turns a captured .vtt or .srt file (its text in
// RawContent) into transcript nodes and the flat sections that go with
// them, so a sidecar transcript is indexed as an ASR one is. It takes no
// part in speaker matching by span: its nodes carry the speakers the file
// names, and nothing rewrites them. It runs on non-UTF-8 content (a
// Windows-1252 or UTF-16 file) and decodes it itself.
type SubtitleImporter struct {
	pipeline.BaseContract
}

func NewSubtitleImporter() *SubtitleImporter {
	return &SubtitleImporter{BaseContract: pipeline.NewBaseContract(pipeline.StepContract{
		Binary:   true,
		Requires: []string{"RawContent"},
		Produces: []string{"RawContent", "Sections", "Metadata", "Graph"},
	})}
}

func (s *SubtitleImporter) Name() string { return "subtitle_importer" }

func (s *SubtitleImporter) Run(_ context.Context, draft *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	draft.RawContent = decodeUTF16BOM(draft.RawContent)
	text, err := textInput("subtitle_importer", draft)
	if err != nil {
		return nil, err
	}
	f, ok := subtitle.Detect(draft.Source, draft.ContentType, []byte(text))
	if !ok {
		return nil, pipeline.Permanent(fmt.Errorf("subtitle_importer: %q is not a WebVTT or SubRip file", draft.Source))
	}
	imp, err := ImportSubtitles(draft, []byte(text), f)
	if err != nil {
		return nil, pipeline.Permanent(fmt.Errorf("subtitle_importer: %w", err))
	}
	applySubtitleImport(draft, imp, f)
	return draft, nil
}

// decodeUTF16BOM decodes content that starts with a UTF-16 byte order
// mark; anything else is returned as it is.
func decodeUTF16BOM(s string) string {
	if !strings.HasPrefix(s, "\xff\xfe") && !strings.HasPrefix(s, "\xfe\xff") {
		return s
	}
	out, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewDecoder().String(s)
	if err != nil {
		return s
	}
	return out
}
