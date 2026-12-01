// Package taglabeltest holds the hint inputs every entry point that takes
// tags from a user is tested against, so the CLI flags, the REST hints
// array, edit --tags and the importers all pin the same rule.
package taglabeltest

// Case is one user input and the tags it must resolve to, in order and
// spelled as typed.
type Case struct {
	Name string
	In   string
	Want []string
}

// Cases is the shared table. Each In is one value as a user types it: one
// --hint value, one element of the REST hints array, one --tags value.
var Cases = []Case{
	{"commas", "inspiration,design", []string{"inspiration", "design"}},
	{"hashes and space", "#inspiration #design", []string{"inspiration", "design"}},
	{"space", "inspiration design", []string{"inspiration", "design"}},
	{"hashes and comma", "#inspiration,#design", []string{"inspiration", "design"}},
	{"space then hash", "inspiration #design", []string{"inspiration", "design"}},
	{"hash then comma", "#inspiration,design", []string{"inspiration", "design"}},
	{"case kept", "Inspiration,DESIGN", []string{"Inspiration", "DESIGN"}},
	{"case-insensitive duplicate, first wins", "#Design #design", []string{"Design"}},
	{"non-ASCII case fold", "Écriture écriture", []string{"Écriture"}},
	{"repeated and edge separators", " ,, inspiration ,,\t design\n,, ", []string{"inspiration", "design"}},
	{"lone hash", "#", nil},
	{"lone hash among tags", "inspiration # design", []string{"inspiration", "design"}},
	{"every leading hash dropped", "##design", []string{"design"}},
	{"lone plus", "inspiration + design", []string{"inspiration", "design"}},
	{"lone ampersand", "inspiration & design", []string{"inspiration", "design"}},
	{"duplicates in one input", "design,inspiration design #design", []string{"design", "inspiration"}},
	{"inner symbols kept", "c++ r&d", []string{"c++", "r&d"}},
	{"star import hints", "starred star-list:dev-tools", []string{"starred", "star-list:dev-tools"}},
	{"only separators", " , ,, ", nil},
}
