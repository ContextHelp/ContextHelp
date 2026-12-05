package steps

import (
	"context"
	"testing"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/unicode"

	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/providers"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// The aligner's output for an ASR object, pinned as literals so extracting
// its section builder cannot change it.
func TestTimestampAlignerSectionsGolden(t *testing.T) {
	segs := []providers.TranscriptSegment{
		{StartTime: 0, EndTime: 2e9, Text: "first", Speaker: "A"},
		{StartTime: 2e9, EndTime: 4e9, Text: "second"},
	}
	d := &storage.KnowledgeObject{ID: "asr1", Metadata: map[string]any{
		"_raw_segments": segs, "transcription_provider": "stub",
	}}
	got, err := NewTimestampAligner().Run(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	want := []storage.Section{
		{Title: "Segment 1", Content: "first", Order: 0, Metadata: map[string]any{
			"start_time": "0s", "end_time": "2s", "start_ms": int64(0), "end_ms": int64(2000),
			"representation": "transcript", "speaker": "A"}},
		{Title: "Segment 2", Content: "second", Order: 1, Metadata: map[string]any{
			"start_time": "2s", "end_time": "4s", "start_ms": int64(2000), "end_ms": int64(4000),
			"representation": "transcript"}},
	}
	if len(got.Sections) != 2 {
		t.Fatalf("sections = %+v", got.Sections)
	}
	for i, w := range want {
		g := got.Sections[i]
		if g.Title != w.Title || g.Content != w.Content || g.Order != w.Order || len(g.Metadata) != len(w.Metadata) {
			t.Fatalf("section %d = %+v, want %+v", i, g, w)
		}
		for k, v := range w.Metadata {
			if g.Metadata[k] != v {
				t.Errorf("section %d metadata %s = %v, want %v", i, k, g.Metadata[k], v)
			}
		}
	}
}

func runImporter(t *testing.T, d *storage.KnowledgeObject) (*storage.KnowledgeObject, error) {
	t.Helper()
	return NewSubtitleImporter().Run(context.Background(), d)
}

func TestSubtitleImporterWindows1252(t *testing.T) {
	// "café" with 0xE9: invalid UTF-8.
	srt := "1\n00:00:01,000 --> 00:00:02,000\ncaf\xe9 ouvert\n"
	got, err := runImporter(t, &storage.KnowledgeObject{ID: "o", Source: "a.srt", RawContent: srt})
	if err != nil {
		t.Fatal(err)
	}
	n := transcriptNodes(got.Graph)
	if len(n) != 1 || n[0].Content != "café ouvert" {
		t.Fatalf("nodes = %+v", n)
	}
	if got.Metadata[MetaCharsetGuessed] != true {
		t.Error("charset_guessed not recorded")
	}
}

func TestSubtitleImporterUTF16WithBOM(t *testing.T) {
	const text = "1\n00:00:01,000 --> 00:00:02,000\nhello wörld\n"
	for name, enc := range map[string]encoding.Encoding{
		"le": unicode.UTF16(unicode.LittleEndian, unicode.UseBOM),
		"be": unicode.UTF16(unicode.BigEndian, unicode.UseBOM),
	} {
		b, err := enc.NewEncoder().String(text)
		if err != nil {
			t.Fatal(err)
		}
		got, err := runImporter(t, &storage.KnowledgeObject{ID: "o", Source: "a.srt", RawContent: b})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if n := transcriptNodes(got.Graph); len(n) != 1 || n[0].Content != "hello wörld" {
			t.Errorf("%s: nodes = %+v", name, n)
		}
	}
}

func TestSubtitleImporterNULIsPermanent(t *testing.T) {
	_, err := runImporter(t, &storage.KnowledgeObject{ID: "o", Source: "a.srt",
		RawContent: "1\n00:00:01,000 --> 00:00:02,000\nhel\x00lo\n"})
	if err == nil || !pipeline.IsPermanent(err) {
		t.Fatalf("err = %v, want a permanent error", err)
	}
}

// A step that does not declare Binary is skipped on non-UTF-8 content, so
// the contract must let the importer see it.
func TestSubtitleImporterRunsOnNonUTF8InAPipeline(t *testing.T) {
	d := &storage.KnowledgeObject{ID: "o", Source: "a.srt", RawContent: "1\n00:00:01,000 --> 00:00:02,000\nna\xefve\n"}
	out, err := pipeline.RunSteps(context.Background(), &pipeline.Pipeline{Steps: []pipeline.PipelineStep{NewSubtitleImporter()}}, d)
	if err != nil {
		t.Fatal(err)
	}
	if n := transcriptNodes(out.Graph); len(n) != 1 || n[0].Content != "naïve" {
		t.Fatalf("nodes = %+v", n)
	}
}

func TestSubtitleImporterNotASubtitleIsPermanent(t *testing.T) {
	for name, d := range map[string]*storage.KnowledgeObject{
		"no format":       {ID: "o", Source: "notes.txt", RawContent: "just prose"},
		"vtt without sig": {ID: "o", Source: "a.vtt", RawContent: "no header here\n"},
		"srt, no timing":  {ID: "o", Source: "a.srt", RawContent: "some prose\n\nmore prose\n"},
	} {
		_, err := runImporter(t, d)
		if err == nil || !pipeline.IsPermanent(err) {
			t.Errorf("%s: err = %v, want a permanent error", name, err)
		}
	}
}

func TestSubtitleImporterValidFileWithNoCues(t *testing.T) {
	for name, in := range map[string]struct{ src, raw string }{
		"vtt": {"a.vtt", "WEBVTT\nKind: captions\nLanguage: en\n\n"},
		"srt": {"a.srt", ""},
	} {
		got, err := runImporter(t, &storage.KnowledgeObject{ID: "o", Source: in.src, RawContent: in.raw})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(transcriptNodes(got.Graph)) != 0 || len(got.Sections) != 0 || got.RawContent != "" {
			t.Errorf("%s: want no nodes, sections or text: %+v", name, got)
		}
		if got.Metadata["subtitle_no_cues"] != true {
			t.Errorf("%s: metadata = %+v", name, got.Metadata)
		}
	}
}

func TestSubtitleImporterOnlyBadCuesIsPermanent(t *testing.T) {
	_, err := runImporter(t, &storage.KnowledgeObject{ID: "o", Source: "a.vtt",
		RawContent: "WEBVTT\n\n00:00:05.000 --> 00:00:02.000\nbackwards\n"})
	if err == nil || !pipeline.IsPermanent(err) {
		t.Fatalf("err = %v, want a permanent error", err)
	}
}

func TestImportSubtitlesMarksInferredAndEstimated(t *testing.T) {
	in := "WEBVTT\n\n00:00:00.000 --> 00:00:10.000\n<v Ann>Hello there.</v>\n<v Bo>Hi back!!</v>\n\n" +
		"00:00:11.000 --> 00:00:12.000\n<v Ann>Alone.\n"
	d := &storage.KnowledgeObject{ID: "o"}
	imp, err := ImportSubtitles(d, []byte(in), "vtt")
	if err != nil {
		t.Fatal(err)
	}
	flag := func(i int, k string) bool { v, _ := imp.Nodes[i].Metadata[k].(bool); return v }
	if !flag(0, "span_estimated") || !flag(1, "span_estimated") || flag(2, "span_estimated") {
		t.Errorf("span_estimated: %+v", imp.Nodes)
	}
	if flag(0, "speaker_inferred") {
		t.Error("voice tag speaker marked inferred")
	}
	mt := "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nAnn Lee: one.\n\n00:00:03.000 --> 00:00:04.000\nBo Kim: two.\n\n" +
		"00:00:05.000 --> 00:00:06.000\nAnn Lee: three.\n\n00:00:07.000 --> 00:00:08.000\nBo Kim: four.\n"
	d = &storage.KnowledgeObject{ID: "o2"}
	imp, err = ImportSubtitles(d, []byte(mt), "vtt")
	if err != nil {
		t.Fatal(err)
	}
	if !flag(0, "speaker_inferred") || flag(0, "span_estimated") {
		t.Errorf("prefix speaker: %+v", imp.Nodes[0].Metadata)
	}
	if m, _ := representation.MetaOf(imp.Nodes[0]); m.Speaker != "Ann Lee" {
		t.Errorf("speaker = %q", m.Speaker)
	}
}
