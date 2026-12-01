package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
)

// Label kinds (ADR-087 section 2): pref is the display label of a
// language, alt another name for the entity, former a name it no longer
// carries; a former label never drives a merge.
const (
	LabelKindPref   = "pref"
	LabelKindAlt    = "alt"
	LabelKindFormer = "former"
)

// Label languages that are not a detected ISO 639-1 code: und is a label
// whose language is not known (a backfilled title or alias), mul a name
// that is language-neutral (people, brands).
const (
	LabelLangUndetermined = "und"
	LabelLangMultilingual = "mul"
)

// maxLabelLen bounds a label: a longer string is a sentence, not a name.
const maxLabelLen = 512

// MergeMethod says how a merge was decided: exact (the labels are equal
// as written), fold (equal once case, accents and punctuation are
// folded), semantic (similar names, corroborated and confirmed by a
// model), manual (an operator chose it).
type MergeMethod string

const (
	MergeExact MergeMethod = "exact"
	MergeFold  MergeMethod = "fold"
	// MergeSemantic is a merge of similar names in any language that the
	// semantic stages decided: a vector or lexical match, a corroboration
	// signal and a model's verdict "same".
	MergeSemantic MergeMethod = "semantic"
	MergeManual   MergeMethod = "manual"
)

// Valid reports whether m is a method a merge may record.
func (m MergeMethod) Valid() bool {
	return m == MergeExact || m == MergeFold || m == MergeSemantic || m == MergeManual
}

// Sentinels the merge returns beside ErrNotFound. Each wraps
// ErrMergeRefused, so a caller that only needs to tell a refused merge
// from a failure tests that.
var (
	ErrMergeRefused   = errors.New("merge refused")
	ErrCrossNamespace = fmt.Errorf("%w: entities are in different namespaces", ErrMergeRefused)
	ErrMergeSame      = fmt.Errorf("%w: an entity cannot merge into itself", ErrMergeRefused)
	ErrMergeWinner    = fmt.Errorf("%w: the winner is itself merged into another entity", ErrMergeRefused)
	ErrMergeLoser     = fmt.Errorf("%w: the entity is already merged", ErrMergeRefused)
	ErrNotMerged      = errors.New("entity is not merged")
)

// EntityLabel is one name an entity goes by in one language.
type EntityLabel struct {
	ID string `json:"id"`
	// EntitySlug is the row that owns the label: the entity whose text
	// carried it. After a merge the owner is the loser and Canonical the
	// winner, so an unmerge needs no label to move.
	EntitySlug string `json:"entity_slug"`
	// Canonical is the entity a reader sees the label on: the owner, or
	// the entity the owner is merged into. Set by reads.
	Canonical string `json:"canonical,omitempty"`
	// Namespace is the owner's namespace. Set by reads.
	Namespace string `json:"namespace,omitempty"`
	Lang      string `json:"lang"`
	Label     string `json:"label"`
	// Norm is the match key (entitylabel.Norm of Label).
	Norm string `json:"norm"`
	Kind string `json:"kind"`
	// SourceObjectID is the object whose text carried the label; empty
	// for a label of the entity record itself (title, alias, slug). A
	// scoped viewer sees the label only if it sees that object.
	SourceObjectID string    `json:"source_object_id,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// NewEntityLabel builds the label of slug in lang written as label,
// filling the match key and the ID. Kind defaults to alt. A label that
// norms to nothing, or is not valid text, is not one: ok is false.
func NewEntityLabel(slug, lang, label, kind, source string, now time.Time) (EntityLabel, bool) {
	label = strings.TrimSpace(label)
	norm := entitylabel.Norm(label)
	if slug == "" || norm == "" || len(label) > maxLabelLen {
		return EntityLabel{}, false
	}
	if lang == "" {
		lang = LabelLangUndetermined
	}
	if kind == "" {
		kind = LabelKindAlt
	}
	l := EntityLabel{
		EntitySlug: slug, Lang: lang, Label: label, Norm: norm, Kind: kind,
		SourceObjectID: source, CreatedAt: now.UTC(),
	}
	l.ID = l.key()
	return l, true
}

// key is the label's identity: one row per owner, language, match key
// and source object.
func (l EntityLabel) key() string {
	sum := sha256.Sum256([]byte(l.EntitySlug + "\x00" + l.Lang + "\x00" + l.Norm + "\x00" + l.SourceObjectID))
	return hex.EncodeToString(sum[:12])
}

// LabelFilter selects labels for ListLabels.
type LabelFilter struct {
	// Namespace, when non-empty, keeps the labels of entities in it.
	Namespace string
	// Norm, when non-empty, keeps the labels with this match key.
	Norm string
}

// AliasesAfterMerge is the Aliases of winner once absorbed (the loser's
// title and aliases) joined it: every name not already carried, by match
// key, in first-seen order. The winner's title is never an alias.
func AliasesAfterMerge(winner *Entity, absorbed ...string) []string {
	seen := map[string]bool{entitylabel.Norm(winner.Title): true}
	out := make([]string, 0, len(winner.Aliases)+len(absorbed))
	for _, a := range winner.Aliases {
		out = append(out, a)
		seen[entitylabel.Norm(a)] = true
	}
	for _, a := range absorbed {
		n := entitylabel.Norm(a)
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, a)
	}
	return out
}

// AliasesAfterUnmerge is the Aliases of winner once the loser leaves:
// the aliases whose match key no remaining name supports (the winner's
// title, the labels and the titles and aliases of what stays merged
// into it) and that the loser carried are dropped.
func AliasesAfterUnmerge(winner *Entity, loserNames, supporting []string) []string {
	support := map[string]bool{entitylabel.Norm(winner.Title): true}
	for _, s := range supporting {
		support[entitylabel.Norm(s)] = true
	}
	lost := map[string]bool{}
	for _, n := range loserNames {
		lost[entitylabel.Norm(n)] = true
	}
	var out []string
	for _, a := range winner.Aliases {
		n := entitylabel.Norm(a)
		if lost[n] && !support[n] {
			continue
		}
		out = append(out, a)
	}
	return out
}

// MergeNames is every name an entity record carries: its title and
// aliases.
func MergeNames(e *Entity) []string {
	return slices.Concat([]string{e.Title}, e.Aliases)
}

// CheckMerge is the refusal rules of a merge, shared by every store:
// the namespace is a hard gate, an entity never merges into itself, the
// winner must be canonical and the loser not yet merged.
func CheckMerge(loser, winner *Entity) error {
	switch {
	case loser.Slug == winner.Slug:
		return ErrMergeSame
	case loser.Namespace != winner.Namespace:
		return fmt.Errorf("%w: %s is in %q, %s in %q", ErrCrossNamespace, loser.Slug, loser.Namespace, winner.Slug, winner.Namespace)
	case winner.MergedInto != "":
		return fmt.Errorf("%w: %s is merged into %s", ErrMergeWinner, winner.Slug, winner.MergedInto)
	case loser.MergedInto != "":
		return fmt.Errorf("%w: %s is merged into %s", ErrMergeLoser, loser.Slug, loser.MergedInto)
	}
	return nil
}
