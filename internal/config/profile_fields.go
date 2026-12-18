package config

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/taglabel"
)

// The rules for the profile fields a client writes (ADR-093, "Served
// profile writes"). Tags are typed tags (taglabel), a description is
// free text without control characters.

// ErrProfileField is a profile tag or description the rules refuse.
var ErrProfileField = errors.New("profile field refused")

// ProfileTags checks a profile's tag set, one tag per value, by the
// typed-tag rule (taglabel.ParseOne: a leading "#" dropped, a plain
// tag's joiners read as spaces, control, bidirectional and invisible
// characters and over-long tags refused), refuses more than
// taglabel.MaxTags values, and drops repeats under taglabel.MatchKey,
// the first spelling kept. Nil for no tags.
func ProfileTags(vals []string) ([]string, error) {
	if len(vals) > taglabel.MaxTags {
		return nil, fmt.Errorf("%w: %d tags; at most %d", ErrProfileField, len(vals), taglabel.MaxTags)
	}
	tags := make([]string, 0, len(vals))
	for i, v := range vals {
		tag, err := taglabel.ParseOne(v)
		if err != nil {
			return nil, fmt.Errorf("%w: tag %d: %w", ErrProfileField, i+1, err)
		}
		tags = append(tags, tag)
	}
	return taglabel.Dedupe(tags), nil
}

// ProfileDescription trims a profile description and refuses one that
// is not valid UTF-8 or holds a control character (a line break
// included: a profile lists on one line) or a bidirectional control.
func ProfileDescription(d string) (string, error) {
	for off := 0; off < len(d); {
		r, size := utf8.DecodeRuneInString(d[off:])
		switch {
		case r == utf8.RuneError && size <= 1:
			return "", fmt.Errorf("%w: description: invalid UTF-8 at byte %d", ErrProfileField, off)
		case unicode.Is(unicode.Cc, r):
			return "", fmt.Errorf("%w: description: control character U+%04X at byte %d", ErrProfileField, r, off)
		case isBidiControl(r):
			return "", fmt.Errorf("%w: description: bidirectional control U+%04X at byte %d", ErrProfileField, r, off)
		}
		off += size
	}
	return strings.TrimSpace(d), nil
}

func isBidiControl(r rune) bool {
	return r == 0x061C || r == 0x200E || r == 0x200F ||
		(r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}
