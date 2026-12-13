package storage

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// MetadataAnchor is the object metadata key holding a highlight's
// text-quote anchor (QuoteAnchor): the selection a client repaints on
// revisit. An object carrying it is a highlight capture of its source.
const MetadataAnchor = "anchor"

// SelectionKeyMark joins a page's canonical URL and a selection's hash in
// the source_key clients give a selection capture (<canonical>#sel:<hash>),
// so each selection of a page is its own object while its source keeps
// the tab URL as it was.
const SelectionKeyMark = "#sel:"

// Anchor size limits. Exact is the quoted selection itself, so it gets
// room for a few paragraphs, in bytes. Prefix and suffix are the context
// a client keeps around it to tell repeated quotes apart (the browser
// extension keeps 32 characters per side); they are capped in characters
// (runes), twice what the client needs, so they cannot carry page text
// the user never selected.
const (
	MaxAnchorExactBytes   = 16 << 10 // 16 KiB
	MaxAnchorContextRunes = 64
)

// ErrInvalidAnchor is an anchor outside the shape or the limits.
var ErrInvalidAnchor = errors.New("invalid anchor")

// QuoteAnchor locates a highlighted passage on a page by its text: the
// exact quote and the text just before and after it. The zero value is
// no anchor.
type QuoteAnchor struct {
	Exact  string `json:"exact"`
	Prefix string `json:"prefix"`
	Suffix string `json:"suffix"`
}

// IsZero reports no anchor.
func (a QuoteAnchor) IsZero() bool { return a == QuoteAnchor{} }

// Validate checks the shape: a non-blank exact, every part valid UTF-8
// without NUL, exact within MaxAnchorExactBytes bytes, prefix and suffix
// within MaxAnchorContextRunes runes each. Errors wrap ErrInvalidAnchor.
func (a QuoteAnchor) Validate() error {
	if strings.TrimSpace(a.Exact) == "" {
		return fmt.Errorf("%w: exact is required", ErrInvalidAnchor)
	}
	for _, p := range []struct{ name, v string }{{"exact", a.Exact}, {"prefix", a.Prefix}, {"suffix", a.Suffix}} {
		if !utf8.ValidString(p.v) || strings.ContainsRune(p.v, 0) {
			return fmt.Errorf("%w: %s must be text (valid UTF-8, no NUL)", ErrInvalidAnchor, p.name)
		}
	}
	if len(a.Exact) > MaxAnchorExactBytes {
		return fmt.Errorf("%w: exact is %d bytes, the limit is %d", ErrInvalidAnchor, len(a.Exact), MaxAnchorExactBytes)
	}
	for _, p := range []struct{ name, v string }{{"prefix", a.Prefix}, {"suffix", a.Suffix}} {
		if n := utf8.RuneCountInString(p.v); n > MaxAnchorContextRunes {
			return fmt.Errorf("%w: %s is %d characters, the limit is %d", ErrInvalidAnchor, p.name, n, MaxAnchorContextRunes)
		}
	}
	return nil
}

// Value stores the anchor as JSON text, "" for none.
func (a QuoteAnchor) Value() (driver.Value, error) {
	if a.IsZero() {
		return "", nil
	}
	b, err := json.Marshal(a)
	if err != nil {
		return nil, fmt.Errorf("anchor: %w", err)
	}
	return string(b), nil
}

// Scan reads what Value stored; NULL or "" is no anchor.
func (a *QuoteAnchor) Scan(src any) error {
	var raw []byte
	switch v := src.(type) {
	case nil:
		*a = QuoteAnchor{}
		return nil
	case string:
		raw = []byte(v)
	case []byte:
		raw = v
	default:
		return fmt.Errorf("anchor: cannot scan %T", src)
	}
	if len(raw) == 0 {
		*a = QuoteAnchor{}
		return nil
	}
	var out QuoteAnchor
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("anchor: %w", err)
	}
	*a = out
	return nil
}

// SetOn writes the anchor to (*m)[MetadataAnchor], making the map when
// nil, and reports whether that changed it.
func (a QuoteAnchor) SetOn(m *map[string]any) bool {
	if cur, ok := AnchorOf(*m); ok && cur == a {
		return false
	}
	if *m == nil {
		*m = map[string]any{}
	}
	(*m)[MetadataAnchor] = map[string]any{"exact": a.Exact, "prefix": a.Prefix, "suffix": a.Suffix}
	return true
}

// AnchorOf reads the anchor from object metadata m; false when m holds
// none or holds one without an exact quote.
func AnchorOf(m map[string]any) (QuoteAnchor, bool) {
	raw, ok := m[MetadataAnchor].(map[string]any)
	if !ok {
		return QuoteAnchor{}, false
	}
	str := func(k string) string { s, _ := raw[k].(string); return s }
	a := QuoteAnchor{Exact: str("exact"), Prefix: str("prefix"), Suffix: str("suffix")}
	if a.Exact == "" {
		return QuoteAnchor{}, false
	}
	return a, true
}
