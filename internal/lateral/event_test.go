package lateral

import (
	"encoding/json"
	"reflect"
	"testing"

	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
)

func TestEventFromBus_CapturePayloadWithHintsAndAuthors(t *testing.T) {
	e := bus.NewEvent("ctxt.ingest.object.captured", "t", map[string]any{
		"object_id": "o1", "namespace": "ns", "source_url": "https://medium.com/p/x",
		"capture_pipeline": "web", "persisted_at": int64(7),
		"hints": map[string]any{
			"generator": "Ghost", "meta_platform": "medium", "canonical_host": "medium.com",
			"authors": []any{map[string]any{"name": "Pat", "handle": "pat", "platform": "medium", "profile_url": "https://medium.com/@pat"}},
		},
	})
	got, ok := EventFromBus(e)
	if !ok {
		t.Fatal("not ok")
	}
	want := CapturedEvent{ObjectID: "o1", Namespace: "ns", SourceURL: "https://medium.com/p/x", CapturePipeline: "web", PersistedAt: 7,
		Hints: Hints{Generator: "Ghost", MetaPlatform: "medium", CanonicalHost: "medium.com",
			Authors: []Author{{Name: "Pat", Handle: "pat", Platform: "medium", ProfileURL: "https://medium.com/@pat"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestEventFromBus_IngestedPayloadTypedAndStored(t *testing.T) {
	p := events.ObjectIngestedPayload{ObjectID: "o2", Source: "https://x.com/i/web/status/1", Pipeline: "web",
		Authors: []events.ObjectAuthor{{Handle: "jack", Platform: "x"}}}
	want := CapturedEvent{ObjectID: "o2", SourceURL: "https://x.com/i/web/status/1", CapturePipeline: "web",
		Hints: Hints{Authors: []Author{{Handle: "jack", Platform: "x"}}}}
	raw, _ := json.Marshal(p)
	for name, payload := range map[string]any{"typed": p, "outbox row": json.RawMessage(raw)} {
		got, ok := EventFromBus(bus.NewEvent(events.TopicObjectIngested, "t", payload))
		if !ok || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: ok=%v got %+v want %+v", name, ok, got, want)
		}
	}
}

func TestEventFromBus_SkipsWhatIsNotAWebCapture(t *testing.T) {
	for name, payload := range map[string]any{
		"non-url source": events.ObjectIngestedPayload{ObjectID: "o", Source: "cli"},
		"wrong shape":    "string",
		"empty map":      map[string]any{},
	} {
		if _, ok := EventFromBus(bus.NewEvent(events.TopicObjectIngested, "t", payload)); ok {
			t.Fatalf("%s accepted", name)
		}
	}
}
