package consolidate

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ideacrafterslabs/ctxt/internal/representation"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

const (
	metaTranscriptSegments = "transcript_segments"
	metaStartRune          = "start_rune"
	metaEndRune            = "end_rune"
)

// runeTimeSpan maps a half-open rune interval [startRune, endRune) in an
// object's RawContent to its playback time span in milliseconds.
type runeTimeSpan struct {
	startRune int
	endRune   int
	startMS   int64
	endMS     int64
}

// formatTimestamp formats a playback offset in milliseconds as [MM:SS] under
// one hour or [HH:MM:SS] at or above one hour.
func formatTimestamp(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	totalSec := ms / 1000
	if totalSec >= 3600 {
		h := totalSec / 3600
		m := (totalSec % 3600) / 60
		s := totalSec % 60
		return fmt.Sprintf("[%02d:%02d:%02d]", h, m, s)
	}
	return fmt.Sprintf("[%02d:%02d]", totalSec/60, totalSec%60)
}

// transcriptSpans extracts the rune-offset to timestamp spans for o.
// Active (non-superseded) transcript representation nodes take precedence so
// ADR-086 re-derivations automatically supersede prior timestamp maps; flat
// metadata ("transcript_segments") and timed sections serve as fallbacks.
func transcriptSpans(o *storage.KnowledgeObject) []runeTimeSpan {
	if o == nil {
		return nil
	}
	if spans := graphTranscriptSpans(o.Graph); len(spans) > 0 {
		return spans
	}
	if spans := metadataTranscriptSpans(o.Metadata); len(spans) > 0 {
		return spans
	}
	return sectionTranscriptSpans(o.Sections)
}

func graphTranscriptSpans(g *storage.ObjectGraph) []runeTimeSpan {
	if g == nil {
		return nil
	}
	var out []runeTimeSpan
	for _, n := range representation.Ordered(g) {
		m, ok := representation.MetaOf(n)
		if !ok || m.Kind != representation.Transcript || m.StartMS == nil {
			continue
		}
		sr, okS := metaInt(n.Metadata, metaStartRune)
		er, okE := metaInt(n.Metadata, metaEndRune)
		if !okS || !okE || er <= sr {
			continue
		}
		startMS := *m.StartMS
		endMS := startMS
		if m.EndMS != nil && *m.EndMS >= startMS {
			endMS = *m.EndMS
		}
		out = append(out, runeTimeSpan{
			startRune: sr,
			endRune:   er,
			startMS:   startMS,
			endMS:     endMS,
		})
	}
	return out
}

func metadataTranscriptSpans(md map[string]any) []runeTimeSpan {
	if md == nil {
		return nil
	}
	raw, ok := md[metaTranscriptSegments]
	if !ok || raw == nil {
		return nil
	}
	var out []runeTimeSpan
	switch entries := raw.(type) {
	case []map[string]any:
		for _, entry := range entries {
			if sp, ok := spanFromMap(entry); ok {
				out = append(out, sp)
			}
		}
	case []any:
		for _, item := range entries {
			if entry, ok := item.(map[string]any); ok {
				if sp, ok := spanFromMap(entry); ok {
					out = append(out, sp)
				}
			}
		}
	}
	return out
}

func sectionTranscriptSpans(secs []storage.Section) []runeTimeSpan {
	if len(secs) == 0 {
		return nil
	}
	var out []runeTimeSpan
	for _, sec := range secs {
		if sec.Metadata == nil {
			continue
		}
		if sup, _ := sec.Metadata[representation.KeySupersededBy].(string); strings.TrimSpace(sup) != "" {
			continue
		}
		if sp, ok := spanFromMap(sec.Metadata); ok {
			out = append(out, sp)
		}
	}
	return out
}

func spanFromMap(m map[string]any) (runeTimeSpan, bool) {
	if m == nil {
		return runeTimeSpan{}, false
	}
	sr, okSR := metaInt(m, metaStartRune)
	er, okER := metaInt(m, metaEndRune)
	sm, okSM := metaInt64(m, representation.KeyStartMS)
	if !okSR || !okER || !okSM || er <= sr {
		return runeTimeSpan{}, false
	}
	em, okEM := metaInt64(m, representation.KeyEndMS)
	if !okEM || em < sm {
		em = sm
	}
	return runeTimeSpan{
		startRune: sr,
		endRune:   er,
		startMS:   sm,
		endMS:     em,
	}, true
}

func metaInt(m map[string]any, key string) (int, bool) {
	v, ok := metaInt64(m, key)
	if !ok {
		return 0, false
	}
	return int(v), true
}

func metaInt64(m map[string]any, key string) (int64, bool) {
	if m == nil {
		return 0, false
	}
	switch x := m[key].(type) {
	case int:
		return int64(x), true
	case int32:
		return int64(x), true
	case int64:
		return x, true
	case float64:
		return int64(x), true
	case float32:
		return int64(x), true
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i, true
		}
		if f, err := x.Float64(); err == nil {
			return int64(f), true
		}
	}
	return 0, false
}

// applyTimestamp populates StartMS, EndMS, and Timestamp on ev when its rune
// range [QuoteStart, QuoteEnd) overlaps one or more timed transcript spans.
func applyTimestamp(ev *Evidence, spans []runeTimeSpan) {
	if ev == nil || len(spans) == 0 || ev.QuoteStart < 0 {
		return
	}
	found := false
	var minStart, maxEnd int64
	for _, sp := range spans {
		overlaps := false
		if ev.QuoteEnd > ev.QuoteStart {
			overlaps = sp.endRune > ev.QuoteStart && sp.startRune < ev.QuoteEnd
		} else {
			overlaps = sp.startRune <= ev.QuoteStart && ev.QuoteStart < sp.endRune
		}
		if !overlaps {
			continue
		}
		if !found {
			minStart, maxEnd, found = sp.startMS, sp.endMS, true
			continue
		}
		if sp.startMS < minStart {
			minStart = sp.startMS
		}
		if sp.endMS > maxEnd {
			maxEnd = sp.endMS
		}
	}
	if !found {
		return
	}
	if minStart < 0 {
		minStart = 0
	}
	if maxEnd < minStart {
		maxEnd = minStart
	}
	s, e := minStart, maxEnd
	ev.StartMS = &s
	ev.EndMS = &e
	ev.Timestamp = formatTimestamp(s)
}
