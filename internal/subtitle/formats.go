package subtitle

import "strings"

func isVTTHeader(line string) bool {
	if !strings.HasPrefix(line, "WEBVTT") {
		return false
	}
	rest := line[len("WEBVTT"):]
	return rest == "" || rest[0] == ' ' || rest[0] == '\t'
}

func isVTTMeta(first string) bool {
	for _, k := range []string{"NOTE", "STYLE", "REGION"} {
		if first == k || strings.HasPrefix(first, k+" ") || strings.HasPrefix(first, k+"\t") {
			return true
		}
	}
	return false
}

func parseVTT(text string) (Result, error) {
	bs := blocks(text, true)
	if len(bs) == 0 || !isVTTHeader(bs[0][0]) {
		return Result{}, ErrNotWebVTT
	}
	// A header run into the first cue with no blank line between is invalid
	// but common; its cue is kept.
	header := bs[0]
	bs = bs[1:]
	for i, l := range header {
		if i > 0 && strings.Contains(l, "-->") {
			bs = append([][]string{header[i:]}, bs...)
			break
		}
	}
	var raws []rawCue
	skipped := 0
	for _, b := range bs {
		if isVTTMeta(b[0]) {
			continue
		}
		for _, cb := range splitAtTiming(b) {
			r, ok := rawFromBlock(cb)
			if !ok {
				skipped++
				continue
			}
			raws = append(raws, r)
		}
	}
	return finish(raws, skipped), nil
}

// splitAtTiming ends a cue's text at any line holding "-->": that line
// starts the next cue, whether or not a blank line came before it.
func splitAtTiming(b []string) [][]string {
	var out [][]string
	cur := make([]string, 0, len(b))
	timed := false
	for _, l := range b {
		if strings.Contains(l, "-->") {
			if timed {
				out = append(out, cur)
				cur = nil
			}
			timed = true
		}
		cur = append(cur, l)
	}
	return append(out, cur)
}

func parseSRT(text string) Result {
	var raws []rawCue
	skipped := 0
	prevOK := false
	for _, b := range blocks(text, false) {
		r, ok := rawFromBlock(b)
		switch {
		case ok:
			raws = append(raws, r)
			prevOK = true
		case prevOK && !isCounter(b) && !strings.Contains(strings.Join(b, "\n"), "-->"):
			// A blank line inside a cue: the paragraph belongs to it.
			raws[len(raws)-1].payload += "\n" + strings.Join(b, "\n")
		default:
			skipped++
			prevOK = false
		}
	}
	return finish(raws, skipped)
}

// isCounter reports whether block b is only a cue number: a counter whose
// cue was cut off.
func isCounter(b []string) bool {
	if len(b) != 1 {
		return false
	}
	t := strings.TrimSpace(b[0])
	return t != "" && strings.Trim(t, "0123456789") == ""
}
