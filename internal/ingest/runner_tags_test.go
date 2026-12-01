package ingest

import (
	"context"
	"slices"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Importer tags are stored once per tag ignoring case, first spelling
// kept, and a tag the rule refuses is dropped and recorded, not stored.
func TestRunnerTagsDedupeAndCheck(t *testing.T) {
	store := newMemObjectStore()
	adapter := &stubAdapter{name: "test", objects: []Object{{
		ID: "m1", Type: "email", Content: "body",
		Tags: []string{"Inbox", "inbox", "Work", "bad\u202Etag", "INBOX"},
	}}}
	if _, err := NewRunner(store).Run(context.Background(), adapter); err != nil {
		t.Fatal(err)
	}
	if len(store.objects) != 1 {
		t.Fatalf("stored %d objects, want 1", len(store.objects))
	}
	for _, obj := range store.objects {
		var labels []string
		for _, tg := range obj.Tags {
			labels = append(labels, tg.Label)
		}
		if want := []string{"Inbox", "Work"}; !slices.Equal(labels, want) {
			t.Errorf("tags = %q, want %q", labels, want)
		}
		dropped, _ := obj.Metadata[storage.MetaTagsDropped].([]any)
		if len(dropped) != 1 {
			t.Fatalf("metadata %s = %v, want one entry", storage.MetaTagsDropped, obj.Metadata[storage.MetaTagsDropped])
		}
		entry := dropped[0].(map[string]any)
		if entry["label"] != `"bad\u202etag"` || entry["reason"] != "bidirectional control U+202E" {
			t.Errorf("dropped entry = %v", entry)
		}
	}
}
