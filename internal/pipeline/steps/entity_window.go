package steps

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Default multi-window entity extraction sizing.
// 12 x 14,000 = 168,000 runes covers a multi-hour (~150k rune) transcript
// end-to-end within the default window budget.
const (
	// DefaultEntityMaxWindows is the default window budget for multi-window
	// entity extraction on long documents and spoken/subtitle transcripts.
	DefaultEntityMaxWindows = 12
	// DefaultEntityWindowChars is the default rune width per window when
	// multi-window entity extraction is enabled (maxWindows > 1).
	DefaultEntityWindowChars = 14000
	// singleWindowEntityChars preserves legacy single-window head truncation
	// when maxWindows == 1 and no explicit window size was configured.
	singleWindowEntityChars = 2000
	// entitySnapLimit bounds how far a strided window shifts to avoid cutting
	// mid-word at its start or end boundary.
	entitySnapLimit = 64
)

// entityWindows partitions text into at most maxWindows rune-safe slices for
// LLM entity extraction. When maxWindows <= 1, only the head window is read
// (defaulting to singleWindowEntityChars unless windowChars > 0). When
// maxWindows > 1, it prefers clean boundary-aligned sequential windows of
// windowChars (defaulting to DefaultEntityWindowChars), and falls back to
// evenly strided windows across [0, totalRunes) when sequential windowing
// exceeds maxWindows so late sections remain sampled.
func entityWindows(text string, maxWindows, windowChars int) []string {
	if maxWindows <= 1 {
		size := singleWindowEntityChars
		if windowChars > 0 {
			size = windowChars
		}
		end := advanceRunes(text, 0, size)
		if strings.TrimSpace(text[:end]) == "" {
			return nil
		}
		return []string{text[:end]}
	}

	size := DefaultEntityWindowChars
	if windowChars > 0 {
		size = windowChars
	}
	if utf8.RuneCountInString(text) <= size {
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []string{text}
	}

	if ws := entityBoundaryWindows(text, size); len(ws) <= maxWindows {
		return ws
	}
	return entityStridedWindows(text, maxWindows, size)
}

// entityBoundaryWindows splits text sequentially into boundary-aligned windows
// of at most size runes using claimCut's heading/paragraph/sentence preferences.
func entityBoundaryWindows(text string, size int) []string {
	var out []string
	for pos := 0; pos < len(text); {
		end := advanceRunes(text, pos, size)
		if end < len(text) {
			if cut := claimCut(text, pos, end); cut > pos {
				end = cut
			}
		}
		if strings.TrimSpace(text[pos:end]) != "" {
			out = append(out, text[pos:end])
		}
		pos = end
	}
	return out
}

// entityStridedWindows places maxWindows (> 1) windows of width size evenly
// across [0, len(runes)) so both the head and tail (and intermediate regions)
// are covered within the configured LLM call budget.
func entityStridedWindows(text string, maxWindows, size int) []string {
	runes := []rune(text)
	total := len(runes)
	maxStart := total - size
	if maxStart < 0 {
		maxStart = 0
	}
	out := make([]string, 0, maxWindows)
	for i := 0; i < maxWindows; i++ {
		start := (i * maxStart) / (maxWindows - 1)
		end := start + size
		if end > total {
			end = total
		}
		start = snapRuneStart(runes, start)
		end = snapRuneEnd(runes, end)
		if chunk := string(runes[start:end]); strings.TrimSpace(chunk) != "" {
			out = append(out, chunk)
		}
	}
	return out
}

// snapRuneStart walks start backward by up to entitySnapLimit runes to avoid
// slicing a word in half at a strided window boundary.
func snapRuneStart(runes []rune, start int) int {
	if start <= 0 || start >= len(runes) || unicode.IsSpace(runes[start-1]) || unicode.IsSpace(runes[start]) {
		return start
	}
	floor := start - entitySnapLimit
	if floor < 0 {
		floor = 0
	}
	for i := start - 1; i > floor; i-- {
		if unicode.IsSpace(runes[i]) {
			return i + 1
		}
	}
	return start
}

// snapRuneEnd walks end forward by up to entitySnapLimit runes to avoid
// slicing a word in half at a strided window boundary.
func snapRuneEnd(runes []rune, end int) int {
	if end <= 0 || end >= len(runes) || unicode.IsSpace(runes[end-1]) || unicode.IsSpace(runes[end]) {
		return end
	}
	ceil := end + entitySnapLimit
	if ceil > len(runes) {
		ceil = len(runes)
	}
	for i := end; i < ceil; i++ {
		if unicode.IsSpace(runes[i]) {
			return i
		}
	}
	return end
}
