package jobs

import (
	"reflect"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/events"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func TestAnnounceIngested_CarriesCaptureAuthors(t *testing.T) {
	p := &WorkerPool{}
	draft := &storage.KnowledgeObject{ID: "o1", Source: "https://example.com/a", Metadata: map[string]any{
		// As the fetch step stamps it, and as the object reads back from storage.
		"authors": []any{map[string]any{"name": "Rick", "handle": "rick", "profile_url": "https://www.youtube.com/@rick", "platform": "youtube"}},
	}}
	_, ev := p.announceIngested(t.Context(), draft, 5)
	got, ok := ev.Payload.(events.ObjectIngestedPayload)
	if !ok {
		t.Fatalf("payload %T", ev.Payload)
	}
	want := []events.ObjectAuthor{{Name: "Rick", Handle: "rick", ProfileURL: "https://www.youtube.com/@rick", Platform: "youtube"}}
	if !reflect.DeepEqual(got.Authors, want) {
		t.Fatalf("got %+v", got.Authors)
	}
}

func TestAnnounceIngested_NoAuthorsNoField(t *testing.T) {
	_, ev := (&WorkerPool{}).announceIngested(t.Context(), &storage.KnowledgeObject{ID: "o1"}, 1)
	if got := ev.Payload.(events.ObjectIngestedPayload).Authors; got != nil {
		t.Fatalf("got %+v", got)
	}
}
