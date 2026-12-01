package steps

import (
	"regexp"
	"slices"

	"github.com/ideacrafterslabs/ctxt/internal/entitylabel"
)

// The namespace is a hard gate of the entity merge (ADR-087 section 2): two
// entities of different namespaces never meet. One real-world thing must
// therefore land in one namespace whatever a document calls it. The prompt
// gives the model a taxonomy it can apply, and the code settles the
// confusions a small model repeats from the type the model itself gave,
// never from the name, so a company and a fruit of one name stay apart.

// entityNamespaces are the namespaces the model may name an entity in.
var entityNamespaces = []string{"person", "org", "place", "event", "work", "product", "project", "concept"}

// namespaceGuide is the taxonomy the prompt shows, one line per namespace
// in entityNamespaces order.
const namespaceGuide = `- person: a named human or fictional character
- org: a company, agency, institution, university, museum, team or government body
- place: a city, country, region, river, mountain, island, street, building or monument; a place stays a place even when the text uses its name for its government or team
- event: a war, battle, revolution, ceremony, competition, election, festival or other occurrence
- work: a titled book, film, album, law, treaty, report or other document
- product: a manufactured thing: vehicle, rocket, engine, device, software
- project: a named initiative, program or construction project
- concept: only a general idea, field, phenomenon, substance or technique; never a named person, organisation, place, event or work`

// nsAliases are the namespace words a model gives that mean one of ours.
var nsAliases = map[string]string{
	"city": "place", "country": "place", "location": "place", "region": "place", "geo": "place", "gpe": "place", "loc": "place",
	"organization": "org", "organisation": "org", "company": "org",
	"document": "work", "book": "work",
}

// typeNamespace maps what the model called a thing (its type, folded) to
// the namespace that thing belongs in. Only whole phrases, in English and
// French, so "city" never matches "electricity".
var typeNamespace = typeTable(map[string][]string{
	"place": {"place", "city", "town", "village", "commune", "country", "nation", "region", "province", "department", "district",
		"neighborhood", "quartier", "river", "fleuve", "riviere", "lake", "lac", "mountain", "montagne", "island",
		"ile", "valley", "vallee", "street", "rue", "avenue", "boulevard", "square", "location", "lieu", "capital", "continent",
		"territory", "ocean", "sea", "mer", "capital city", "urban area", "geographical feature", "mountain range", "massif",
		"cours d eau", "chef lieu", "zone urbaine", "building", "batiment", "monument", "landmark", "stadium", "stade", "tower",
		"tour", "castle", "chateau", "palace", "palais", "cathedral", "cathedrale", "airport", "aeroport"},
	"event": {"event", "evenement", "war", "guerre", "battle", "bataille", "revolution", "ceremony", "ceremonie", "competition",
		"championship", "championnat", "tournament", "tournoi", "festival", "election", "conference", "exhibition", "exposition",
		"games", "jeux", "match", "race", "olympics"},
	"work": {"document", "work", "oeuvre", "book", "livre", "novel", "roman", "film", "movie", "album", "song", "chanson",
		"painting", "tableau", "artwork", "law", "loi", "treaty", "traite", "charter", "charte", "report", "rapport", "memo",
		"article", "publication", "play", "opera", "series"},
	"org": {"organization", "organisation", "company", "entreprise", "agency", "agence", "institution", "university",
		"universite", //nolint:misspell // French
		"museum", "musee", "corporation", "club", "association", "committee", "comite", "ministry", "ministere", "government",
		"gouvernement", "school", "ecole", "academy", "academie"},
	"person": {"person", "personne"},
	// A type that names the namespace itself settles a model that wrote
	// another one (an engine or a rocket filed under work).
	"product": {"product", "produit", "rocket", "launcher", "lanceur", "fusee", "vehicle", "engine", "moteur"},
	"project": {"project", "projet"},
})

func typeTable(groups map[string][]string) map[string]string {
	out := map[string]string{}
	for ns, phrases := range groups {
		for _, p := range phrases {
			out[p] = ns
		}
	}
	return out
}

// noiseType are the types of things that are no entity: a date, an
// amount, a measure.
var noiseType = setOf("quantite", //nolint:misspell // French
	"date", "year", "annee", "month", "mois", "time", "heure", "century", "siecle", "decade", "day", "jour",
	"financial amount", "amount", "montant", "money", "currency", "measurement", "mesure", "quantity", "number", "nombre",
	"percentage", "pourcentage", "unit", "unite", "timeline")

// centuryName matches a century or a bare number written as a name.
var centuryName = regexp.MustCompile(`(?i)^(?:the\s+)?(?:\d{1,2}(?:st|nd|rd|th|e|er|eme)?|[ivxlc]+(?:e|er|eme|th)?)[\s-]+(?:century|siecle)$|^[\d\s.,%-]+$`)

func setOf(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// canonicalNamespace settles the namespace of one item the model named:
// an alias word becomes ours, and a type that says what the thing is
// outranks the namespace the model picked. It reports ok false for a
// namespace that is none of ours.
func canonicalNamespace(ns, typ string) (string, bool) {
	if a, ok := nsAliases[ns]; ok {
		ns = a
	}
	if !slices.Contains(entityNamespaces, ns) {
		return "", false
	}
	if to, ok := typeNamespace[entitylabel.Norm(typ)]; ok {
		return to, true
	}
	return ns, true
}

// isNoise reports whether an item is no entity: a type naming a date or an
// amount, or a name that is a century or only digits.
func isNoise(name, typ string) bool {
	return noiseType[entitylabel.Norm(typ)] || centuryName.MatchString(entitylabel.Norm(name))
}
