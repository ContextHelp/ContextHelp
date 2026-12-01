package steps

import (
	"context"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	frText = "Le projet est une plateforme pour les équipes qui ont besoin de partager leurs notes avec les autres, dans une application que nous avons écrite pour cette raison."
	enText = "The project is a platform for the teams that need to share their notes with the others, in an application that we have written for this reason and would use."
)

func TestDocLanguageStoresDetectedLanguage(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"french", frText, "fr"},
		{"english", enText, "en"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := NewDocLanguage().Run(context.Background(), &storage.KnowledgeObject{RawContent: c.text})
			if err != nil {
				t.Fatal(err)
			}
			if got.Metadata[MetaDocLanguage] != c.want {
				t.Errorf("metadata.doc_language = %v, want %q", got.Metadata[MetaDocLanguage], c.want)
			}
		})
	}
}

func TestDocLanguageAbsentWhenUnknown(t *testing.T) {
	// Short text is unknown; a stale value from an earlier run must go.
	draft := &storage.KnowledgeObject{RawContent: "ok", Metadata: map[string]any{MetaDocLanguage: "fr", "k": "v"}}
	got, err := NewDocLanguage().Run(context.Background(), draft)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Metadata[MetaDocLanguage]; ok {
		t.Errorf("doc_language kept for unknown text: %v", got.Metadata)
	}
	if got.Metadata["k"] != "v" {
		t.Errorf("other metadata lost: %v", got.Metadata)
	}
	// No metadata map, unknown text: stays nil-safe.
	if _, err := NewDocLanguage().Run(context.Background(), &storage.KnowledgeObject{RawContent: "ok"}); err != nil {
		t.Fatal(err)
	}
}

func TestDocLanguageIsNotTheProgrammingLanguage(t *testing.T) {
	// metadata.language names a programming language (language_detector).
	draft := &storage.KnowledgeObject{RawContent: enText, Metadata: map[string]any{"language": "go"}}
	got, _ := NewDocLanguage().Run(context.Background(), draft)
	if got.Metadata["language"] != "go" || got.Metadata[MetaDocLanguage] != "en" {
		t.Errorf("metadata = %v: want language untouched and doc_language en", got.Metadata)
	}
}

func TestDocLanguageHasNoModel(t *testing.T) {
	s := NewDocLanguage()
	if s.Name() != "doc_language" {
		t.Errorf("name = %q", s.Name())
	}
	if c := s.Contract(); len(c.Resources) != 0 {
		t.Errorf("resources = %v: the step reads no model, so the daemon always runs it", c.Resources)
	}
}
