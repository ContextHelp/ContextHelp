package doclang

import (
	"fmt"
	"strings"
)

// DefaultMainLanguage is the instance main language when none is set.
const DefaultMainLanguage = "en"

// UnsupportedLanguageError reports a language code outside Codes().
type UnsupportedLanguageError struct {
	Code string
}

func (e *UnsupportedLanguageError) Error() string {
	return fmt.Sprintf("unsupported language %q (supported: %s)", e.Code, strings.Join(Codes(), " "))
}

// Normalize trims and lower-cases a language code.
func Normalize(code string) string {
	return strings.ToLower(strings.TrimSpace(code))
}

// Supported reports whether code is one of Codes(), exactly as written.
func Supported(code string) bool {
	for _, c := range Codes() {
		if c == code {
			return true
		}
	}
	return false
}

// Check validates a language code after normalising it and returns the
// normalised form. An empty code is valid and returns "".
func Check(code string) (string, error) {
	n := Normalize(code)
	if n == "" {
		return "", nil
	}
	if !Supported(n) {
		return "", &UnsupportedLanguageError{Code: strings.TrimSpace(code)}
	}
	return n, nil
}

// Resolve picks the output language: the request's over the configured
// instance main language over DefaultMainLanguage. Both inputs are
// validated, so a bad configured value fails even when the request is
// fine. The result is always one of Codes().
func Resolve(request, configured string) (string, error) {
	conf, err := Check(configured)
	if err != nil {
		return "", err
	}
	req, err := Check(request)
	if err != nil {
		return "", err
	}
	switch {
	case req != "":
		return req, nil
	case conf != "":
		return conf, nil
	}
	return DefaultMainLanguage, nil
}

// FixedStrings are the deterministic words code puts around model-written
// statements: section headings and markers. They are bundled, never
// model-written, so output in each supported language is testable.
type FixedStrings struct {
	KeyFacts       string // heading: key facts by entity
	Conflicts      string // heading: contradiction block
	Sources        string // heading: reference table
	NotChecked     string // marker: claims no link covers
	ConflictMarker string // inline marker on a conflicting statement
	Timeline       string // heading: dated entries
	Current        string // label: the current state of a superseded chain
	Earlier        string // label: what the current state replaced
	Decisions      string // heading: decisions with rationale
	OpenQuestions  string // heading: open questions
}

// FixedStringsFor returns the fixed strings for a supported code.
func FixedStringsFor(code string) (FixedStrings, bool) {
	fs, ok := fixedStrings[Normalize(code)]
	return fs, ok
}

var fixedStrings = map[string]FixedStrings{
	"en": {
		KeyFacts: "Key facts", Conflicts: "Conflicts", Sources: "Sources",
		NotChecked: "not checked", ConflictMarker: "[conflict]",
		Timeline: "Timeline", Current: "Current", Earlier: "Earlier",
		Decisions: "Decisions", OpenQuestions: "Open questions",
	},
	"fr": {
		KeyFacts: "Points clés", Conflicts: "Contradictions", Sources: "Sources",
		NotChecked: "non vérifié", ConflictMarker: "[contradiction]",
		Timeline: "Chronologie", Current: "Actuel", Earlier: "Auparavant",
		Decisions: "Décisions", OpenQuestions: "Questions ouvertes",
	},
	"es": {
		KeyFacts: "Puntos clave", Conflicts: "Contradicciones", Sources: "Fuentes",
		NotChecked: "no verificado", ConflictMarker: "[contradicción]",
		Timeline: "Cronología", Current: "Actual", Earlier: "Anteriormente",
		Decisions: "Decisiones", OpenQuestions: "Preguntas abiertas", //nolint:misspell // Spanish
	},
	"de": {
		KeyFacts: "Kernpunkte", Conflicts: "Widersprüche", Sources: "Quellen",
		NotChecked: "nicht geprüft", ConflictMarker: "[Widerspruch]",
		Timeline: "Zeitverlauf", Current: "Aktuell", Earlier: "Zuvor",
		Decisions: "Entscheidungen", OpenQuestions: "Offene Fragen",
	},
	"it": {
		KeyFacts: "Punti chiave", Conflicts: "Contraddizioni", Sources: "Fonti",
		NotChecked: "non verificato", ConflictMarker: "[contraddizione]", //nolint:misspell // Italian
		Timeline: "Cronologia", Current: "Attuale", Earlier: "In precedenza",
		Decisions: "Decisioni", OpenQuestions: "Questioni aperte",
	},
	"ar": {
		KeyFacts: "النقاط الرئيسية", Conflicts: "التناقضات", Sources: "المصادر",
		NotChecked: "لم يُتحقق منه", ConflictMarker: "[تناقض]",
		Timeline: "التسلسل الزمني", Current: "الحالي", Earlier: "سابقًا",
		Decisions: "القرارات", OpenQuestions: "أسئلة مفتوحة",
	},
	"pt": {
		KeyFacts: "Pontos principais", Conflicts: "Contradições", Sources: "Fontes",
		NotChecked: "não verificado", ConflictMarker: "[contradição]",
		Timeline: "Cronologia", Current: "Atual", Earlier: "Anteriormente",
		Decisions: "Decisões", OpenQuestions: "Questões em aberto",
	},
}
