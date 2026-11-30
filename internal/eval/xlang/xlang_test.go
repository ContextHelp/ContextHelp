package xlang

import (
	"reflect"
	"strings"
	"testing"
)

func TestRecallAndMRR(t *testing.T) {
	ranked := []string{"a", "b", "c", "d", "e", "f"}
	for _, tc := range []struct {
		rel     []string
		k       int
		recall  float64
		mrr     float64
		comment string
	}{
		{[]string{"a"}, 5, 1, 1, "first"},
		{[]string{"c"}, 2, 0, 1.0 / 3, "outside k"},
		{[]string{"c"}, 3, 1, 1.0 / 3, "at k"},
		{[]string{"x", "e"}, 10, 1, 0.2, "any relevant counts"},
		{[]string{"x"}, 10, 0, 0, "absent"},
	} {
		if got := RecallAt(ranked, tc.rel, tc.k); got != tc.recall {
			t.Errorf("%s: recall@%d = %v, want %v", tc.comment, tc.k, got, tc.recall)
		}
		if got := ReciprocalRank(ranked, tc.rel); got != tc.mrr {
			t.Errorf("%s: mrr = %v, want %v", tc.comment, got, tc.mrr)
		}
	}
}

func TestFuseMatchesServiceFormula(t *testing.T) {
	// b leads leg 1, a leads leg 2; a's two top ranks outweigh b's rank 0
	// plus rank 1, so the order is a, b, c.
	got := Fuse([]Leg{
		{IDs: []string{"b", "a", "c"}, Weight: 0.5},
		{IDs: []string{"a", "c", "b"}, Weight: 0.5},
	}, 60)
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Fuse = %v, want %v", got, want)
	}
	// An id in one leg only still ranks; equal scores break on id.
	got = Fuse([]Leg{{IDs: []string{"y"}, Weight: 0.5}, {IDs: []string{"x"}, Weight: 0.5}}, 60)
	if want := []string{"x", "y"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tie order = %v, want %v", got, want)
	}
	// Weight scales a leg's contribution.
	got = Fuse([]Leg{{IDs: []string{"p"}, Weight: 0.1}, {IDs: []string{"q"}, Weight: 0.9}}, 60)
	if got[0] != "q" {
		t.Fatalf("heavier leg must lead: %v", got)
	}
}

func TestTruncate(t *testing.T) {
	long := strings.Repeat("é", 2000) + "\n" + strings.Repeat("é", 2000)
	got := Truncate(long)
	if n := len([]rune(got)); n > maxDocRune {
		t.Fatalf("len %d > %d", n, maxDocRune)
	}
	if n := len([]rune(got)); n != 2000 {
		t.Fatalf("expected the cut on the paragraph boundary (2000 runes), got %d", n)
	}
	if Truncate("  short ") != "short" {
		t.Fatal("short text must only be trimmed")
	}
}

func TestFold(t *testing.T) {
	if got := Fold("Édith Piaf, Strasbourg"); got != "edith piaf, strasbourg" {
		t.Fatalf("Fold = %q", got)
	}
}

func TestNumbersCanonical(t *testing.T) {
	got := Numbers("330 m, 1 889, 324,5 puis 1,889 et 2024")
	want := []string{"330", "1889", "3245", "2024"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Numbers = %v, want %v", got, want)
	}
}

func TestNamesSkipSentenceStartAndCommonWords(t *testing.T) {
	text := "La tour fut érigée par Gustave Eiffel à Paris. Elle domine la Seine. Le fer reste un matériau. Le Fer est cher."
	got := Names(text)
	for _, w := range []string{"gustave", "eiffel", "paris", "seine"} {
		if !contains(got, w) {
			t.Errorf("Names missing %q in %v", w, got)
		}
	}
	for _, w := range []string{"la", "elle", "le", "fer"} {
		if contains(got, w) {
			t.Errorf("Names must skip %q (sentence start or common word): %v", w, got)
		}
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestCheckEntities(t *testing.T) {
	orig := "Bâtie en 1889 par Gustave Eiffel à Paris, la tour mesure 330 m et compte 3 étages. Elle borde la Seine près de l'Allemagne."
	good := "Built in 1889 by Gustave Eiffel in Paris, the tower is 330 m tall with three floors. It borders the Seine near Germany."
	r := CheckEntities(orig, good)
	if r.NumbersLost != 0 || r.NamesLost != 0 {
		t.Fatalf("faithful translation flagged: %+v", r)
	}
	bad := "Built in 1899 by Gustave Eifel in Lyon, the tower is 300 m tall. It borders the river."
	r = CheckEntities(orig, bad)
	if r.NumbersLost != 3 {
		t.Errorf("numbers lost = %d (%v), want 3 (1889, 330, 3)", r.NumbersLost, r.LostNumbers)
	}
	for _, n := range []string{"eiffel", "paris", "seine"} {
		if !contains(r.LostNames, n) {
			t.Errorf("name %q should be lost, got %v", n, r.LostNames)
		}
	}
}

func TestValidate(t *testing.T) {
	docs := []Doc{{ID: "fr01"}, {ID: "en01"}}
	text := map[string]string{"fr01": "La Bibliothèque nationale", "en01": "x"}
	qs := []Query{
		{ID: "q1", Kind: KindExact, Term: "bibliotheque", Relevant: []string{"fr01"}},
		{ID: "q2", Kind: KindExact, Term: "château", Relevant: []string{"fr01"}},
		{ID: "q3", Relevant: []string{"zz"}},
		{ID: "q3", Relevant: nil},
	}
	errs := Validate(docs, qs, text)
	if len(errs) != 4 {
		t.Fatalf("errs = %v, want term-miss, unknown doc, duplicate id, no relevant", errs)
	}
}

func TestFixturesShape(t *testing.T) {
	docs, err := LoadDocs(FixturesDir() + "/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	qs, err := LoadQueries(FixturesDir() + "/queries.json")
	if err != nil {
		t.Fatal(err)
	}
	count := map[string]int{}
	for _, d := range docs {
		count[d.Lang]++
	}
	if count[LangFR] != 50 || count[LangEN] != 50 {
		t.Fatalf("corpus = %v, want 50 fr and 50 en", count)
	}
	kinds := map[string]int{}
	for _, q := range qs {
		kinds[q.Kind]++
	}
	for _, k := range []string{KindSame, KindCross, KindExact} {
		if kinds[k] == 0 {
			t.Errorf("no %s queries", k)
		}
	}
	if len(qs) < 60 {
		t.Errorf("%d queries, want at least 60", len(qs))
	}
	if errs := Validate(docs, qs, nil); len(errs) > 0 {
		t.Fatal(errs)
	}
	var lock []struct{ ID string }
	if err := readJSON(FixturesDir()+"/corpus.lock.json", &lock); err != nil {
		t.Fatal(err)
	}
	if len(lock) != len(docs) {
		t.Fatalf("lock has %d entries for %d docs; rerun fetch -lock", len(lock), len(docs))
	}
}

func TestNumbersSkipOrdinalsAndUnitExponents(t *testing.T) {
	got := Numbers("la 3e semaine, le 1er mai 1789, un bassin de 117 000 km2, CO2 et 2nd")
	want := []string{"1789", "117000"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Numbers = %v, want %v", got, want)
	}
}

func TestNamesSkipRomanNumeralsAndMatchHyphens(t *testing.T) {
	orig := "Il vit au XVIIe siècle avec Napoléon Ier près du Champ-de-Mars."
	got := Names(orig)
	for _, w := range got {
		if w == "xviie" || w == "ier" {
			t.Errorf("Roman numeral %q counted as a name: %v", w, got)
		}
	}
	r := CheckEntities(orig, "He lived in the 17th century with Napoleon I near the Champ de Mars.")
	if contains(r.LostNames, "champ-de-mars") || contains(r.LostNames, "champ de mars") {
		t.Errorf("hyphen vs space must match: %v", r.LostNames)
	}
}
