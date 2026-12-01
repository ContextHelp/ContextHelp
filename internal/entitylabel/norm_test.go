package entitylabel

import (
	"sync"
	"testing"
)

func TestNorm(t *testing.T) {
	cases := []struct{ in, want string }{
		{"École Polytechnique de Montréal", "ecole polytechnique de montreal"},
		{"Ecole Polytechnique de Montreal", "ecole polytechnique de montreal"},
		{"  ECOLE   polytechnique\tde Montréal ", "ecole polytechnique de montreal"},
		{"Saint-Étienne", "saint etienne"},
		{"O'Brien, Inc.", "o brien inc"},
		{"ＡＢＣ", "abc"},                             // NFKC: fullwidth
		{"ﬁnance", "finance"},                      // NFKC: ligature
		{"Straße", "strasse"},                      // case fold, not just lower
		{"محمّد", "محمد"},                          // harakat folded
		{"مـحـمـد", "محمد"},                        // tatweel folded
		{"أحمد إبراهيم آمنة", "احمد ابراهيم امنة"}, // alef variants folded
		{"", ""},
		{"  --  ", ""},
	}
	for _, c := range cases {
		if got := Norm(c.in); got != c.want {
			t.Errorf("Norm(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFoldKeepsCaseAndPunctuation(t *testing.T) {
	// Fold is the exact-vs-fold discriminator: it keeps case, drops
	// nothing but whitespace runs; two labels equal under Fold are an
	// exact match, equal only under Norm a folded one.
	if Fold("Montréal") == Fold("Montreal") {
		t.Fatal("Fold must keep accents")
	}
	if Fold("a  b") != Fold("a b") {
		t.Fatal("Fold collapses whitespace")
	}
	if Fold("Paris") == Fold("paris") {
		t.Fatal("Fold keeps case")
	}
}

func TestSlug(t *testing.T) {
	cases := []struct{ ns, name, want string }{
		{"org", "École Polytechnique de Montréal", "org/ecole-polytechnique-de-montreal"},
		{"person", "  Jad  B. ", "person/jad-b"},
		{"org", "Orange", "org/orange"},
		{"concept", "!!!", ""},
		{"", "Orange", ""},
		{"Org", "Orange", "org/orange"},
		{"org", "محمد", "org/محمد"},
	}
	for _, c := range cases {
		if got := Slug(c.ns, c.name); got != c.want {
			t.Errorf("Slug(%q,%q) = %q, want %q", c.ns, c.name, got, c.want)
		}
	}
}

// Norm is called by concurrent requests: the accent fold must not share
// buffers between callers.
func TestNorm_Concurrent(t *testing.T) {
	inputs := []string{
		"Établissement général des chemins de fer français, Allemagne, Œuvre",
		"Muḥammad ibn ʿAbd Allāh — Café Crème Brûlée à la façon d'Zoë",
		"Université de Montréal / University of Montreal",
		"l'ouvrage a été mis en service le 16 décembre 2004",
	}
	want := make([]string, len(inputs))
	for i, in := range inputs {
		want[i] = Norm(in)
	}
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := 0; n < 3000; n++ {
				i := n % len(inputs)
				if got := Norm(inputs[i]); got != want[i] {
					select {
					case errs <- got:
					default:
					}
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for got := range errs {
		t.Errorf("concurrent Norm returned %q", got)
	}
}
