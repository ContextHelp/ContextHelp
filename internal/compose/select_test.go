package compose

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ideacrafterslabs/ctxt/internal/consolidate"
	"github.com/ideacrafterslabs/ctxt/internal/doclang"
)

// One sample question per structure and language. Each routes by its own
// language's lexicon, so a lexicon missing for a supported language fails
// here.
var samples = map[string]map[string]string{
	"en": {Changes: "What changed on the project since the first note?", Conflicts: "Which facts about the bridge do the sources disagree on?", Comparison: "Compare the tower and the viaduct on height", Timeline: "Give me a timeline of the project", Decisions: "What was decided about the route?", FAQ: "Write the FAQ for the new onboarding", Brief: "Brief me on the museum", Answer: "How tall is the tower?"},
	"fr": {Changes: "Qu'est-ce qui a changé sur le chantier ?", Conflicts: "Sur quels points les sources se contredisent-elles à propos du viaduc ?", Comparison: "Compare le Louvre et Notre-Dame : fréquentation", Timeline: "Fais la chronologie du chantier", Decisions: "Qu'est-ce qui a été décidé pour le tracé ?", FAQ: "Rédige la foire aux questions du projet", Brief: "Fais-moi une note de synthèse sur Lyon", Answer: "Quelle est la hauteur de la tour Eiffel ?"},
	"es": {Changes: "¿Qué ha cambiado en la obra?", Conflicts: "¿En qué puntos se contradicen las fuentes sobre el puente?", Comparison: "Compara la torre y el viaducto en altura", Timeline: "Dame la cronología de la obra", Decisions: "¿Qué se decidió sobre el trazado?", FAQ: "Redacta las preguntas frecuentes del proyecto", Brief: "Dame un resumen del museo", Answer: "¿Cuánto mide la torre?"}, //nolint:misspell // Spanish
	"de": {Changes: "Was hat sich geändert seit der ersten Notiz?", Conflicts: "Worin widersprechen sich die Quellen zur Brücke?", Comparison: "Vergleiche den Turm und das Viadukt nach Höhe", Timeline: "Erstelle eine Chronologie der Baustelle", Decisions: "Was wurde zur Trassenführung entschieden?", FAQ: "Schreibe die häufigen Fragen zum Projekt", Brief: "Gib mir einen Überblick über das Museum", Answer: "Wie hoch ist der Turm?"},
	"it": {Changes: "Cosa è cambiato nel cantiere?", Conflicts: "Su quali punti le fonti si contraddicono sul ponte?", Comparison: "Confronta la torre e il viadotto per altezza", Timeline: "Fammi la cronologia del cantiere", Decisions: "Cosa è stato deciso sul tracciato?", FAQ: "Scrivi le domande frequenti del progetto", Brief: "Fammi una panoramica del museo", Answer: "Quanto è alta la torre?"},
	"pt": {Changes: "O que mudou na obra?", Conflicts: "Em que pontos as fontes se contradizem sobre a ponte?", Comparison: "Compara a torre e o viaduto em altura", Timeline: "Faz a cronologia da obra", Decisions: "O que foi decidido sobre o traçado?", FAQ: "Escreve as perguntas frequentes do projeto", Brief: "Faz um resumo do museu", Answer: "Qual é a altura da torre?"},
	"ar": {Changes: "ما الذي تغير في المشروع؟", Conflicts: "ما هي النقاط التي تتناقض فيها المصادر حول الجسر؟", Comparison: "قارن بين البرج والجسر من حيث الارتفاع", Timeline: "أعطني جدول زمني للمشروع", Decisions: "ما الذي تقرر بشأن المسار؟", FAQ: "اكتب الأسئلة الشائعة للمشروع", Brief: "أعطني ملخص عن المتحف", Answer: "كم ارتفاع البرج؟"},
}

func TestSelect_EveryLanguageEveryStructure(t *testing.T) {
	for _, code := range doclang.Codes() {
		require.Contains(t, samples, code, "a sample set for %s", code)
		for _, name := range Structures {
			q, ok := samples[code][name]
			if !ok {
				continue // faq and answer are covered where the language has them
			}
			t.Run(code+"/"+name, func(t *testing.T) {
				got := Select(q, "", nil)
				assert.Equal(t, name, got.Structure, "%q chose %+v", q, got)
			})
		}
	}
}

func TestSelect_Explicit(t *testing.T) {
	got := Select("Give me a timeline of the project", Conflicts, nil)
	assert.Equal(t, Selection{Structure: Conflicts, Basis: BasisExplicit}, got)
}

func TestSelect_LexiconReportsLanguageAndMarker(t *testing.T) {
	got := Select("Fais la chronologie du chantier", "", nil)
	assert.Equal(t, Timeline, got.Structure)
	assert.Equal(t, BasisLexicon, got.Basis)
	assert.Contains(t, got.Detail, ":chronolog*")
}

// A French question must not fall back to a brief because its words are
// not English.
func TestSelect_FrenchIsNotReadAsEnglish(t *testing.T) {
	assert.Equal(t, Changes, Select("Qu'est-ce qui a changé pour le Louvre ?", "", nil).Structure)
	assert.Equal(t, Timeline, Select("Fais la chronologie du chantier", "", nil).Structure)
	assert.Equal(t, Conflicts, Select("Y a-t-il des contradictions sur la date de découverte du radium ?", "", nil).Structure)
}

func TestSelect_NarrowerIntentWins(t *testing.T) {
	assert.Equal(t, Conflicts, Select("Compare the figures and say where the sources disagree", "", nil).Structure)
}

func setWith(linked ...string) *consolidate.KnowledgeSet {
	s := &consolidate.KnowledgeSet{}
	for _, slug := range linked {
		s.Entities = append(s.Entities, consolidate.EntityRef{Slug: slug, Label: slug, Linked: true})
	}
	return s
}

func TestSelect_SetShape(t *testing.T) {
	// Two entities of one namespace the query names: a comparison.
	got := Select("The Eiffel Tower and the Millau Viaduct", "", setWith("work/eiffel", "work/millau"))
	assert.Equal(t, Selection{Structure: Comparison, Basis: BasisShape, Detail: "two entities of work"}, got)
	// Two namespaces: no comparison.
	assert.Equal(t, Brief, Select("Paris and the Seine", "", setWith("place/paris", "org/seine")).Structure)
	// One short factual question: an answer.
	got = Select("How tall is the tower", "", setWith("work/eiffel"))
	assert.Equal(t, Selection{Structure: Answer, Basis: BasisShape, Detail: "short factual question"}, got)
	// Anything else: a brief.
	got = Select("Louvre museum visitors collections", "", setWith("org/louvre"))
	assert.Equal(t, Selection{Structure: Brief, Basis: BasisDefault}, got)
}

func TestSelect_ARealQuestionOfThirteenWordsIsAnAnswer(t *testing.T) {
	got := Select("How many visitors did the Louvre receive in its most recent reported year?", "", nil)
	assert.Equal(t, Answer, got.Structure)
}

func TestSelect_LongQuestionIsNotAnAnswer(t *testing.T) {
	q := "What are all the different things that happened over the many years during which the bridge and its approaches were planned and then later on in the end finally built by the council?"
	assert.NotEqual(t, Answer, Select(q, "", nil).Structure)
}

func TestSpecs_EveryStructureHasASpec(t *testing.T) {
	for _, name := range Structures {
		s, ok := SpecOf(name)
		require.True(t, ok, name)
		assert.Equal(t, name, s.Name)
		assert.NotEmpty(t, s.Sections, name)
		assert.NotEmpty(t, s.Intent, name)
		for _, sec := range s.Sections {
			assert.NotEmpty(t, sec.ID, name)
			assert.NotEmpty(t, sec.Purpose, name)
			for _, code := range doclang.Codes() {
				fs, _ := doclang.FixedStringsFor(code)
				if sec.Heading != "" {
					assert.NotEmpty(t, heading(fs, sec.Heading), "%s heading %s in %s", name, sec.Heading, code)
				}
			}
		}
	}
	assert.False(t, IsStructure("nope"))
}
