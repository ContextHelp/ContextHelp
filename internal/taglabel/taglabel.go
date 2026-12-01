// Package taglabel is the one rule for tags a user types (hints, edited
// tags) and the one comparison for tag labels.
//
// Parse: commas and whitespace separate tags, in any mix and number;
// leading "#" signs on a tag are dropped; in a plain tag each enabled
// joiner (tags.joiner) is stored as a space, while a prefixed tag
// (Prefixed: lang:go) is kept as written; empty tags, and tags made only
// of ASCII punctuation (a lone "+" or "&"), are dropped. A tag therefore
// never holds a comma nor starts with "#"; a client that sends each tag
// in typed form (Typed) gets the same tags from the server's Parse.
// Case is kept as typed. A request holding a tag Check refuses, or more
// than MaxTags tags, fails whole: nothing is dropped or repaired.
//
// Key lower-cases a label (strings.ToLower), the comparison the tagger
// and repository mapper steps use. MatchKey is the comparison everywhere
// tags are matched, merged or counted: Key, with each enabled joiner
// (tags.joiner: hyphen, underscore or both) read as a space, so
// "Machine-Learning" and "machine learning" are one tag. The first
// spelling seen wins. Typed renders a stored tag in the form a user
// types it back, each space as the first enabled joiner.
package taglabel

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Limits on what one request may carry.
const (
	// MaxTagBytes is the longest tag, in bytes of UTF-8.
	MaxTagBytes = 256
	// MaxTags is the most tags one request may carry, counted before
	// duplicates collapse.
	MaxTags = 100
)

// Error is a tag refused by Check or a request refused by Parse. Its
// message names the problem and the position, and shows the tag only
// escaped (strconv.QuoteToASCII, cut short), never as raw bytes.
type Error struct {
	Tag    int    // 1-based position of the tag in the request; 0 for the request itself
	Offset int    // byte offset of the offending character in the tag; -1 when none applies
	Reason string // what is wrong
	label  string
}

func (e *Error) Error() string {
	switch {
	case e.Tag == 0:
		return e.Reason
	case e.Offset < 0:
		return fmt.Sprintf("tag %d %s: %s", e.Tag, Quote(e.label), e.Reason)
	default:
		return fmt.Sprintf("tag %d %s: %s at byte %d", e.Tag, Quote(e.label), e.Reason, e.Offset)
	}
}

// Quote is label escaped to ASCII (strconv.QuoteToASCII), cut to a
// readable length: the form a refused tag is shown or recorded in.
func Quote(label string) string {
	const max = 40
	if utf8.RuneCountInString(label) > max {
		r := []rune(label)
		return strconv.QuoteToASCII(string(r[:max])) + "..."
	}
	return strconv.QuoteToASCII(label)
}

// Parse resolves user-typed tag values to tags (Split) and refuses the
// request when a tag fails Check or there are more than MaxTags tags:
// the error names the first problem; nothing is dropped or repaired.
// Nil, nil when nothing is left.
func Parse(vals []string) ([]string, error) {
	toks := split(vals)
	if len(toks) > MaxTags {
		return nil, &Error{Offset: -1, Reason: fmt.Sprintf("%d tags in one request; at most %d", len(toks), MaxTags)}
	}
	for i, tok := range toks {
		if e := check(tok); e != nil {
			e.Tag = i + 1
			return nil, e
		}
	}
	return Dedupe(toks), nil
}

// ParseOne reads v as exactly one typed tag (Parse): leading "#"
// dropped, refused characters refused. A value that names no tag, or
// more than one, is an error naming which.
func ParseOne(v string) (string, error) {
	tags, err := Parse([]string{v})
	switch {
	case err != nil:
		return "", err
	case len(tags) == 0:
		return "", fmt.Errorf("%s names no tag", strconv.QuoteToASCII(v))
	case len(tags) > 1:
		return "", fmt.Errorf("%s names %d tags; write one tag, its words joined by a joiner", strconv.QuoteToASCII(v), len(tags))
	}
	return tags[0], nil
}

// Split resolves user-typed tag values to tags without checking them:
// values concatenate in order, then each splits by the package rule. A
// tag equal under Key to an earlier one is dropped. Nil when nothing is
// left. Input from a user goes through Parse.
func Split(vals []string) []string { return Dedupe(split(vals)) }

func split(vals []string) []string {
	var toks []string
	for _, v := range vals {
		for _, tok := range strings.FieldsFunc(v, isSeparator) {
			tok = strings.TrimLeft(tok, "#")
			if punctOnly(tok) {
				continue
			}
			if !Prefixed(tok) {
				// A plain tag: each enabled joiner is a word break.
				if tok = joinWords(tok); tok == "" {
					continue
				}
			}
			toks = append(toks, tok)
		}
	}
	return toks
}

// Check refuses a label that may not be stored as a tag: invalid UTF-8,
// a C0 or C1 control character, a bidirectional control, a zero-width or
// other invisible format character, or more than MaxTagBytes bytes. The
// error's Tag is 1; Parse sets the position in the request.
func Check(label string) error {
	if e := check(label); e != nil {
		return e
	}
	return nil
}

func check(label string) *Error {
	fail := func(off int, reason string) *Error {
		return &Error{Tag: 1, Offset: off, Reason: reason, label: label}
	}
	for off := 0; off < len(label); {
		r, size := utf8.DecodeRuneInString(label[off:])
		if r == utf8.RuneError && size <= 1 {
			return fail(off, "invalid UTF-8")
		}
		if why := forbidden(r); why != "" {
			return fail(off, fmt.Sprintf("%s U+%04X", why, r))
		}
		off += size
	}
	if len(label) > MaxTagBytes {
		return fail(-1, fmt.Sprintf("%d bytes; at most %d", len(label), MaxTagBytes))
	}
	return nil
}

// forbidden names the class of a rune a tag may not hold, or "".
func forbidden(r rune) string {
	switch {
	case unicode.Is(unicode.Cc, r):
		return "control character"
	case r == utf8.RuneError:
		// What a JSON or text decoder puts in place of invalid UTF-8.
		return "invalid UTF-8 (replacement character)"
	case isBidiControl(r):
		return "bidirectional control"
	case unicode.Is(unicode.Cf, r), isInvisibleFiller(r):
		return "zero-width or invisible format character"
	}
	return ""
}

func isBidiControl(r rune) bool {
	return r == 0x061C || r == 0x200E || r == 0x200F ||
		(r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069)
}

// isInvisibleFiller: letters that render as nothing (Hangul fillers,
// the braille blank), used to fake an empty or duplicate tag.
func isInvisibleFiller(r rune) bool {
	switch r {
	case 0x115F, 0x1160, 0x3164, 0xFFA0, 0x2800:
		return true
	}
	return false
}

// Dedupe keeps the first of labels equal under MatchKey, in order. Nil when
// labels is empty.
func Dedupe(labels []string) []string {
	var out []string
	seen := make(map[string]bool, len(labels))
	for _, l := range labels {
		if k := MatchKey(l); !seen[k] {
			seen[k] = true
			out = append(out, l)
		}
	}
	return out
}

// DefaultJoiners are the joiners enabled when the setting is unset:
// both, the hyphen first.
const DefaultJoiners = "-_"

var (
	joinMu  sync.RWMutex
	joiners = DefaultJoiners
)

// ParseJoiners reads the tags.joiner setting: hyphen or "-", underscore
// or "_", both or "-_" (the default when empty). The result lists the
// enabled joiners, the one Typed writes first.
func ParseJoiners(v string) (string, error) {
	switch strings.TrimSpace(v) {
	case "", "both", "-_":
		return "-_", nil
	case "hyphen", "-":
		return "-", nil
	case "underscore", "_":
		return "_", nil
	}
	return "", fmt.Errorf("tag joiner %s: want hyphen, underscore, both, -, _ or -_", strconv.QuoteToASCII(v))
}

// SetJoiners enables the joiners j (a ParseJoiners result) for the
// process; config loading calls it. It returns the previous value.
func SetJoiners(j string) string {
	joinMu.Lock()
	defer joinMu.Unlock()
	prev := joiners
	joiners = j
	return prev
}

// Joiners is the enabled joiners, the one Typed writes first.
func Joiners() string {
	joinMu.RLock()
	defer joinMu.RUnlock()
	return joiners
}

func isJoiner(j string) func(rune) bool {
	return func(r rune) bool { return strings.ContainsRune(j, r) }
}

// MatchKey is the form two labels are compared in wherever tags are
// matched, merged or counted: lower-cased (Key), each enabled joiner read
// as a space, and runs of spaces as one, none at either end. So
// "Machine-Learning", "machine_learning" (with both joiners) and
// "machine learning" are one tag. The tagger and repository mapper steps
// keep Key: their output must not change.
func MatchKey(label string) string {
	j := Joiners()
	return strings.Join(strings.FieldsFunc(Key(label), func(r rune) bool { return r == ' ' || isJoiner(j)(r) }), " ")
}

// MatchPrefix is MatchKey for a prefix: a trailing joiner or space stays
// a word break, so "machine-" matches "machine learning", not
// "machinery".
func MatchPrefix(prefix string) string {
	k := MatchKey(prefix)
	if k != "" && strings.IndexFunc(prefix[len(prefix)-1:], func(r rune) bool { return r == ' ' || isJoiner(Joiners())(r) }) == 0 {
		k += " "
	}
	return k
}

// Typed renders a stored tag as it can be typed back into --hint, --tags
// or --tagged: in a plain tag each space becomes the first enabled joiner
// (the hyphen when both are enabled, whatever the tag was typed with); a
// prefixed tag is shown as stored.
func Typed(label string) string {
	if Prefixed(label) {
		return label
	}
	return strings.ReplaceAll(label, " ", Joiners()[:1])
}

// Prefixed reports a tag of the form <prefix>:<rest> (star-list:dev-tools,
// lang:go), stored exactly as given: the prefix is a letter followed by
// letters, digits, "-" or "_"; the rest is not empty and does not start
// with "/". So a URL (https://x) and a time (10:30) are plain tags.
func Prefixed(tag string) bool {
	i := strings.IndexByte(tag, ':')
	if i <= 0 || i == len(tag)-1 || tag[i+1] == '/' {
		return false
	}
	for j, r := range tag[:i] {
		switch {
		case unicode.IsLetter(r):
		case j > 0 && (unicode.IsDigit(r) || r == '-' || r == '_'):
		default:
			return false
		}
	}
	return true
}

// joinWords is a plain tag with each run of enabled joiners as one space,
// none at either end.
func joinWords(tok string) string {
	return strings.Join(strings.FieldsFunc(tok, isJoiner(Joiners())), " ")
}

// Key is the comparison form of a label: two labels name the same tag
// when their Keys are equal. It is strings.ToLower, rune by rune, so a
// pair that lower-cases apart stays two tags (Greek final sigma "ς" and
// "σ"). It is a comparison key, never stored or shown.
func Key(label string) string { return strings.ToLower(label) }

func isSeparator(r rune) bool { return r == ',' || unicode.IsSpace(r) }

// punctOnly reports a token holding nothing but ASCII punctuation (or
// nothing at all): a stray separator such as "+" or "&", never a tag.
func punctOnly(tok string) bool {
	for _, r := range tok {
		if r > unicode.MaxASCII || !unicode.IsPunct(r) && !unicode.IsSymbol(r) {
			return false
		}
	}
	return true
}
