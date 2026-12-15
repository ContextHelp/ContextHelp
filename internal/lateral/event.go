package lateral

import (
	"encoding/json"
	"net/url"

	"hop.top/kit/go/runtime/bus"

	"github.com/ideacrafterslabs/ctxt/internal/events"
)

// EventFromBus coerces a capture-side bus event into a CapturedEvent.
// It reads both shapes the capture flow publishes: the lateral capture
// payload (map with object_id / namespace / source_url /
// capture_pipeline / persisted_at and an optional "hints" map carrying
// generator, meta_platform, canonical_host and authors) and the
// object-ingested event the ingest worker emits, whose Source is the
// page URL and whose Authors are what the fetch step extracted.
//
// ok is false for an event that is no web capture (no http(s) page URL,
// or a payload of another shape): lateral drops it without error.
func EventFromBus(e bus.Event) (CapturedEvent, bool) {
	var out CapturedEvent
	switch p := e.Payload.(type) {
	case map[string]any:
		out = fromMap(p)
	case events.ObjectIngestedPayload:
		out = fromIngested(p)
	case json.RawMessage:
		var ip events.ObjectIngestedPayload
		if json.Unmarshal(p, &ip) != nil {
			return CapturedEvent{}, false
		}
		out = fromIngested(ip)
	default:
		return CapturedEvent{}, false
	}
	if !isWebURL(out.SourceURL) {
		return CapturedEvent{}, false
	}
	return out, true
}

func fromIngested(p events.ObjectIngestedPayload) CapturedEvent {
	out := CapturedEvent{ObjectID: p.ObjectID, SourceURL: p.Source, CapturePipeline: p.Pipeline}
	for _, a := range p.Authors {
		out.Hints.Authors = append(out.Hints.Authors, Author{
			Name: a.Name, Handle: a.Handle, ProfileURL: a.ProfileURL, Platform: a.Platform,
		})
	}
	return out
}

func fromMap(m map[string]any) CapturedEvent {
	var out CapturedEvent
	out.ObjectID, _ = m["object_id"].(string)
	out.Namespace, _ = m["namespace"].(string)
	out.SourceURL, _ = m["source_url"].(string)
	out.CapturePipeline, _ = m["capture_pipeline"].(string)
	out.PersistedAt, _ = m["persisted_at"].(int64)
	if h, ok := m["hints"].(map[string]any); ok {
		out.Hints.Generator, _ = h["generator"].(string)
		out.Hints.MetaPlatform, _ = h["meta_platform"].(string)
		out.Hints.CanonicalHost, _ = h["canonical_host"].(string)
		if as, ok := h["authors"].([]any); ok {
			for _, v := range as {
				am, _ := v.(map[string]any)
				a := Author{}
				a.Name, _ = am["name"].(string)
				a.Handle, _ = am["handle"].(string)
				a.ProfileURL, _ = am["profile_url"].(string)
				a.Platform, _ = am["platform"].(string)
				if a != (Author{}) {
					out.Hints.Authors = append(out.Hints.Authors, a)
				}
			}
		}
	}
	return out
}

func isWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
