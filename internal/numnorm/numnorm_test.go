package numnorm

import (
	"reflect"
	"testing"
)

func TestNumbersReadsFrenchAndEnglishNotation(t *testing.T) {
	got := Numbers("330 m, 1 889, 324,5 puis 1,889 et 2024")
	want := []string{"330", "1889", "3245", "2024"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Numbers = %v, want %v", got, want)
	}
	got = Numbers("la 3e semaine, le 1er mai 1789, un bassin de 117 000 km2, CO2 et 2nd")
	want = []string{"1789", "117000"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Numbers = %v, want %v", got, want)
	}
}

func TestDiffer(t *testing.T) {
	for _, c := range []struct {
		name, a, b string
		want       bool
	}{
		{"same figure, other notation", "La tour mesure 1 889 m", "The tower is 1,889 m", false},
		{"different figure", "La tour mesure 330 m", "The tower is 324 m tall", true},
		{"one side adds a figure", "La tour a ouvert en 1889", "The tower opened in 1889 with 330 m", false},
		{"no numbers", "La tour est haute", "The tower is tall", false},
	} {
		if got, _, _ := Differ(c.a, c.b); got != c.want {
			t.Errorf("%s: Differ = %v, want %v", c.name, got, c.want)
		}
	}
}
