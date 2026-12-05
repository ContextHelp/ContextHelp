package subtitle

import (
	"strings"
	"time"
)

// cueLines is each raw cue's text lines with tags stripped and blank lines
// dropped.
func cueLines(raws []rawCue) [][]string {
	out := make([][]string, len(raws))
	for i, r := range raws {
		for _, s := range segments(r.payload) {
			out[i] = append(out[i], strings.Split(s.text, "\n")...)
		}
	}
	return out
}

// overlap is the length t of the longest run such that the first t lines
// of cur are the last t lines of prev, position by position; 0 when none.
func overlap(prev, cur []string) int {
	for t := min(len(prev), len(cur)); t > 0; t-- {
		match := true
		for i := 0; i < t; i++ {
			if cur[i] != prev[len(prev)-t+i] {
				match = false
				break
			}
		}
		if match {
			return t
		}
	}
	return 0
}

// isRolling reports whether the file is automatic captions: at least two
// cues, and at least half of the cues that follow a non-empty cue, open with
// the lines that closed the one before. A line repeated here and there in
// speech does not make that structure.
func isRolling(lines [][]string) bool {
	pairs, followers := 0, 0
	var prev []string
	for _, l := range lines {
		if len(l) == 0 {
			continue
		}
		if prev != nil {
			followers++
			if overlap(prev, l) > 0 {
				pairs++
			}
		}
		prev = l
	}
	return pairs >= 2 && pairs*2 >= followers
}

// collapseRolling turns automatic-caption cues into one cue per spoken
// line. Each cue's leading lines are the previous cue's trailing lines
// shown again (see overlap); the lines after them are new and start at the
// cue's start, sharing its span when there are several. A cue that adds no
// new line only re-shows lines: it extends a line's end, and only a line
// that was still showing when it began, so a line is never stretched across
// a silence. Speakers are not kept.
func collapseRolling(raws []rawCue, lines [][]string, skipped int) ([]Cue, int) {
	type line struct {
		start, end time.Duration
		text       string
	}
	var out []line
	var prevLines []string
	var prevIdx []int // out index of each of prevLines
	for k, r := range raws {
		cur := lines[k]
		if r.end <= r.start || len(cur) == 0 {
			skipped++
			continue
		}
		t := overlap(prevLines, cur)
		idx := make([]int, len(cur))
		copy(idx, prevIdx[len(prevIdx)-t:])
		if fresh := cur[t:]; len(fresh) == 0 {
			for _, i := range idx {
				if r.start <= out[i].end {
					out[i].end = max(out[i].end, r.end)
				}
			}
		} else {
			n, d := time.Duration(len(fresh)), r.end-r.start
			for j, l := range fresh {
				out = append(out, line{r.start + d*time.Duration(j)/n, r.start + d*time.Duration(j+1)/n, l})
				idx[t+j] = len(out) - 1
			}
		}
		prevLines, prevIdx = cur, idx
	}
	cues := make([]Cue, 0, len(out))
	for i, l := range out {
		if i+1 < len(out) && out[i+1].start > l.start && l.end > out[i+1].start {
			l.end = out[i+1].start
		}
		if l.end <= l.start {
			skipped++
			continue
		}
		cues = append(cues, Cue{Start: l.start, End: l.end, Text: l.text})
	}
	return cues, skipped
}
