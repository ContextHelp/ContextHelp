// Package subtitle parses WebVTT and SubRip subtitle and transcript files
// into time-coded cues. It does no I/O: callers hand it bytes, whether read
// from a captured file or fetched elsewhere.
//
// Parsing is lenient. A cue that cannot be used is skipped and counted in
// Result.Skipped; Parse never panics and never returns a cue with an empty
// text or a span that is not positive.
package subtitle

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Format is a subtitle file format.
type Format string

const (
	VTT Format = "vtt" // WebVTT
	SRT Format = "srt" // SubRip
)

// ErrNotWebVTT is returned when WebVTT input lacks the WEBVTT header.
var ErrNotWebVTT = errors.New("subtitle: missing WEBVTT header")

// Cue is one caption: a positive span, its text, and the speaker when the
// source names one (a voice tag or a "Name: text" prefix).
type Cue struct {
	Start, End time.Duration
	Text       string
	Speaker    string
	// SpeakerInferred marks a speaker read from a "Name:" text prefix, as
	// opposed to a voice tag.
	SpeakerInferred bool
	// SpanEstimated marks a cue whose span was cut out of a longer cue
	// that held several voices: its boundaries are not in the file.
	SpanEstimated bool
}

// Result is a parsed file. Cues are in start order. Skipped counts the
// cues dropped as unusable: a bad timing line, an end not after the start,
// an empty text, a block with no timing, or a truncated tail. Reordered
// reports that the file's cues were out of order and have been sorted.
type Result struct {
	Cues      []Cue
	Skipped   int
	Reordered bool
}

// Parse parses data as format f.
func Parse(data []byte, f Format) (Result, error) {
	text := normalize(data)
	switch f {
	case VTT:
		return parseVTT(text)
	case SRT:
		return parseSRT(text), nil
	}
	return Result{}, fmt.Errorf("subtitle: unknown format %q", f)
}

// Detect names the format of a file from its name, its MIME type and, when
// those say nothing, its content. ok is false when it is neither.
func Detect(name, contentType string, data []byte) (f Format, ok bool) {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".vtt":
		return VTT, true
	case ".srt":
		return SRT, true
	}
	ct := strings.ToLower(strings.TrimSpace(strings.SplitN(contentType, ";", 2)[0]))
	switch ct {
	case "text/vtt":
		return VTT, true
	case "application/x-subrip", "text/srt", "application/srt":
		return SRT, true
	}
	text := normalize(data)
	if isVTTHeader(firstLine(text)) {
		return VTT, true
	}
	for _, l := range strings.SplitN(text, "\n", 12) {
		if m := timingRe.FindStringSubmatch(l); len(m) > 2 && strings.Contains(m[1], ",") {
			return SRT, true
		}
	}
	return "", false
}

// LooksLike reports whether content has the shape of format f: WebVTT starts
// with the WEBVTT signature (after an optional byte order mark); SubRip shows
// a timing line, with comma decimals, among its first lines.
func LooksLike(f Format, content string) bool {
	text := normalize([]byte(content))
	switch f {
	case VTT:
		return isVTTHeader(firstLine(text))
	case SRT:
		for _, l := range strings.SplitN(text, "\n", 12) {
			if m := timingRe.FindStringSubmatch(l); len(m) > 2 && strings.Contains(m[1], ",") && strings.Contains(m[2], ",") {
				return true
			}
		}
	}
	return false
}

func normalize(data []byte) string {
	s := strings.ToValidUTF8(string(data), "�")
	s = strings.TrimPrefix(s, "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\r", "\n")
}

func firstLine(s string) string { l, _, _ := strings.Cut(s, "\n"); return l }

// rawCue is a timed block before its payload is cleaned.
type rawCue struct {
	start, end time.Duration
	payload    string // lines joined by "\n", tags intact
}

// blocks splits text into runs of lines separated by blank lines. strict
// counts only an empty line as blank (WebVTT: automatic-caption files carry
// lines of one space inside a cue); otherwise a line of blanks counts too.
func blocks(text string, strict bool) [][]string {
	var out [][]string
	var cur []string
	for _, l := range strings.Split(text, "\n") {
		if (strict && l == "") || (!strict && strings.TrimSpace(l) == "") {
			if len(cur) > 0 {
				out = append(out, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, l)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

const ts = `((?:\d+:)?\d{1,2}:\d{2}[.,]\d{3})`

// The captured group keeps its separator so Detect can tell SRT from VTT.
var timingRe = regexp.MustCompile(`^\s*` + ts + `\s*-->\s*` + ts + `(?:\s+\S.*)?\s*$`)

// parseTiming reads a cue timing line; ok is false when it is not one.
func parseTiming(line string) (start, end time.Duration, ok bool) {
	m := timingRe.FindStringSubmatch(line)
	if m == nil {
		return 0, 0, false
	}
	s, ok1 := parseStamp(m[1])
	e, ok2 := parseStamp(m[2])
	return s, e, ok1 && ok2
}

func parseStamp(s string) (time.Duration, bool) {
	s = strings.Replace(s, ",", ".", 1)
	main, frac, _ := strings.Cut(s, ".")
	parts := strings.Split(main, ":")
	var n [3]int
	off := 3 - len(parts)
	for i, p := range parts {
		if len(p) > 4 {
			return 0, false
		}
		v := 0
		for _, c := range p {
			v = v*10 + int(c-'0')
		}
		n[off+i] = v
	}
	if n[1] > 59 || n[2] > 59 {
		return 0, false
	}
	ms := 0
	for _, c := range frac {
		ms = ms*10 + int(c-'0')
	}
	return time.Duration(n[0])*time.Hour + time.Duration(n[1])*time.Minute +
		time.Duration(n[2])*time.Second + time.Duration(ms)*time.Millisecond, true
}

// rawFromBlock reads a cue block: an optional identifier line (the SRT
// counter, a VTT id), the timing line, then the text. kind is "" for a cue,
// "skip" for a block to count as unusable.
func rawFromBlock(b []string) (rawCue, bool) {
	for i := 0; i < len(b) && i < 2; i++ {
		if !strings.Contains(b[i], "-->") {
			continue
		}
		s, e, ok := parseTiming(b[i])
		if !ok {
			return rawCue{}, false
		}
		return rawCue{start: s, end: e, payload: strings.Join(b[i+1:], "\n")}, true
	}
	return rawCue{}, false
}

// finish turns raw cues into cues: payload cleaning, speaker split, span and
// text validation, ordering. skipped carries the blocks already dropped.
func finish(raws []rawCue, skipped int) Result {
	var cues []Cue
	if lines := cueLines(raws); isRolling(lines) {
		cues, skipped = collapseRolling(raws, lines, skipped)
	} else {
		for _, r := range raws {
			cs := cuesOf(r)
			if len(cs) == 0 {
				skipped++
				continue
			}
			cues = append(cues, cs...)
		}
		applyNamePrefixes(cues)
	}
	res := Result{Skipped: skipped}
	if !sort.SliceIsSorted(cues, func(i, j int) bool { return cues[i].Start < cues[j].Start }) {
		sort.SliceStable(cues, func(i, j int) bool { return cues[i].Start < cues[j].Start })
		res.Reordered = true
	}
	res.Cues = cues
	return res
}
