package claimlink

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ideacrafterslabs/ctxt/internal/doclang"
	"github.com/ideacrafterslabs/ctxt/internal/numnorm"
	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

// Basis values of a candidate pair: why the linker judges it.
const (
	BasisCosine    = "cosine"
	BasisStructure = "structure"
)

// nounStemRunes is how much of a counted noun is compared: the same noun
// in French and English ("visiteurs", "visitors") shares its first five
// letters more often than it shares anything else.
const nounStemRunes = 5

// SharedMeasures names what two claims state a different value of: the
// measured kinds ("money", "length", ...) both hold with unequal
// values, and the nouns ("count:train") both count with unequal numbers.
// The comparison reads each claim's quote and proposition, so a figure
// the quote holds counts even when the proposition dropped it. The
// result is sorted, empty when the claims share no such figure. Dates are
// not compared: two statements about one subject differ in their dates
// whatever they say (an award date and a start date, the Games and the
// Paralympics), and the judge calls those conflicts. It is code that
// reads the figures, never the model: two claims that count or
// measure the same thing in two languages are worth judging whatever
// their vectors say.
func SharedMeasures(a, b storage.Claim) []string {
	var out []string
	fa, fb := figureValues(a), figureValues(b)
	for k, va := range fa {
		if k == string(numnorm.KindDate) {
			continue
		}
		if vb, ok := fb[k]; ok && !sameSet(va, vb) {
			out = append(out, k)
		}
	}
	ca, cb := countValues(a), countValues(b)
	for n, va := range ca {
		if vb, ok := cb[n]; ok && !sameSet(va, vb) {
			out = append(out, "count:"+n)
		}
	}
	slices.Sort(out)
	return out
}

func claimText(c storage.Claim) string { return c.Quote + "\n" + c.Proposition }

func figureValues(c storage.Claim) map[string][]string {
	out := map[string][]string{}
	for _, f := range numnorm.Figures(claimText(c)) {
		k := string(f.Kind)
		out[k] = append(out[k], f.Value)
	}
	return out
}

func countValues(c storage.Claim) map[string][]string {
	out := map[string][]string{}
	for _, n := range numnorm.Counts(claimText(c)) {
		if utf8.RuneCountInString(n.Noun) < nounStemRunes || doclang.IsFunctionWord(n.Noun) {
			continue
		}
		stem := string([]rune(n.Noun)[:nounStemRunes])
		out[stem] = append(out[stem], n.Value)
	}
	return out
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as, bs := slices.Clone(a), slices.Clone(b)
	slices.Sort(as)
	slices.Sort(bs)
	return slices.Equal(as, bs)
}

// admittedBy is the provenance word of a pair's basis.
func admittedBy(p Pair) string {
	if p.Basis == BasisStructure {
		return BasisStructure + ":" + strings.Join(p.Shared, ",")
	}
	return BasisCosine
}
