package doclang

import (
	"slices"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	cases := []struct {
		name, text, want string
	}{
		{"french", FR, "fr"},
		{"english", EN, "en"},
		{"spanish", ES, "es"},
		{"german", DE, "de"},
		{"arabic", AR, "ar"},
		{"arabic with short vowels", ARVocalised, "ar"},
		{"arabic with latin terms", "تم نشر Kubernetes على الخادم، وهذا يعني أن الفريق يمكنه الآن استخدام pipeline من أجل الاختبارات في هذه المرحلة.", "ar"},
		{"french with english terms", "Le déploiement de Kubernetes sur le cluster est terminé, et les équipes peuvent maintenant utiliser le pipeline pour les tests.", "fr"},
		{"empty", "", ""},
		{"too short", "Bonjour", ""},
		{"no prose", "func main() { fmt.Println(42) }", ""},
	}
	for _, c := range cases {
		if got := Detect(c.text).Code; got != c.want {
			t.Errorf("%s: Detect = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDetectReadsTheHead(t *testing.T) {
	// Only the head is scanned: a long French document with an English tail is French.
	if got := Detect(strings.Repeat(FR+" ", 14) + strings.Repeat(EN+" ", 30)).Code; got != "fr" {
		t.Errorf("Detect = %q, want fr", got)
	}
}

func TestInstruction(t *testing.T) {
	if got := Instruction(Detect(FR), "summary"); got != "Write the summary in French, the language of the text." {
		t.Errorf("Instruction = %q", got)
	}
	if got := Instruction(Detect(AR), "summary"); got != "Write the summary in Arabic, the language of the text." {
		t.Errorf("Instruction = %q", got)
	}
	if got := Instruction(Unknown, "summary"); got != "" {
		t.Errorf("unknown language must give no instruction, got %q", got)
	}
}

func TestCodesAreWhatDetectAnswers(t *testing.T) {
	for _, want := range []string{"en", "fr", "es", "de", "it", "pt", "ar"} {
		if !slices.Contains(Codes(), want) {
			t.Errorf("Codes() lacks %q: %v", want, Codes())
		}
	}
}
