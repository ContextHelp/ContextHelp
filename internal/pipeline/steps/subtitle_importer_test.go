package steps

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
	"github.com/ideacrafterslabs/ctxt/internal/subtitle"
)

const subtitleVTT = "WEBVTT\n\n00:00:00.000 --> 00:00:04.410\n<v Speaker 1>Welcome to the weekly review.\n\n" +
	"00:00:04.910 --> 00:00:08.367\n<v Speaker 2>Understood.\n"

func transcriptNodes(g *storage.ObjectGraph) []storage.GraphNode {
	var out []storage.GraphNode
	if g == nil {
		return out
	}
	for _, n := range g.Nodes {
		if m, ok := representation.MetaOf(n); ok && m.Kind == representation.Transcript {
			out = append(out, n)
		}
	}
	return out
}

func TestSubtitleImporterContract(t *testing.T) {
	c := NewSubtitleImporter().Contract()
	assertRequires(t, "subtitle_importer", c, []string{"RawContent"})
	assertProduces(t, "subtitle_importer", c, []string{"RawContent", "Sections", "Metadata", "Graph"})
	if !c.Binary {
		t.Error("importer must run on non-UTF-8 input: Binary is false")
	}
	assertCapabilities(t, "subtitle_importer", c, nil)
	if c.Version != 0 && c.Version != 1 {
		t.Errorf("version = %d, want 1", c.Version)
	}
}

func TestSubtitleImporterEmitsSidecarTranscriptNodes(t *testing.T) {
	draft := &storage.KnowledgeObject{ID: "obj-sub-1", Source: "/tmp/talk.vtt", RawContent: subtitleVTT}
	got, err := NewSubtitleImporter().Run(context.Background(), draft)
	if err != nil {
		t.Fatal(err)
	}
	nodes := transcriptNodes(got.Graph)
	if len(nodes) != 2 {
		t.Fatalf("transcript nodes = %d, want 2", len(nodes))
	}
	m, _ := representation.MetaOf(nodes[0])
	if m.Origin != representation.OriginSidecar || m.Speaker != "Speaker 1" ||
		m.StartMS == nil || *m.StartMS != 0 || m.EndMS == nil || *m.EndMS != 4410 {
		t.Errorf("node 0 meta = %+v", m)
	}
	m, _ = representation.MetaOf(nodes[1])
	if *m.StartMS != 4910 || *m.EndMS != 8367 || nodes[1].Content != "Understood." {
		t.Errorf("node 1 = %+v %+v", m, nodes[1])
	}
	if nodes[0].NodeType != storage.NodeTypeSection {
		t.Errorf("node type = %s", nodes[0].NodeType)
	}
	if got.RawContent != "Welcome to the weekly review.\nUnderstood." {
		t.Errorf("RawContent = %q", got.RawContent)
	}
	assertSidecarSectionsAndSegments(t, got)
}

func assertSidecarSectionsAndSegments(t *testing.T, got *storage.KnowledgeObject) {
	t.Helper()
	if _, ok := got.Metadata["_raw_segments"]; ok {
		t.Error("_raw_segments set: no aligner follows, and its span-only speaker matching must not see sidecar nodes")
	}
	if len(got.Sections) != 2 || got.Sections[0].Title != "Segment 1" || got.Sections[1].Content != "Understood." {
		t.Fatalf("sections = %+v", got.Sections)
	}
	sm := got.Sections[0].Metadata
	if sm[representation.KeyStartMS] != int64(0) || sm[representation.KeyEndMS] != int64(4410) ||
		sm[representation.KeySpeaker] != "Speaker 1" || sm[representation.KeyRepresentation] != "transcript" ||
		sm["start_time"] != "0s" || sm["end_time"] != "4.41s" ||
		sm["start_rune"] != 0 || sm["end_rune"] != len([]rune("Welcome to the weekly review.")) {
		t.Errorf("section metadata = %+v", sm)
	}
	segMap, ok := got.Metadata[MetaTranscriptSegments].([]map[string]any)
	if !ok || len(segMap) != 2 {
		t.Fatalf("transcript_segments = %#v, want 2 entries", got.Metadata[MetaTranscriptSegments])
	}
	runes := []rune(got.RawContent)
	sr, _ := segMap[1]["start_rune"].(int)
	er, _ := segMap[1]["end_rune"].(int)
	if string(runes[sr:er]) != "Understood." || segMap[1]["start_ms"] != int64(4910) {
		t.Errorf("second transcript_segment = %+v (slice=%q)", segMap[1], string(runes[sr:er]))
	}
}

// A sidecar transcript flows through the sectioner as an ASR one does:
// sections for the cues, no second copy of the text.
func TestSubtitleImporterDownstreamLikeASR(t *testing.T) {
	draft := &storage.KnowledgeObject{ID: "obj-sub-2", Source: "talk.vtt", RawContent: subtitleVTT}
	ctx := context.Background()
	var err error
	for _, st := range []interface {
		Run(context.Context, *storage.KnowledgeObject) (*storage.KnowledgeObject, error)
	}{NewSubtitleImporter(), NewSectioner()} {
		if draft, err = st.Run(ctx, draft); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(transcriptNodes(draft.Graph)); n != 2 {
		t.Fatalf("transcript nodes = %d, want 2", n)
	}
	if len(draft.Sections) != 2 || draft.Sections[0].Metadata[representation.KeyStartMS] != int64(0) {
		t.Fatalf("sections = %+v", draft.Sections)
	}
	for _, n := range draft.Graph.Nodes {
		if n.NodeType == storage.NodeTypeSection {
			if _, ok := representation.MetaOf(n); !ok {
				t.Errorf("sectioner added a non-representation section %s", n.ID)
			}
		}
	}
}

func TestSubtitleImporterSRTByExtensionAndMIME(t *testing.T) {
	srt := "1\n00:00:01,000 --> 00:00:02,000\nhello\n"
	for name, d := range map[string]*storage.KnowledgeObject{
		"ext":   {ID: "o", Source: "/x/a.SRT", RawContent: srt},
		"mime":  {ID: "o", Source: "capture", ContentType: "application/x-subrip", RawContent: srt},
		"sniff": {ID: "o", Source: "capture", RawContent: srt},
	} {
		got, err := NewSubtitleImporter().Run(context.Background(), d)
		if err != nil || len(transcriptNodes(got.Graph)) != 1 {
			t.Errorf("%s: err=%v nodes=%d", name, err, len(transcriptNodes(got.Graph)))
		}
	}
}

func TestSubtitleImporterRecordsSkippedCount(t *testing.T) {
	in := "WEBVTT\n\n00:00:05.000 --> 00:00:02.000\nbackwards\n\n00:00:06.000 --> 00:00:07.000\nok\n"
	got, err := NewSubtitleImporter().Run(context.Background(), &storage.KnowledgeObject{ID: "o", Source: "a.vtt", RawContent: in})
	if err != nil {
		t.Fatal(err)
	}
	if got.Metadata["subtitle_cues_skipped"] != 1 || got.Metadata["subtitle_format"] != "vtt" {
		t.Errorf("metadata = %+v", got.Metadata)
	}
}

func TestSubtitleImporterNoCuesFails(t *testing.T) {
	for _, in := range []string{"not a subtitle file"} {
		_, err := NewSubtitleImporter().Run(context.Background(), &storage.KnowledgeObject{ID: "o", Source: "a.vtt", RawContent: in})
		if err == nil {
			t.Errorf("%q: want error", in)
		}
	}
}

func TestSubtitleImporterWithoutIDKeepsSegments(t *testing.T) {
	got, err := NewSubtitleImporter().Run(context.Background(), &storage.KnowledgeObject{Source: "a.vtt", RawContent: subtitleVTT})
	if err != nil {
		t.Fatal(err)
	}
	if len(transcriptNodes(got.Graph)) != 0 {
		t.Error("nodes emitted without an object id")
	}
	if len(got.Sections) != 2 {
		t.Errorf("sections = %d", len(got.Sections))
	}
}

func TestSubtitleImporterIdempotent(t *testing.T) {
	d := &storage.KnowledgeObject{ID: "o", Source: "a.vtt", RawContent: subtitleVTT}
	st := NewSubtitleImporter()
	if _, err := st.Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	d.RawContent = subtitleVTT
	if _, err := st.Run(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if n := len(transcriptNodes(d.Graph)); n != 2 {
		t.Errorf("nodes after second run = %d, want 2", n)
	}
}

// ImportSubtitles is the entry point for a caller holding caption bytes.
func TestImportSubtitlesFromMemory(t *testing.T) {
	data, err := os.ReadFile("../../subtitle/testdata/meeting.vtt")
	if err != nil {
		t.Fatal(err)
	}
	draft := &storage.KnowledgeObject{ID: "obj-mem"}
	imp, err := ImportSubtitles(draft, data, subtitle.VTT)
	if err != nil {
		t.Fatal(err)
	}
	if len(imp.Nodes) != 4 || len(imp.Segments) != 4 || imp.Skipped != 0 {
		t.Fatalf("import = %d nodes %d segments %d skipped", len(imp.Nodes), len(imp.Segments), imp.Skipped)
	}
	if len(transcriptNodes(draft.Graph)) != 4 {
		t.Error("nodes not added to the draft graph")
	}
	m, _ := representation.MetaOf(imp.Nodes[1])
	if m.Speaker != "Tom Becker" || m.Origin != representation.OriginSidecar || !strings.HasPrefix(imp.Nodes[1].Content, "I have two items") {
		t.Errorf("node 1 = %+v %q", m, imp.Nodes[1].Content)
	}
}

func TestImportSubtitlesBadFormat(t *testing.T) {
	if _, err := ImportSubtitles(&storage.KnowledgeObject{ID: "o"}, []byte("x"), "ass"); err == nil {
		t.Error("want error")
	}
}
