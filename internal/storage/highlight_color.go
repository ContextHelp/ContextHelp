package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// HighlightColor is the colour a highlight (an object carrying a
// text-quote anchor) is painted in. It is the owner's, like the stance:
// a viewer of a shared object never sees it, and a restricted store
// never writes it.
type HighlightColor string

// The highlight colors, a closed set.
const (
	HighlightYellow HighlightColor = "yellow"
	HighlightCyan   HighlightColor = "cyan"
	HighlightPink   HighlightColor = "pink"
)

// HighlightColors lists every highlight colour.
var HighlightColors = []HighlightColor{HighlightYellow, HighlightCyan, HighlightPink}

// ErrInvalidHighlightColor is a value outside HighlightColors.
var ErrInvalidHighlightColor = errors.New("invalid highlight colour")

// HighlightColorNames is the allowed set as an error message names it.
func HighlightColorNames() string {
	names := make([]string, len(HighlightColors))
	for i, c := range HighlightColors {
		names[i] = string(c)
	}
	return strings.Join(names, ", ")
}

// ParseHighlightColor returns s as a HighlightColor, or an error
// wrapping ErrInvalidHighlightColor that names the allowed set. Values
// are exact: no case folding, no trimming.
func ParseHighlightColor(s string) (HighlightColor, error) {
	for _, c := range HighlightColors {
		if string(c) == s {
			return c, nil
		}
	}
	return "", fmt.Errorf("%w %q: want one of %s", ErrInvalidHighlightColor, s, HighlightColorNames())
}

// SameHighlightColor reports whether a and b hold the same colour, nil
// equal to nil.
func SameHighlightColor(a, b *HighlightColor) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// HighlightColorUpdate is a change of one object's highlight colour
// (ObjectStore.SetHighlightColor).
type HighlightColorUpdate struct {
	// Next is the new colour; nil clears it.
	Next *HighlightColor
	// At is when, written as updated_at.
	At time.Time
	// IfVersion, when positive, makes the write conditional: unless the
	// object's version is still IfVersion it fails with ErrObjectChanged
	// and nothing is written.
	IfVersion int64
}

// jsonNull is the JSON null literal.
const jsonNull = "null"

// OptionalHighlightColor is a highlight colour field a JSON body may
// leave out (Set false), send as null (Set, Value nil: clear) or as a
// colour.
type OptionalHighlightColor struct {
	Set   bool
	Value *HighlightColor
}

// UnmarshalJSON reads null or a colour; any other value is an error
// naming the allowed set.
func (o *OptionalHighlightColor) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == jsonNull {
		o.Value = nil
		return nil
	}
	var raw string
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("highlight_color: want null or one of %s", HighlightColorNames())
	}
	c, err := ParseHighlightColor(raw)
	if err != nil {
		return err
	}
	o.Value = &c
	return nil
}

// MarshalJSON writes the colour, null when unset or cleared.
func (o OptionalHighlightColor) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte(jsonNull), nil
	}
	return json.Marshal(string(*o.Value))
}

// IsZero reports an absent field, for omitzero.
func (o OptionalHighlightColor) IsZero() bool { return !o.Set }
