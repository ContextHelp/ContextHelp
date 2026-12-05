package subtitle

import (
	"html"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	// tagRe matches the markup the formats define and nothing else, so a
	// literal "a < b" or "<b and b>" in a cue stays text: WebVTT class,
	// italic, bold, underline, ruby and ruby-text spans, voice and language
	// spans, timestamp tags; SubRip's italic, bold, underline and font.
	tagRe = regexp.MustCompile(`<(?:/?(?:c|i|b|u|ruby|rt)(?:\.[^\s<>]*)*|/(?:v|lang|font)|` +
		`(?:v|lang)(?:\.[^\s<>]*)*\s+[^<>]+|font\s+[^<>]+|\d{1,2}:\d{2}(?::\d{2})?[.,]\d{3})>`)
	assRe   = regexp.MustCompile(`\{\\[^}]*\}`)
	voiceRe = regexp.MustCompile(`^v(?:\.[^\s]*)*\s+(\S.*)$`)
	// A meeting export's "Name: text": one to three words, no sentence
	// punctuation, any script.
	namePrefixRe = regexp.MustCompile(`^([^\s:.,;!?()"“”]+(?: [^\s:.,;!?()"“”]+){0,2}):\s+(\S.*)$`)
)

const maxNameRunes = 30

type segment struct{ speaker, text string }

// segments strips a payload's tags and splits it at voice changes. Line
// breaks inside a segment are kept as "\n".
func segments(payload string) []segment {
	payload = assRe.ReplaceAllString(payload, "")
	var out []segment
	var speaker string
	var buf strings.Builder
	flush := func() {
		if t := cleanText(buf.String()); t != "" {
			out = append(out, segment{speaker, t})
		}
		buf.Reset()
	}
	pos := 0
	for _, loc := range tagRe.FindAllStringIndex(payload, -1) {
		buf.WriteString(payload[pos:loc[0]])
		pos = loc[1]
		tag := strings.TrimSpace(payload[loc[0]+1 : loc[1]-1])
		switch {
		case voiceRe.MatchString(tag):
			flush()
			speaker = strings.TrimSpace(voiceRe.FindStringSubmatch(tag)[1])
		case tag == "/v":
			flush()
			speaker = ""
		}
	}
	buf.WriteString(payload[pos:])
	flush()
	return out
}

// cleanText unescapes entities and collapses blanks per line, dropping
// empty lines.
func cleanText(s string) string {
	var lines []string
	for _, l := range strings.Split(html.UnescapeString(s), "\n") {
		if f := strings.Join(strings.Fields(l), " "); f != "" {
			lines = append(lines, f)
		}
	}
	return strings.Join(lines, "\n")
}

// cuesOf makes the cues of one raw cue: none when its span is not positive
// or it has no text, one per voice otherwise, the span shared out by text
// length so no two cues of a block have the same span.
func cuesOf(r rawCue) []Cue {
	if r.end <= r.start {
		return nil
	}
	segs := segments(r.payload)
	if len(segs) == 0 {
		return nil
	}
	flat := func(s string) string { return strings.ReplaceAll(s, "\n", " ") }
	if len(segs) == 1 {
		return []Cue{{Start: r.start, End: r.end, Text: flat(segs[0].text), Speaker: segs[0].speaker}}
	}
	// Several voices share one span: it is cut by text length, so the inner
	// boundaries are estimates.
	total := 0
	for _, s := range segs {
		total += utf8.RuneCountInString(s.text)
	}
	dur := r.end - r.start
	cues := make([]Cue, 0, len(segs))
	cum := 0
	at := r.start
	for _, s := range segs {
		cum += utf8.RuneCountInString(s.text)
		next := (r.start + dur*time.Duration(cum)/time.Duration(total)).Truncate(time.Millisecond)
		if cum == total {
			next = r.end
		}
		if next <= at {
			return []Cue{joined(r, segs)}
		}
		cues = append(cues, Cue{Start: at, End: next, Text: flat(s.text), Speaker: s.speaker, SpanEstimated: true})
		at = next
	}
	return cues
}

// joined is the fallback when a span is too short to share out: one cue,
// the first speaker, later speakers named inline.
func joined(r rawCue, segs []segment) Cue {
	var b strings.Builder
	for i, s := range segs {
		if i > 0 {
			b.WriteByte(' ')
			if s.speaker != "" {
				b.WriteString(s.speaker + ": ")
			}
		}
		b.WriteString(strings.ReplaceAll(s.text, "\n", " "))
	}
	return Cue{Start: r.start, End: r.end, Text: b.String(), Speaker: segs[0].speaker}
}

// namePrefix splits a leading "Name:" off text.
func namePrefix(text string) (name, rest string, ok bool) {
	m := namePrefixRe.FindStringSubmatch(text)
	if len(m) < 3 || utf8.RuneCountInString(m[1]) > maxNameRunes {
		return "", "", false
	}
	if r, _ := utf8.DecodeRuneInString(m[1]); !unicode.IsLetter(r) {
		return "", "", false
	}
	return m[1], m[2], true
}

// applyNamePrefixes moves a leading "Name:" into Speaker, marked inferred,
// when the file looks like a meeting export: at least two different names
// each open more than one cue. One repeated label ("Note:") or a prose
// colon is not a speaker.
func applyNamePrefixes(cues []Cue) {
	counts := map[string]int{}
	for _, c := range cues {
		if c.Speaker != "" {
			continue
		}
		if name, _, ok := namePrefix(c.Text); ok {
			counts[name]++
		}
	}
	repeated := 0
	for _, n := range counts {
		if n > 1 {
			repeated++
		}
	}
	if repeated < 2 {
		return
	}
	for i, c := range cues {
		if c.Speaker != "" {
			continue
		}
		if name, rest, ok := namePrefix(c.Text); ok {
			cues[i].Speaker, cues[i].Text, cues[i].SpeakerInferred = name, rest, true
		}
	}
}
