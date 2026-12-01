package doclang

import (
	"reflect"
	"testing"
)

func TestQueryContentWords(t *testing.T) {
	cases := []struct {
		name  string
		query string
		want  []string
	}{
		{"en question", "When was the Eiffel Tower completed?", []string{"Eiffel", "Tower", "completed"}},
		{"en how", "How much did the Millau Viaduct cost", []string{"much", "Millau", "Viaduct", "cost"}},
		{"fr question", "Quand la tour Eiffel a-t-elle été terminée ?", []string{"tour", "Eiffel", "terminée"}},
		{"fr elision", "Qu'est-ce que l'ingénieur du viaduc de Millau a construit", []string{"ingénieur", "viaduc", "Millau", "construit"}},
		{"es", "Cuándo se terminó la torre Eiffel", []string{"terminó", "torre", "Eiffel"}},
		{"de", "Wann wurde der Eiffelturm gebaut", []string{"Eiffelturm", "gebaut"}},
		{"names only", "Notre-Dame de Paris", []string{"Notre", "Dame", "Paris"}},
		{"nothing left keeps all", "what is the", []string{"what", "is", "the"}},
		{"unknown language untouched", "Eiffel", []string{"Eiffel"}},
		{"numbers kept", "Paris 2024 Games", []string{"Paris", "2024", "Games"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := QueryContentWords(c.query)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("QueryContentWords(%q) = %q, want %q", c.query, got, c.want)
			}
		})
	}
}

func TestIsFunctionWordAnyLanguage(t *testing.T) {
	for _, w := range []string{"the", "de", "der", "الذي", "QUE"} {
		if !IsFunctionWord(w) {
			t.Errorf("%q should be a function word", w)
		}
	}
	for _, w := range []string{"Eiffel", "viaduc", "2024"} {
		if IsFunctionWord(w) {
			t.Errorf("%q should not be a function word", w)
		}
	}
}
