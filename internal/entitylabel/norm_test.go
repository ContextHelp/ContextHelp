package entitylabel

import "testing"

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
