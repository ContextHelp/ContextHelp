package doclang

import "testing"

func TestContentQuery(t *testing.T) {
	cases := map[string]string{
		// Function words of the query's language go; the rest stays as typed.
		"Who may release a pallet after an excursion?":    "release pallet after excursion?",
		"Quel est le délai de paiement de la facture ?":   "délai paiement facture ?",
		"Combien de jours dans l'entrepôt de Lyon ?":      "jours entrepôt Lyon ?",
		"Combien de temps l’acheteur a-t-il pour payer ?": "temps acheteur payer ?",
		// A word holding one content token is kept whole: identifier parts
		// that look like function words survive.
		"What does 4.2(a) say about the NT-ERR-GAP code?": "4.2(a) say NT-ERR-GAP code?",
		// No function word of any language: nothing is stripped.
		"refresh-token rotation reuse": "refresh-token rotation reuse",
		// Nothing but function words keeps the query.
		"what is it": "what is it",
		"":           "",
	}
	for in, want := range cases {
		if got := ContentQuery(in); got != want {
			t.Errorf("ContentQuery(%q) = %q, want %q", in, got, want)
		}
	}
}
