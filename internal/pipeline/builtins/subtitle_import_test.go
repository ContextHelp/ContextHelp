package builtins

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/embeddings/embeddingtest"
	"github.com/ideacrafterslabs/ctxt/internal/pipeline"
	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// runSubtitleImport runs the definition's steps, less the LLM and
// embedding ones, on raw as a captured file named source.
func runSubtitleImport(t *testing.T, source, raw string) *storage.KnowledgeObject {
	t.Helper()
	d := Defs()["subtitle.import"]
	draft := &storage.KnowledgeObject{ID: "sub1", Source: source, RawContent: raw}
	for _, name := range d.Steps {
		if name == "tagger" || name == "embedding" {
			continue
		}
		st, err := resolveStep(name, BuildOpts{Factory: stubProviders()})
		if err != nil {
			t.Fatal(err)
		}
		if draft, err = st.Run(context.Background(), draft); err != nil {
			t.Fatalf("step %s: %v", name, err)
		}
	}
	return draft
}

func speakersByText(g *storage.ObjectGraph) map[string]string {
	out := map[string]string{}
	for _, n := range g.Nodes {
		if m, ok := representation.MetaOf(n); ok && m.Kind == representation.Transcript {
			out[n.Content] = m.Speaker
		}
	}
	return out
}

// Two cues with the same span and different speakers keep their own
// speakers: the pipeline has no step that matches speakers to nodes by span.
func TestSubtitleImportSameSpanSpeakers(t *testing.T) {
	cases := map[string]struct{ source, raw string }{
		"vtt voice tags": {"a.vtt", "WEBVTT\n\n00:00:01.000 --> 00:00:03.000\n<v Ann>Stacked one.\n\n00:00:01.000 --> 00:00:03.000\n<v Bo>Stacked two.\n"},
		"srt name prefix": {"a.srt", "1\n00:00:01,000 --> 00:00:03,000\nANN: Stacked one.\n\n2\n00:00:01,000 --> 00:00:03,000\nBO: Stacked two.\n\n" +
			"3\n00:00:04,000 --> 00:00:05,000\nANN: Later.\n\n4\n00:00:06,000 --> 00:00:07,000\nBO: Last.\n"},
	}
	want := map[string][2]string{
		"vtt voice tags":  {"Ann", "Bo"},
		"srt name prefix": {"ANN", "BO"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got := speakersByText(runSubtitleImport(t, c.source, c.raw).Graph)
			if got["Stacked one."] != want[name][0] || got["Stacked two."] != want[name][1] {
				t.Fatalf("speakers = %v", got)
			}
		})
	}
}

func TestSubtitleImportHeaderOnlyFlowsThrough(t *testing.T) {
	d := Defs()["subtitle.import"]
	draft := &storage.KnowledgeObject{ID: "sub2", Source: "silent.vtt", RawContent: "WEBVTT\nKind: captions\nLanguage: en\n\n"}
	opts := BuildOpts{Factory: stubProviders(), Models: wiringModels(), Resolver: wiringResolver(t), Embeddings: embeddingtest.NewMemStore()}
	ctx, scratch := pipeline.WithScratch(context.Background())
	defer scratch.Cleanup(draft)
	for _, s := range buildForCoverage(t, "subtitle.import", d, opts) {
		var err error
		if draft, err = s.Run(ctx, draft); err != nil {
			t.Fatalf("step %s: %v", s.Name(), err)
		}
	}
	if representation.HasContent(draft.Graph) {
		t.Error("transcript nodes for a file with no cues")
	}
	if draft.Metadata["subtitle_no_cues"] != true {
		t.Errorf("metadata = %v", draft.Metadata)
	}
}

func TestSubtitleImportSelectedByContent(t *testing.T) {
	r := Registry()
	cases := []struct{ source, content, want string }{
		{"/tmp/talk.vtt", "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nhi\n", "subtitle.import"},
		{"/tmp/talk.VTT", "\xef\xbb\xbfWEBVTT - title\n\n", "subtitle.import"},
		{"/tmp/talk.srt", "1\n00:00:01,000 --> 00:00:02,000\nhi\n", "subtitle.import"},
		{"/tmp/talk.srt", "\xef\xbb\xbf1\r\n00:00:01,000 --> 00:00:02,000\r\nhi\r\n", "subtitle.import"},
		// path-only capture: nothing to look at, the extension is trusted
		{"/tmp/talk.vtt", "", "subtitle.import"},
		{"/tmp/talk.srt", "", "subtitle.import"},
		// no URL pipeline imports subtitles yet
		{"https://example.com/talk.vtt", "WEBVTT\n\n", "url.generic"},
		// not subtitles: where they went before the pipeline existed
		{"/tmp/notes.vtt", "just some notes about the VTT format", "text.short"},
		{"/tmp/notes.srt", "just some notes, not a subtitle file", "text.short"},
		{"/tmp/notes.vtt", "1\n00:00:01,000 --> 00:00:02,000\nsrt in a vtt\n", "text.short"},
		{"/tmp/notes.srt", "WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nvtt in an srt\n", "text.short"},
	}
	for _, c := range cases {
		if got := r.SelectPipeline(c.source, c.content); got != c.want {
			t.Errorf("SelectPipeline(%q, %.20q) = %q, want %q", c.source, c.content, got, c.want)
		}
	}
}
