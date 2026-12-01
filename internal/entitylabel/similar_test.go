package entitylabel

import (
	"math"
	"slices"
	"testing"
)

func TestSkeletonMatchesTransliterationVariants(t *testing.T) {
	same := [][2]string{
		{"mohamed", "muhammad"},
		{"mohammed ali", "muhammad ali"},
		{"moustapha", "mustafa"},
		{"yousef", "yusuf"},
	}
	for _, p := range same {
		if !SameSkeleton(p[0], p[1]) {
			t.Errorf("SameSkeleton(%q, %q) = false, want true", p[0], p[1])
		}
	}
	different := [][2]string{
		{"londres", "london"},
		{"mohamed", "mahomet"},
		{"paris", "pairs texas"},
		{"ali", "ola"}, // skeletons too short to say anything
		{"allemagne", "germany"},
	}
	for _, p := range different {
		if SameSkeleton(p[0], p[1]) {
			t.Errorf("SameSkeleton(%q, %q) = true, want false", p[0], p[1])
		}
	}
	if SameSkeleton("paris", "paris") {
		t.Error("equal keys are the exact stage's, not a skeleton match")
	}
	if SameSkeleton("محمد", "محمد علي") {
		t.Error("a token set that differs is no skeleton match")
	}
}

func TestJaroWinkler(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want float64
	}{
		{"martha", "marhta", 0.961},
		{"dixon", "dicksonx", 0.813},
		{"", "", 1},
		{"abc", "", 0},
		{"same", "same", 1},
	} {
		if got := JaroWinkler(c.a, c.b); math.Abs(got-c.want) > 0.002 {
			t.Errorf("JaroWinkler(%q, %q) = %.3f, want %.3f", c.a, c.b, got, c.want)
		}
	}
	if got := JaroWinkler("ecole polytechnique de montreal", "ecole polytechnique montreal"); got < 0.9 {
		t.Errorf("close names score %.3f, want at least 0.9", got)
	}
	if got := JaroWinkler("orange", "germany"); got > 0.7 {
		t.Errorf("unrelated names score %.3f", got)
	}
}

func TestQualifier(t *testing.T) {
	for _, c := range []struct{ in, base, qual string }{
		{"Paris, Texas", "paris", "texas"},
		{"Paris (Texas)", "paris", "texas"},
		{"Mercury (planet)", "mercury", "planet"},
		{"Paris", "paris", ""},
		{"Washington, D.C.", "washington", "d c"},
		{"École de technologie supérieure", "ecole de technologie superieure", ""},
		{"(planet)", "planet", ""},
	} {
		base, qual := Qualifier(c.in)
		if base != c.base || qual != c.qual {
			t.Errorf("Qualifier(%q) = %q, %q; want %q, %q", c.in, base, qual, c.base, c.qual)
		}
	}
}

func TestPassage(t *testing.T) {
	text := "Intro sentence. Le Louvre est un musée de Paris. Il a ouvert en 1793! Autre."
	got := Passage(text, "Louvre")
	if want := " Le Louvre est un musée de Paris."; got != want {
		t.Errorf("Passage = %q, want %q", got, want)
	}
	if Passage(text, "Orsay") != "" {
		t.Error("a name the text lacks has no passage")
	}
	long := slices.Repeat([]byte("x"), 1000)
	if got := Passage(string(long)+"Louvre"+string(long), "Louvre"); len(got) > 2*PassageWindow+len("Louvre") {
		t.Errorf("passage of %d bytes exceeds the window", len(got))
	}
}
