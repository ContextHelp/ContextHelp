package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Stance is the owner's position on what an object says. It is
// owner-private: a viewer of a shared object never sees it or its
// history, and a restricted store neither reads nor writes it.
type Stance string

// The stance values, exact and kebab-case.
const (
	StanceAgree        Stance = "agree"
	StanceLeanAgree    Stance = "lean-agree"
	StanceNeutral      Stance = "neutral"
	StanceLeanDisagree Stance = "lean-disagree"
	StanceDisagree     Stance = "disagree"
)

// Stances lists every stance, from agree to disagree.
var Stances = []Stance{StanceAgree, StanceLeanAgree, StanceNeutral, StanceLeanDisagree, StanceDisagree}

// ErrInvalidStance is a value outside Stances.
var ErrInvalidStance = errors.New("invalid stance")

// StanceNames is the allowed set as an error message names it.
func StanceNames() string {
	names := make([]string, len(Stances))
	for i, s := range Stances {
		names[i] = string(s)
	}
	return strings.Join(names, ", ")
}

// ParseStance returns s as a Stance, or an error wrapping
// ErrInvalidStance that names the allowed set. Values are exact: no
// case folding, no trimming.
func ParseStance(s string) (Stance, error) {
	for _, v := range Stances {
		if string(v) == s {
			return v, nil
		}
	}
	return "", fmt.Errorf("%w %q: want one of %s", ErrInvalidStance, s, StanceNames())
}

// StanceChange is one entry of an object's stance history: the stance
// before and after, when, and the principal that changed it. A nil
// Previous is a first stance, a nil Next a cleared one.
type StanceChange struct {
	Previous  *Stance   `json:"previous"`
	Next      *Stance   `json:"next"`
	ChangedAt time.Time `json:"changed_at"`
	Principal string    `json:"principal,omitempty"`
}

// StanceUpdate is a change of one object's stance (ObjectStore.SetStance).
type StanceUpdate struct {
	// Next is the new stance; nil clears it.
	Next *Stance
	// By is the principal making the change, recorded in the history.
	By string
	// At is when, recorded in the history and as updated_at.
	At time.Time
	// IfVersion, when positive, makes the write conditional: unless the
	// object's version is still IfVersion it fails with ErrObjectChanged
	// and nothing is written.
	IfVersion int64
}

// StancePtr returns a pointer to s, or nil for the empty stance.
func StancePtr(s Stance) *Stance {
	if s == "" {
		return nil
	}
	return &s
}

// SameStance reports whether a and b hold the same stance, nil equal to nil.
func SameStance(a, b *Stance) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// WithoutOwnerPrivate returns o without its owner-private fields, the
// stance, its history and the highlight colour, and without its version, a count local to the
// store that holds it: the object as it may leave the owner's store (a
// federation push or pull) or arrive from another one. o is not modified.
func WithoutOwnerPrivate(o KnowledgeObject) KnowledgeObject {
	o.Stance, o.StanceHistory, o.HighlightColor, o.Version = nil, nil, nil, 0
	return o
}

// OptionalStance is a stance field a JSON body may leave out (Set false),
// send as null (Set, Value nil: clear) or as a stance value.
type OptionalStance struct {
	Set   bool
	Value *Stance
}

// UnmarshalJSON reads null or a stance value; any other value is an
// error naming the allowed set.
func (o *OptionalStance) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		o.Value = nil
		return nil
	}
	var raw string
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("stance: want null or one of %s", StanceNames())
	}
	v, err := ParseStance(raw)
	if err != nil {
		return err
	}
	o.Value = &v
	return nil
}

// MarshalJSON writes the value, null when unset or cleared.
func (o OptionalStance) MarshalJSON() ([]byte, error) {
	if o.Value == nil {
		return []byte("null"), nil
	}
	return json.Marshal(string(*o.Value))
}

// IsZero reports an absent field, for omitzero.
func (o OptionalStance) IsZero() bool { return !o.Set }
