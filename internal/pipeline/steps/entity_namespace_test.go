package steps

import (
	"strings"
	"testing"

	"github.com/ideacrafterslabs/ctxt/internal/storage"
)

func extractFrom(t *testing.T, reply string) string {
	t.Helper()
	out := runLabelled(t, reply, &storage.KnowledgeObject{ID: "o1", RawContent: enGermany})
	return strings.Join(mentionStrings(out), "|")
}

// One real-world entity lands in one namespace whatever the model called
// it, when its own type says what it is.
func TestEntityNamespaceFollowsTheTypeForKnownConfusions(t *testing.T) {
	cases := []struct{ name, reply, want string }{
		{"city called an org", `[{"ns":"org","name":"Paris","type":"city"}]`, "ctxt://entity/place/paris"},
		{"city called a concept", `[{"ns":"concept","name":"Paris","type":"capital city"}]`, "ctxt://entity/place/paris"},
		{"city called a project", `[{"ns":"project","name":"Paris","type":"location"}]`, "ctxt://entity/place/paris"},
		{"city named in a place namespace", `[{"ns":"place","name":"Paris","type":"city"}]`, "ctxt://entity/place/paris"},
		{"river called an org, in French", `[{"ns":"org","name":"Seine","type":"fleuve"}]`, "ctxt://entity/place/seine"},
		{"river called a concept", `[{"ns":"concept","name":"Seine","type":"river"}]`, "ctxt://entity/place/seine"},
		{"country called a person", `[{"ns":"person","name":"France","type":"country"}]`, "ctxt://entity/place/france"},
		{"type with accents and case", `[{"ns":"org","name":"Rhône","type":"  Rivière "}]`, "ctxt://entity/place/rhone"},
		{"namespace alias for a place", `[{"ns":"city","name":"Paris"}]`, "ctxt://entity/place/paris"},
		{"war called a concept", `[{"ns":"concept","name":"Hundred Years' War","type":"war"}]`, "ctxt://entity/event/hundred-years-war"},
		{"games called a project", `[{"ns":"project","name":"Paris 2024","type":"event"}]`, "ctxt://entity/event/paris-2024"},
		{"document called a concept", `[{"ns":"concept","name":"Site memo","type":"document"}]`, "ctxt://entity/work/site-memo"},
		{"company called a concept", `[{"ns":"concept","name":"Airbus","type":"company"}]`, "ctxt://entity/org/airbus"},
		{"product filed under work", `[{"ns":"work","name":"Ariane 6","type":"product"}]`, "ctxt://entity/product/ariane-6"},
		{"rocket filed under project", `[{"ns":"project","name":"Ariane 6","type":"lanceur"}]`, "ctxt://entity/product/ariane-6"},
		{"engine filed under concept", `[{"ns":"concept","name":"Vinci","type":"engine"}]`, "ctxt://entity/product/vinci"},
		{"a person stays a person", `[{"ns":"person","name":"Marie Curie","type":"physicist"}]`, "ctxt://entity/person/marie-curie"},
		{"no type, no remap", `[{"ns":"org","name":"Paris"}]`, "ctxt://entity/org/paris"},
		{"unrelated type, no remap", `[{"ns":"product","name":"Ariane 6","type":"rocket"}]`, "ctxt://entity/product/ariane-6"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := extractFrom(t, c.reply); got != c.want {
				t.Errorf("mentions = %q, want %q", got, c.want)
			}
		})
	}
}

// The namespace stays the false-friend gate: a company and a fruit of the
// same name are not brought together by the type remap.
func TestEntityNamespaceKeepsFalseFriendsApart(t *testing.T) {
	company := extractFrom(t, `[{"ns":"concept","name":"Orange","type":"company"}]`)
	fruit := extractFrom(t, `[{"ns":"concept","name":"Orange","type":"fruit"}]`)
	if company != "ctxt://entity/org/orange" || fruit != "ctxt://entity/concept/orange" {
		t.Errorf("company = %q, fruit = %q; they must stay in org and concept", company, fruit)
	}
	// Two places of one name are one namespace; the merge guards tell them apart.
	if got := extractFrom(t, `[{"ns":"org","name":"Paris","type":"city"},{"ns":"concept","name":"Paris","type":"city"}]`); got != "ctxt://entity/place/paris" {
		t.Errorf("one name, one place namespace: %q", got)
	}
}

// A date, a century, an amount is no entity.
func TestEntityNamespaceDropsNoise(t *testing.T) {
	cases := []struct{ name, reply, want string }{
		{"date by type", `[{"ns":"concept","name":"March 2024","type":"date"}]`, ""},
		{"year by type", `[{"ns":"concept","name":"1889","type":"year"}]`, ""},
		{"amount by type", `[{"ns":"concept","name":"budget","type":"financial amount"}]`, ""},
		{"century by name", `[{"ns":"concept","name":"19th-century"}]`, ""},
		{"french century by name", `[{"ns":"concept","name":"XIXe siècle","type":"période"}]`, ""},
		{"only digits", `[{"ns":"concept","name":"2024"}]`, ""},
		{"kept: a named period", `[{"ns":"concept","name":"Ancien Régime","type":"period"},{"ns":"org","name":"Orange"}]`, "ctxt://entity/concept/ancien-regime|ctxt://entity/org/orange"},
		{"kept: a name with a year", `[{"ns":"event","name":"Coupe du monde 1998","type":"event"}]`, "ctxt://entity/event/coupe-du-monde-1998"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := extractFrom(t, c.reply); got != c.want {
				t.Errorf("mentions = %q, want %q", got, c.want)
			}
		})
	}
}

// One malformed item no longer costs the whole list.
func TestEntityReplySalvagesWellFormedItems(t *testing.T) {
	reply := "[\n {\"ns\":\"org\",\"name\":\"Acme\",\"type\":\"company\"},\n {\"ns\":\"place\",\n \",\n \"name\":\"Lost\",\"type\":\"city\"},\n {\"ns\":\"person\",\"name\":\"Bo\",\"type\":\"person\"}\n]"
	if got := extractFrom(t, reply); got != "ctxt://entity/org/acme|ctxt://entity/person/bo" {
		t.Errorf("mentions = %q, want the two well-formed items", got)
	}
	// A reply that is no list at all still names nothing.
	if got := extractFrom(t, `{"oops": true} nothing here`); got != "" {
		t.Errorf("mentions = %q, want none", got)
	}
}

func TestEntityPromptGivesTheTaxonomy(t *testing.T) {
	var got string
	llm := captureLLM{fn: func(p string) { got = p }}
	if _, err := NewEntityExtractorWithLLM(llm).Run(t.Context(), &storage.KnowledgeObject{ID: "o1", RawContent: enGermany}); err != nil {
		t.Fatal(err)
	}
	for _, ns := range []string{"person", "org", "place", "event", "work", "product", "project", "concept"} {
		if !strings.Contains(got, "- "+ns+":") {
			t.Errorf("prompt lacks the %q namespace line:\n%s", ns, got)
		}
	}
}
