package storage

import (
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
