package builtins

import (
	"path/filepath"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/subtitle"
)

const subtitleImportPipeline = "subtitle.import"

func init() {
	// The pipeline for a captured .vtt or .srt file: cues become transcript
	// nodes (origin sidecar) as ASR segments do in audio.transcribe, with no
	// transcription provider and no aligner (the importer writes the flat
	// sections itself). It has no extension rule: subtitleDetector picks it,
	// looking at the content too.
	MustRegister(subtitleImportPipeline, Def{
		Description: "Subtitle and transcript sidecar import pipeline",
		Steps:       []string{"filereader", "subtitle_importer", "sectioner", "tagger", "doc_language", "entity_extractor", "entity_resolver", "claim_extractor", "embedding"},
	})
}

// subtitleDetector selects subtitle.import for a local .vtt or .srt file
// that is one: a WebVTT file starts with the WEBVTT signature, a SubRip file
// shows a timing line near the top. A file with the extension that is not a
// subtitle is delegated, to be selected as before. When there is no content
// at selection time (a path read later by the file reader) the extension is
// trusted. URLs are delegated: no URL pipeline imports subtitles.
func subtitleDetector() pipeline.Detector {
	return pipeline.DetectorFunc(func(in pipeline.DetectInput) (string, error) {
		lower := strings.ToLower(in.Source)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			return "", pipeline.ErrDelegate
		}
		var f subtitle.Format
		switch filepath.Ext(lower) {
		case ".vtt":
			f = subtitle.VTT
		case ".srt":
			f = subtitle.SRT
		default:
			return "", pipeline.ErrDelegate
		}
		if in.Content != "" && !subtitle.LooksLike(f, in.Content) {
			return "", pipeline.ErrDelegate
		}
		return subtitleImportPipeline, nil
	})
}
